package program

import (
	"context"
	"database/sql"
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
	FullRequery         *time.Time  `json:"full_requery,omitempty"`
	VersionCluesChanged bool        `json:"version_clues_changed,omitempty"`
	Method              string      `json:"method,omitempty"`
	Retry               *matchRetry `json:"retry,omitempty"`
	Manual              bool        `json:"manual_recheck,omitempty"`
	UnlistedSince       *time.Time  `json:"unlisted_since,omitempty"`
	RecheckedAt         *time.Time  `json:"rechecked_at,omitempty"`
	Reason              string      `json:"reason,omitempty"`
	// 旧版识别判断留下的游标，带它的发行要重新处理一次。
	Judge json.RawMessage `json:"judge,omitempty"`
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
	if previous := review.Retry; previous != nil && u.releaseState.MatchRuleVersion == MatchRuleVersion && previous.Files == e.FileDigest && u.releaseState.IdentityDigest == u.identityDigest {
		*cursor = *previous
		cursor.resume = previous.Step
	}
	state := u.releaseState
	// 不看工作状态：停在冲突或中途出错的专辑，对应仍在，普通查询只会把其他版本都判成 existing_link。
	fixed := hasRecheckableLink(e)
	modelVersion := matchedRecheckVersions["model"]
	// 跨过 109 直接升级时，投影已登记当前版本，原结论的规则版本仍在 RuleVersion。
	legacyModel := state.RequeryMatchVersion != 0 && state.RuleVersion > 0 && state.RuleVersion < modelVersion
	modelUpgrade := state.Status == "matched" && (state.RequeryMatchVersion == modelVersion && modelVersion != 0 || state.MatchRuleVersion < modelVersion || legacyModel)
	retryModel := cursor.resume == "model_recheck" || cursor.resume == "edition_model_review"
	modelRecheck := review.Method == "model" && fixed && (modelUpgrade || retryModel)
	due := state.Status == "matched" && state.NextAttemptAt != nil && !w.opts.Now().Before(*state.NextAttemptAt)
	// 规则升级和版本线索变化都可继续同组识别，抑制标记等其他复核只查精确编号。
	editionUpgrade := state.Status == "matched" && (state.MatchRuleVersion < MatchRuleVersion ||
		state.RequeryMatchVersion == MatchRuleVersion && state.RuleVersion < MatchRuleVersion) || cursor.EditionUpgrade || review.VersionCluesChanged
	retryEdition := cursor.resume == "edition_review" || cursor.resume == "edition_model_review"
	editionReview := (e.ExternalID != "" || e.ReleaseGroupMatchID != "") && (state.ManualRequestedAt != nil || due || state.RequeryMatchVersion != 0 || editionUpgrade || retryEdition)
	if allowed, _ := releaseAdmission(e, step != nil); !allowed && !fixed && !modelRecheck && !editionReview {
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
	sameGroup := w.linkedGroupCheck(ctx, e, r)
	if u.fullRequery && fixed {
		if review.Method == "model" {
			return MatchResult{}, errQueueUnchanged
		}
		return w.requeryLinkedRelease(ctx, u, e, r, f, step, a, sameGroup)
	}
	if editionReview {
		cursor.EditionUpgrade = editionUpgrade
		if modelRecheck {
			cursor.enter("edition_model_review")
		} else {
			cursor.enter("edition_review")
		}
		handled, owner, err := w.reviewExactEdition(ctx, u, e, r, sameGroup, modelRecheck)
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
				return m, w.finishEditionUpgrade(ctx, u, e, owner, m, sameGroup)
			}
		}
	}
	if modelRecheck {
		cursor.enter("model_recheck")
		return w.recheckModelLink(ctx, u, e, r, f)
	}
	if fixed {
		cursor.enter("existing_link")
		return w.reviewExistingLink(ctx, u, e, r, f, step, a)
	}
	if fingerprintRequired && step == nil {
		return MatchResult{}, errQueueUnchanged
	}
	return matchWithOptions(ctx, e, r, f, step, MatchOptions{Artists: a, retry: cursor})
}

