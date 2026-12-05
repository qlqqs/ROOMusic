package program

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 重查期间仍保留首次未收录的时间，来源退避后从同一模式接上。
type releaseReviewState struct {
	FullRequery         *time.Time            `json:"full_requery,omitempty"`
	VersionCluesChanged bool                  `json:"version_clues_changed,omitempty"`
	Method              string                `json:"method,omitempty"`
	Judge               *curation.JudgeCursor `json:"judge,omitempty"`
	Retry               *matchRetry           `json:"retry,omitempty"`
	Manual              bool                  `json:"manual_recheck,omitempty"`
	UnlistedSince       *time.Time            `json:"unlisted_since,omitempty"`
	RecheckedAt         *time.Time            `json:"rechecked_at,omitempty"`
	Reason              string                `json:"reason,omitempty"`
}

func stateFullRequery(s curation.WorkState, review releaseReviewState) bool {
	return s.RedoRequestedAt != nil && review.FullRequery != nil && s.RedoRequestedAt.Equal(*review.FullRequery)
}

// 历史对应的操作可能没有发行组编号，只使用与当前发行编号一致的旧结论。
func existingMatchGroup(e catalog.CurationEvidence, s curation.WorkState) string {
	if e.ExternalGroupID != "" || e.ExternalID == "" {
		return e.ExternalGroupID
	}
	var matched struct {
		ID    string `json:"external_id"`
		Group string `json:"external_group_id"`
	}
	if json.Unmarshal(s.Result, &matched) == nil && matched.ID == e.ExternalID {
		return matched.Group
	}
	return ""
}

func previousReview(s curation.WorkState) (releaseReviewState, error) {
	var r releaseReviewState
	if len(s.Result) == 0 {
		return r, nil
	}
	err := json.Unmarshal(s.Result, &r)
	return r, err
}