func (w *Worker) concludeMatch(ctx context.Context, u *unit, e catalog.CurationEvidence, m MatchResult) (out outcome, err error) {
	out.match = m
	if m.Status == "matched" {
		if !u.offline {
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

// 人工、管家或靠模型线索选定的对应不再核对，状态保持已匹配。
// 程序写的对应先核对：有发行或录音编号的按编号读，只到发行组的带着它做一次普通识别。
// 不再吻合时，排除它重新识别一次：认回同一个发行或录音就照常匹配；
// 认到别的而且结果确定，才撤回旧对应并重新排队；没有确定结果就保留旧对应，沿用第一步的结论。
func (w *Worker) reviewExistingLink(ctx context.Context, u *unit, e catalog.CurationEvidence, r sources.ReleaseFinder, f sources.RecordingFinder, step *FingerprintStep, a sources.ArtistFinder) (MatchResult, error) {
	owner, err := requeryOwner(ctx, w.db, e)
	if err != nil {
		return MatchResult{}, err
	}
	if owner == "" {
		return MatchResult{}, w.keepSelectedLink(ctx, u, e)
	}
	cursor := &u.matchCursor
	options := MatchOptions{Artists: a, retry: cursor}
	var m MatchResult
	switch {
	case e.ExternalID != "" || e.ReleaseGroupMatchID == "":
		m, err = existingLinkMatch(ctx, e, r, f)
	case cursor.Linked != nil:
		// 上次已走到第二次识别，断点属于它，第一步不重做。
		m = cursor.Linked.Match
	default:
		if m, err = matchWithOptions(ctx, e, r, f, step, options); err != nil || !blockedByLink(m) {
			return m, err
		}
		*cursor = matchRetry{Linked: &linkedConclusion{m, cursor.Truncated}}
	}
	if err != nil || m.Status == "matched" {
		return m, err
	}
	search, err := w.editionUpgradeEvidence(ctx, e, owner)
	if err != nil {
		return MatchResult{}, err
	}
	found, err := matchWithOptions(ctx, search, r, f, step, options)
	if err != nil {
		return found, err
	}
	if confirmsLink(e, found) {
		return found, nil
	}
	keep := func() (MatchResult, error) {
		if cursor.Linked != nil {
			cursor.Truncated = cursor.Linked.Truncated
		}
		return m, nil
	}
	// 只认到共同署名时没有认出录音，不足以换掉旧对应。
	if found.Status != "matched" || found.Snapshot.Unverified || found.Level == "artist" {
		return keep()
	}
	if err := w.ready(ctx); err != nil {
		return m, err
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	if err := lockEditionEvidence(ctx, tx, w.writer, u.releaseState, e, owner, false); err != nil {
		return m, err
	}
	err = w.withdrawAndRequeue(ctx, tx, e.ID, owner, "existing-link-recheck", i18n.T("原对应与现有曲目不再吻合", "The existing match no longer fits the local tracks."))
	if failureCode(err) == "revert_conflict" {
		// 原操作写的对应已有一条被别的操作改过，不能整笔撤回，留给人工或管家处理。
		return keep()
	}
	if err != nil {
		return m, err
	}
	if err := tx.Commit(); err != nil {
		return m, err
	}
	return m, errReleaseChanged
}

func blockedByLink(m MatchResult) bool {
	return m.Status != "matched" && slices.ContainsFunc(m.Candidates, func(c Candidate) bool { return slices.Contains(c.Conflicts, "existing_link") })
}

// 认回同一个发行，但登记的录音对着其中另一个位置时，旧的曲目对应也要重写，不算认回。
func confirmsLink(e catalog.CurationEvidence, m MatchResult) bool {
	if m.Status != "matched" {
		return false
	}
	if m.Release != nil && m.Release.ID == e.ExternalID {
		return markBlocked(e, m.Mode, []Candidate{releaseCandidate(m.Method, *m.Release)}) == 0
	}
	return m.Recording != nil && len(e.Tracks) == 1 && m.Recording.ID == e.Tracks[0].ExternalID
}

// 只登记新的文件与输入状态。以前核对不过留下的结论恢复为已匹配，已匹配的结论不动。
// 这里没有查询来源，checked_at（最近一次成功查询的时刻）保持原值。
func (w *Worker) keepSelectedLink(ctx context.Context, u *unit, e catalog.CurationEvidence) error {
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockEditionEvidence(ctx, tx, w.writer, u.releaseState, e, "", false); err != nil {
		return err
	}
	var matched bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz' AND status='matched')`, e.ID).Scan(&matched); err != nil {
		return err
	}
	if !matched {
		if err := curation.SaveReleaseMatchResult(ctx, tx, e.ID, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "matched"}); err != nil {
			return err
		}
	}
	if err := registerLinkedState(ctx, tx, e, w.opts.Now().UTC()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return errReleaseChanged
}

func existingLinkMatch(ctx context.Context, e catalog.CurationEvidence, r sources.ReleaseFinder, f sources.RecordingFinder) (MatchResult, error) {
	if e.ExternalID != "" {
		release, err := queryResult(r.ReleaseByID(ctx, e.ExternalID))
		if err != nil {
			return MatchResult{}, err
		}
		if release.ID == "" {
			return uncertain(newMatch("album", "tag_id"), "existing_link"), nil
		}
		return DecideAlbum(e, "tag_id", []sources.Release{release}), nil
	}
	recording, err := queryResult(f.RecordingByID(ctx, e.Tracks[0].ExternalID))
	if err != nil {
		return MatchResult{}, err
	}
	if recording.ID == "" {
		return uncertain(newMatch("single", "tag_id"), "existing_link"), nil
	}
	return DecideSingle(e, "tag_id", []sources.Recording{recording}), nil
}