func (w *Worker) searchRelease(ctx context.Context, u *unit, e catalog.CurationEvidence, fingerprintRequired bool) (MatchResult, error) {
	cursor := &u.matchCursor
	step, err := w.fingerprintStep(ctx)
	if err != nil {
		return MatchResult{}, err
	}
	review, err := previousReview(u.releaseState)
	if err != nil {
		return MatchResult{}, err
	}
	u.fullRequery = stateFullRequery(u.releaseState, review)
	if c := review.Judge; !u.fullRequery && c != nil && c.Files == e.FileDigest && c.Version == MatchRuleVersion && c.Generation == u.releaseState.Generation && u.releaseState.IdentityDigest == u.identityDigest {
		cursor.Step = "model_hints"
		u.programOnly = true
		u.judge = c
		return w.runJudge(ctx, e, c)
	}
	if previous := review.Retry; previous != nil && u.releaseState.MatchRuleVersion == MatchRuleVersion && previous.Files == e.FileDigest && u.releaseState.IdentityDigest == u.identityDigest {
		*cursor = *previous
		cursor.resume = previous.Step
	}
	state := u.releaseState
	fixed := (state.Status == "matched" || cursor.resume == "existing_link") && (e.ExternalID != "" || e.CandidateKind == "loose_unknown" && len(e.Tracks) == 1 && e.Tracks[0].ExternalID != "")
	modelVersion := matchedRecheckVersions["model"]
	// 跨过 109 直接升级时，投影已登记当前版本，原结论的规则版本仍在 RuleVersion。
	legacyModel := state.RequeryMatchVersion != 0 && state.RuleVersion > 0 && state.RuleVersion < modelVersion
	modelUpgrade := state.Status == "matched" && (state.RequeryMatchVersion == modelVersion && modelVersion != 0 || state.MatchRuleVersion < modelVersion || legacyModel)
	retryModel := cursor.resume == "model_recheck" || cursor.resume == "edition_model_review"
	modelRecheck := review.Method == "model" && hasRecheckableLink(e) && (modelUpgrade || retryModel)
	due := state.Status == "matched" && state.NextAttemptAt != nil && !w.opts.Now().Before(*state.NextAttemptAt)
	// 规则升级和版本线索变化都可继续同组识别，抑制标记等其他复核只查精确编号。
	editionUpgrade := state.Status == "matched" && (state.MatchRuleVersion < MatchRuleVersion ||
		state.RequeryMatchVersion == MatchRuleVersion && state.RuleVersion < MatchRuleVersion) || cursor.EditionUpgrade || review.VersionCluesChanged
	retryEdition := cursor.resume == "edition_review" || cursor.resume == "edition_model_review"
	editionReview := (e.ExternalID != "" || e.ReleaseGroupMatchID != "") && (state.ManualRequestedAt != nil || due || state.RequeryMatchVersion != 0 || editionUpgrade || retryEdition)
	if allowed, _ := releaseAdmission(e, step != nil); !allowed && !fixed && !modelRecheck && !editionReview && !(u.fullRequery && hasRecheckableLink(e)) {
		m := newMatch("album", "")
		if e.CandidateKind == "loose_unknown" {
			m.Mode = "single"
		}
		m.Conflicts = []string{"insufficient_evidence"}
		return m, nil
	}
	if err := w.sources.Check(ctx, "musicbrainz"); err != nil {
		if failureCode(err) == "source_disabled" {
			if markErr := u.skipped(ctx, "musicbrainz", "release"); markErr != nil {
				return MatchResult{}, markErr
			}
		}
		return MatchResult{}, err
	}
	r, ok := w.sources.ReleaseFinder("musicbrainz")
	f, okRec := w.sources.RecordingFinder("musicbrainz")
	if !ok || !okRec {
		return MatchResult{}, operations.Conflict("source_disabled", i18n.T("识别来源未启用", "The matching source is disabled"))
	}
	a, _ := w.sources.ArtistFinder("musicbrainz")
	if u.fullRequery && hasRecheckableLink(e) {
		if review.Method == "model" {
			return MatchResult{}, errQueueUnchanged
		}
		return w.requeryLinkedRelease(ctx, u, e, r, f, step, a)
	}
	if editionReview {
		cursor.EditionUpgrade = editionUpgrade
		if modelRecheck {
			cursor.enter("edition_model_review")
		} else {
			cursor.enter("edition_review")
		}
		handled, owner, err := w.reviewExactEdition(ctx, u, e, r, modelRecheck)
		if err != nil {
			return MatchResult{}, err
		}
		if handled {
			return MatchResult{}, errReleaseChanged
		}
		if owner != "" {
			if review.Method == "model" && !review.VersionCluesChanged {
				modelRecheck = true
			} else {
				search, err := w.editionUpgradeEvidence(ctx, e, owner)
				if err != nil {
					return MatchResult{}, err
				}
				m, err := matchWithOptions(ctx, search, r, f, step, MatchOptions{Artists: a, retry: cursor})
				if err != nil {
					return m, err
				}
				return m, w.finishEditionUpgrade(ctx, u, e, owner, m)
			}
		}
	}
	if modelRecheck {
		cursor.enter("model_recheck")
		return w.recheckModelLink(ctx, u, e, r, f)
	}
	if fixed {
		cursor.enter("existing_link")
		if e.ExternalID != "" {
			release, err := queryResult(r.ReleaseByID(ctx, e.ExternalID))
			if err != nil {
				return MatchResult{}, err
			}
			if release.ID != e.ExternalID {
				return uncertain(newMatch("album", "tag_id"), "existing_link"), nil
			}
			return DecideAlbum(e, "tag_id", []sources.Release{release}), nil
		}
		recording, err := queryResult(f.RecordingByID(ctx, e.Tracks[0].ExternalID))
		if err != nil {
			return MatchResult{}, err
		}
		if recording.ID != e.Tracks[0].ExternalID {
			return uncertain(newMatch("single", "tag_id"), "existing_link"), nil
		}
		return DecideSingle(e, "tag_id", []sources.Recording{recording}), nil
	}
	if fingerprintRequired && step == nil {
		return MatchResult{}, errQueueUnchanged
	}
	return matchWithOptions(ctx, e, r, f, step, MatchOptions{Artists: a, retry: cursor})
}

func (w *Worker) concludeMatch(ctx context.Context, u *unit, e catalog.CurationEvidence, m MatchResult) (out outcome, err error) {
	out.match = m
	if m.Status == "matched" {
		if !u.offline && u.judge == nil {
			if err = supplementGroup(ctx, w.sources, "musicbrainz", &m); err != nil {
				return out, err
			}
			out.match = m
		}
		out.group, out.artistLinks, out.proposals, err = w.applyMatch(ctx, u, e, m, &out)
		if errors.Is(err, errArtistCreditUnconfirmed) {
			out.match.Status = "uncertain"
			out.match.Level, out.match.Rule = "", ""
			err = nil
		} else if err == nil {
			out.trackFields = "done"
		}
	}
	if err != nil {
		return out, err
	}
	switch out.match.Status {
	case "matched":
		out.status = "matched"
	case "no_usable_candidates":
		out.status = "unmatched"
		out.matchReason = "candidates_revoked"
		out.match.Route = ""
	case "uncertain":
		out.status = "conflict"
		if m.Method == "search" {
			if m.Snapshot.hasReleaseGroupSearch() && (slices.Contains(out.match.Conflicts, "list_truncated") || slices.Contains(out.match.Conflicts, "ambiguous_editions") || slices.Contains(out.match.Conflicts, "request_limit")) {
				break
			}
			if slices.Contains(out.match.Conflicts, "different_release_groups") || differentNamedGroups(curation.LocalSearchEvidence(e), out.match.Candidates) {
				out.match.Conflicts = []string{"different_release_groups"}
			} else if prior := u.matchCursor.Truncated; prior != nil && canFallbackToName(*prior, "isrc_spread") {
				out.match = *prior
			} else {
				out.status = "unmatched"
			}
		} else if len(out.match.Conflicts) == 0 {
			out.match.Conflicts = []string{"insufficient_corroboration"}
		}
	default:
		out.status = "unmatched"
		if slices.Contains(out.match.Conflicts, "insufficient_evidence") {
			out.status = "done"
		}
	}
	if slices.Contains(out.match.Conflicts, "request_limit") {
		out.matchReason = "request_limit"
	}
	if slices.Contains(out.match.Conflicts, "ambiguous_editions") {
		out.matchReason = "ambiguous_editions"
	}
	out.match.Route = ""
	return out, nil
}

// 只有确知编号的两个发行组可以形成同名跨组冲突。
func differentNamedGroups(e catalog.CurationEvidence, candidates []Candidate) bool {
	var group string
	for _, c := range candidates {
		if c.Release == nil || c.Release.Group.ID == "" || blockedCodes(c.Conflicts) || !sameAlbumNames(e, *c.Release) {
			continue
		}
		if group != "" && group != c.Release.Group.ID {
			return true
		}
		group = c.Release.Group.ID
	}
	return false
}

type stepFailure struct {
	retry *matchRetry
	err   error
}

func (e *stepFailure) Error() string { return e.err.Error() }
func (e *stepFailure) Unwrap() error { return e.err }

// 组级候选缺日期或类型时共用同一次查询，保留候选已有的资料。
func supplementGroup(ctx context.Context, gate *curation.Sources, source string, m *MatchResult) error {
	if m.Level != "release_group" || m.GroupID == "" {
		return nil
	}
	needDate := m.GroupFirstReleaseDate == ""
	needType := m.GroupPrimaryType == "" && len(m.GroupSecondaryTypes) == 0
	if !needDate && !needType {
		return nil
	}
	g, err := gate.GroupMetadata(ctx, source, m.GroupID)
	if err != nil {
		return err
	}
	if m.GroupFirstReleaseDate == "" {
		m.GroupFirstReleaseDate = g.FirstReleaseDate
	}
	if needType {
		m.GroupPrimaryType, m.GroupSecondaryTypes = g.PrimaryType, g.SecondaryTypes
	}
	return nil
}
