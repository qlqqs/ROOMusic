package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const pageSize = 100

type pageStates struct {
	providers                                descriptionProviders
	releases, artworks, lyrics, descriptions map[string]curation.WorkState
	fingerprintAvailable                     bool
}

func (w *Worker) walk(ctx context.Context, lyrics bool, _ func() error, _ bool) error {
	subject := "release"
	if lyrics {
		subject = "lyrics"
	}
	w.marker = nil
	return w.drainQueues(ctx, []string{subject})
}

func subjectDigest(subject string, e catalog.CurationEvidence, id string) string {
	switch subject {
	case "release":
		return ReleaseDigest(e)
	case "artwork":
		return ArtworkDigest(e)
	case "album_description":
		return descriptionDigest(e)
	default:
		for _, t := range e.Tracks {
			if t.ID == id {
				return LyricsDigest(e, t)
			}
		}
		return ""
	}
}

func skipDismissedMatch(state curation.WorkState, files string) bool {
	if state.DismissedFileDigest == "" || state.DismissedFileDigest != files || state.ManualRequestedAt != nil {
		return false
	}
	if state.Status == "try_later" {
		review, _ := previousReview(state)
		return !review.Manual
	}
	return true
}

// queryErrorWaiting 表示查询出错的发行文件和规则都没变，还没到自动重试的时间。
func queryErrorWaiting(state curation.WorkState, now time.Time) bool {
	return state.Status == "query_error" && state.MatchRuleVersion == MatchRuleVersion && state.RequeryMatchVersion != MatchRuleVersion &&
		(state.NextAttemptAt == nil || now.Before(*state.NextAttemptAt))
}

func needsWork(subject string, state curation.WorkState, digest string, now time.Time, fingerprintAvailable bool) bool {
	if digest == "" || subject == "release" && skipDismissedMatch(state, digest) {
		return false
	}
	previous := state.InputDigest
	if subject == "release" {
		if state.Status == "unmatched" || state.Status == "conflict" {
			r, _ := previousReview(state)
			if r.Judge != nil {
				return true
			}
		}
		if state.Status == "pending" || state.ManualRequestedAt != nil {
			return true
		}
		previous = state.FileDigest
	}
	if previous != digest || subject != "release" && state.RuleVersion != mediaRuleVersion(subject) {
		return true
	}
	if state.Status == "try_later" {
		// 资料的重试到没到期、来源恢复没有，由领取查询判断；投影不把等待行重新标成待处理。
		return subject == "release" && state.NextAttemptAt != nil && !now.Before(*state.NextAttemptAt)
	}
	if subject == "release" && state.RequeryMatchVersion == MatchRuleVersion {
		return true
	}
	if subject == "release" && (state.Status == "unmatched" || state.Status == "conflict" || state.Status == "matched" || state.Status == "query_error") {
		return state.NextAttemptAt != nil && !now.Before(*state.NextAttemptAt)
	}
	if !fingerprintAvailable || subject != "release" || (state.Status != "no_match" && state.Status != "uncertain") {
		return false
	}
	var last struct {
		Fingerprint *string  `json:"fingerprint"`
		Method      string   `json:"method"`
		Conflicts   []string `json:"conflicts"`
	}
	if json.Unmarshal(state.Result, &last) != nil {
		return false
	}
	if last.Fingerprint != nil {
		return *last.Fingerprint == "unavailable"
	}
	return (last.Method == "" || last.Method == "search") && !slices.Contains(last.Conflicts, "track_count")
}

func (w *Worker) fingerprintStep(ctx context.Context) (*FingerprintStep, error) {
	if err := w.sources.Check(ctx, "acoustid"); err != nil {
		switch failureCode(err) {
		case "not_found", "source_disabled":
			return nil, nil
		default:
			return nil, err
		}
	}
	f, ok := w.sources.FingerprintFinder("acoustid")
	if !ok || w.opts.Fingerprints == nil {
		return nil, nil
	}
	return &FingerprintStep{Finder: f, Prints: w.opts.Fingerprints}, nil
}

func subjectSource(subject string) string {
	switch subject {
	case "artwork":
		return "coverartarchive"
	case "album_description":
		return ""
	case "lyrics":
		return "lrclib"
	default:
		return "musicbrainz"
	}
}

// 旧的发行对应缺少操作后态。只有已核对为同一外部发行时，封面才可使用匹配结果中的组编号。
func subjectEvidence(subject string, e catalog.CurationEvidence, state curation.WorkState) catalog.CurationEvidence {
	if subject == "artwork" && state.Status == "matched" {
		e.ExternalGroupID = existingMatchGroup(e, state)
	}
	return e
}

type outcome struct {
	releaseFields map[string]catalog.CorrectionIntent
	snapshotID    string
	provider      string

	trackRequests           []curation.TrackRequest
	recordingSnapshotDigest string

	checkedAt                                                          time.Time
	status, group, trackFields, artistLinks, matchReason, releaseMerge string
	match                                                              MatchResult
	proposals                                                          []curation.ArtistCreditProposal
	review                                                             releaseReviewState
}

func (out outcome) updatesMatchResult() bool {
	return out.status == "matched" || out.status == "unmatched" || out.status == "conflict"
}

func (w *Worker) evaluate(ctx context.Context, u *unit, e catalog.CurationEvidence, fingerprintRequired bool) (out outcome, err error) {
	switch u.subject {
	case "artwork":
		out.status, err = w.applyArtwork(ctx, u, e)
	case "album_description":
		out.status, err = w.applyDescription(ctx, u, e, u.descriptions)
	case "lyrics":
		for _, t := range e.Tracks {
			if t.ID == u.id {
				if lyricsWithdrawal(t) {
					out.status = "done"
					err = u.write(ctx, "lyrics_withdrawal", func(batch, key string) error {
						return w.writer.WithdrawLyrics(ctx, t.ID, batch, key)
					})
				} else {
					out.status, err = w.applyLyrics(ctx, u, e, t)
				}
				break
			}
		}
	case "release":
		var m MatchResult
		m, err = w.searchRelease(ctx, u, e, fingerprintRequired)
		if err == nil {
			out, err = w.concludeMatch(ctx, u, e, m)
		}
		// 结论落库前补查艺人别名也属于当前步骤。
		if err != nil && !errors.Is(err, errReleaseChanged) && u.matchCursor.Step != "" {
			return out, &stepFailure{&u.matchCursor, err}
		}
	}
	return out, err
}

func (w *Worker) process(ctx context.Context, e *catalog.CurationEvidence, subject, id string, states pageStates) error {
	var state curation.WorkState
	item := queueItem{Subject: subject, TargetID: id, ReleaseID: e.ID}
	switch subject {
	case "release":
		state = states.releases[id]
		if skipDismissedMatch(state, e.FileDigest) {
			return nil
		}
		if req := snapshotRequest(state); req != nil && state.RedoRequestedAt == nil {
			return w.deferBackfill(ctx, item, w.backfillReleaseSnapshot(ctx, *e, state, *req))
		}
		if groupID := albumTypeBackfillGroup(*e, state); groupID != "" && state.ManualRequestedAt == nil {
			return w.deferBackfill(ctx, item, w.backfillAlbumType(ctx, *e, state, groupID))
		}
	case "artwork":
		state = states.artworks[id]
	case "album_description":
		state = states.descriptions[id]
		providers, err := w.descriptionProviders(ctx)
		if err != nil {
			return err
		}
		states.providers = providers
		e.DescriptionProviders = providers.forRelease(*e)
	case "lyrics":
		state = states.lyrics[id]
	}
	input := subjectEvidence(subject, *e, states.releases[e.ID])
	digest := subjectDigest(subject, input, id)
	workDigest := digest
	version := mediaRuleVersion(subject)
	var inputs releaseDigests
	var offline *MatchResult
	var review releaseReviewState
	if subject == "release" {
		inputs = releaseDigests{digest, IdentityDigest(input), GapDigest(input), input.FileDigest}
		// 旧基线与现有对应的维护一起提交，外部暂时失败时保留原状态。
		creditUpgrade := state.Status == "matched" && state.MatchRuleVersion != MatchRuleVersion && w.hasCachedCreditInput(input)
		if state.RedoRequestedAt == nil && state.RequeryMatchVersion == 0 && !(state.Status == "matched" && state.MatchRuleVersion != MatchRuleVersion && (matchMethod(state) == "model" || input.ReleaseGroupMatchID != "" || state.NextAttemptAt != nil)) && (state.FileDigest == input.FileDigest || state.FileDigest == "" && state.Status == "matched") && !creditUpgrade && state.InputDigest == digest && (state.IdentityDigest == "" || state.IdentityDigest == inputs.identity && state.LocalRuleVersion != LocalRuleVersion && state.MatchRuleVersion == MatchRuleVersion) {
			tracks, artists, merges := matchBackfills(state, input)
			if tracks || artists || merges {
				return w.deferBackfill(ctx, item, w.backfillMatch(ctx, e, state, states, tracks, artists, merges))
			}
		}
		var deferred bool
		var err error
		review, err = previousReview(state)
		if err != nil {
			return err
		}
		if state.ManualRequestedAt == nil && state.FileDigest == input.FileDigest && queryErrorWaiting(state, w.opts.Now()) {
			return nil
		}
		if state.RedoRequestedAt == nil {
			deferred, offline, err = w.prepareRelease(ctx, input, inputs, &state)
		} else if stateFullRequery(state, review) && state.DismissedFileDigest != "" && state.DismissedFileDigest == input.FileDigest {
			return errQueueUnchanged
		}
		if err != nil {
			return err
		}
		if state.TargetID != "" {
			states.releases[id] = state
		}
		if deferred {
			return nil
		}
		workDigest = inputs.file
		version = MatchRuleVersion
	}
	now := w.opts.Now()
	// 新启用的插件或更新的密钥可以补齐上一轮留下的空缺。
	ordinary := offline != nil || subject == "release" && state.FileDigest != input.FileDigest || needsWork(subject, state, workDigest, now, false) || subject != "release" && currentAttempt(ctx) != nil
	if subject == "release" && !ordinary {
		tracks, artists, merges := matchBackfills(state, input)
		if tracks || artists || merges {
			return w.deferBackfill(ctx, item, w.backfillMatch(ctx, e, state, states, tracks, artists, merges))
		}
	}
	if !ordinary && !needsWork(subject, state, workDigest, now, states.fingerprintAvailable) {
		return nil
	}
	if err := w.ready(ctx); err != nil {
		return err
	}
	u := unit{w: w, subject: subject, id: id, ruleVersion: version, generation: state.Generation + 1, releaseID: e.ID, inputDigest: digest, releaseState: states.releases[e.ID]}
	u.descriptions = states.providers
	u.offline = offline != nil
	u.programOnly = subject == "release" && (state.ManualRequestedAt != nil || state.Status == "try_later" && review.Manual)
	review.Manual = u.programOnly
	if subject == "release" {
		u.releaseInput, u.identityDigest = &input, inputs.identity
	}
	var out outcome
	var err error
	if offline != nil {
		out, err = w.concludeMatch(ctx, &u, input, *offline)
	} else {
		out, err = w.evaluate(ctx, &u, input, !ordinary)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	state.Subject, state.TargetID, state.RuleVersion, state.InputDigest = subject, id, version, digest
	if subject == "release" {
		inputs.record(&state)
		state.MatchRuleVersion, state.RequeryMatchVersion = version, 0
	}
	// 保存失败时从这份状态起算，不带本次结论改过的字段。
	pending := state
	fail := func(err error) error {
		if queueHandles(ctx, err) {
			return err
		}
		if subject != "release" {
			return w.deferMedia(ctx, e, pending, states, u.source(), err)
		}
		var failed *stepFailure
		if !errors.As(err, &failed) {
			failed = &stepFailure{&u.matchCursor, err}
		}
		return w.saveQueryFailure(ctx, pending, states.releases[id], failed)
	}
	if err != nil {
		return fail(err)
	}
	// 出站期间或过滤写入时也可能失去权限，保存结论或退避前再次核对。
	if u.source() != "" {
		if err := w.sources.Check(ctx, u.source()); err != nil {
			return err
		}
	}
	if err := w.ready(ctx); err != nil {
		return err
	}
	if out.status == "try_later" {
		// 封面写入成功而文件缺失：换一代幂等键，下次重写文件。
		next := w.opts.Now().Add(mediaRetryDelay(state.RetryCount))
		state.Status, state.NextAttemptAt, state.RetryCount, state.Generation = "try_later", &next, state.RetryCount+1, u.generation
		state.Result = nil
		return w.saveConclusion(ctx, e, state, out, states, u.source())
	}
	state.Status, state.Attempts, state.Generation = out.status, state.Attempts+1, u.generation
	state.RetryCount, state.NextAttemptAt, state.Result = 0, nil, nil
	if subject != "release" && out.status != "done" && len(u.skippedSources) > 0 {
		state.Result = jsonValue(map[string]any{"skipped_sources": u.skippedSources})
	}
	out.checkedAt = w.opts.Now().UTC()
	if out.status == "unmatched" && out.matchReason != "candidates_revoked" || out.status == "conflict" && slices.Contains(out.match.Conflicts, "ambiguous_editions") {
		now = out.checkedAt
		next := now.Add(90 * 24 * time.Hour)
		state.NextAttemptAt = &next
		out.review.UnlistedSince = &now
		if review.UnlistedSince != nil {
			out.review.UnlistedSince = review.UnlistedSince
			out.review.RecheckedAt = &now
		}
	}
	if out.status == "matched" && out.match.reviewEdition() {
		next := out.checkedAt.Add(editionReviewInterval)
		state.NextAttemptAt = &next
	}
	out.review.Reason = out.matchReason
	if err := w.saveConclusion(ctx, e, state, out, states, u.source()); err != nil {
		return fail(err)
	}
	if out.status == "matched" && out.match.Release != nil {
		if err := w.deferBackfill(ctx, item, w.finishEditionMerge(ctx, &u, *out.match.Release)); errors.Is(err, errAlbumWaiting) {
			// 结论已保存，只有并入没做完；重新投影，让它作为补写排队，也让封面等资料照常入队。
			return errReleaseChanged
		} else if err != nil {
			return err
		}
		_, err = w.db.ExecContext(ctx, `UPDATE curation_work_states SET result=result || '{"release_merge":"done"}'::jsonb WHERE subject='release' AND target_id=$1 AND generation=$2 AND status='matched'`, e.ID, state.Generation)
	}
	return err
}

func (w *Worker) saveConclusion(ctx context.Context, e *catalog.CurationEvidence, state curation.WorkState, out outcome, states pageStates, source string) error {
	for {
		err := w.saveConclusionOnce(ctx, e, state, out, states)
		if !retrySnapshot(err) {
			return err
		}
		// 并行队列可能只改了同一行的排队投影。保留已取回的结论，用新快照复核证据。
		if err := w.ready(ctx); err != nil {
			return err
		}
		if source != "" {
			if err := w.sources.Check(ctx, source); err != nil {
				return err
			}
		}
	}
}

func (w *Worker) saveConclusionOnce(ctx context.Context, e *catalog.CurationEvidence, state curation.WorkState, out outcome, states pageStates) error {
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var entries map[string]catalog.CurationEvidence
	if state.Subject == "lyrics" {
		entries, err = catalog.LoadLyricsEvidence(ctx, tx, e.ID, state.TargetID, false)
	} else {
		entries, err = catalog.LoadCurationEvidence(ctx, tx, []string{e.ID}, w.writer.ArtworkExists)
	}
	if err != nil {
		return err
	}
	fresh, visible := entries[e.ID]
	if !visible {
		return errReleaseChanged
	}
	fresh.DescriptionProviders = states.providers.forRelease(fresh)
	postDigest := subjectDigest(state.Subject, subjectEvidence(state.Subject, fresh, states.releases[e.ID]), state.TargetID)
	if postDigest == "" {
		return errReleaseChanged
	}
	var postIdentity string
	if state.Subject == "release" {
		if fresh.FileDigest != state.FileDigest {
			return errReleaseChanged
		}
		postIdentity = IdentityDigest(fresh)
	}
	if postDigest != state.InputDigest || state.Subject == "release" && postIdentity != state.IdentityDigest {
		expected := *e
		switch {
		case state.Subject == "release" && out.status == "matched":
			expected = afterMatch(expected, fresh, out)
		case state.Subject != "release" && (out.status == "done" || out.status == "try_later"):
			expected = afterMedia(*e, fresh, state.Subject, state.TargetID)
		}
		if subjectDigest(state.Subject, subjectEvidence(state.Subject, expected, states.releases[e.ID]), state.TargetID) != postDigest ||
			state.Subject == "release" && IdentityDigest(expected) != postIdentity {
			return errReleaseChanged
		}
	}
	state.InputDigest = postDigest
	if state.Subject == "release" {
		releaseDigests{postDigest, postIdentity, GapDigest(fresh), fresh.FileDigest}.record(&state)
		state.Result = releaseResult(out)
		if err := curation.SaveArtistCreditProposals(ctx, tx, e.ID, postIdentity, out.proposals); err != nil {
			return err
		}
		if !out.match.Offline && out.status == "matched" {
			if err := saveNameDifferences(ctx, tx, fresh, out.match); err != nil {
				return err
			}
		}
		if err := resolveLegacyMatchItems(ctx, tx, fresh, state, out.match); err != nil {
			return err
		}
	}
	if state.Subject == "release" {
		// 与模型结项沿用相同锁序，在待定项之后锁定工作状态并复核取证时的结论。
		var generation int
		var patrolRevision int64
		var status string
		previous := states.releases[e.ID]
		err := tx.QueryRowContext(ctx, `SELECT generation,status,patrol_revision FROM curation_work_states
 WHERE subject='release' AND target_id=$1 FOR UPDATE`, e.ID).Scan(&generation, &status, &patrolRevision)
		// 外部写入接替本地推断后，媒体队列的投影可将同代 pending 标为 done。
		// 上方已逐项复核本次写入的后态；真实执行结论会推进 generation。
		projectedDone := out.status == "matched" && previous.Status == "pending" && status == "done" && patrolRevision == previous.PatrolRevision
		if errors.Is(err, sql.ErrNoRows) || err == nil && (generation != previous.Generation || status != previous.Status && !projectedDone || (out.status != "matched" && patrolRevision != previous.PatrolRevision)) {
			return errReleaseChanged
		}
		if err != nil {
			return err
		}
	}
	if state.Subject == "release" && out.updatesMatchResult() {
		if out.status == "matched" && !out.match.Offline {
			state.AlbumTypeVersion = AlbumTypeRuleVersion
		}
		checked := out.checkedAt
		r := curation.ReleaseMatchResult{SnapshotID: out.snapshotID, Source: "musicbrainz", Status: out.status, CheckedAt: &checked, Reason: out.matchReason, Conflicts: out.resultConflicts(), AcceptedDifferences: out.match.AcceptedDifferences, FoundViaHint: out.match.FoundViaHint, MultipleEditions: out.match.MultipleEditions}
		if out.status == "conflict" {
			rows := out.match.modelCandidates()
			for i := range rows {
				rows[i].Entity = "release"
				if out.match.Mode == "single" {
					rows[i].Entity = "recording"
					if rows[i].Recording != nil && len(fresh.Tracks) == 1 {
						rows[i].Verification = verifyRecording(fresh, *rows[i].Recording)
						rows[i].Verification.Method = rows[i].Method
					}
				}
				if rows[i].Release != nil {
					for _, medium := range rows[i].Release.Media {
						if medium.Format != "" && !slices.Contains(rows[i].Medium, medium.Format) {
							rows[i].Medium = append(rows[i].Medium, medium.Format)
						}
					}
				}
			}
			r.Candidates = jsonValue(conflictDisplayCandidates(rows))
			r.SnapshotID = curation.DerivedKey(e.ID, digest([]any{state.Generation, state.FileDigest, rows}))
		}
		err := curation.SaveReleaseMatchResult(ctx, tx, e.ID, r)
		if err != nil {
			return err
		}
	}
	if err := curation.SaveWorkState(ctx, tx, state); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if state.Subject == "release" {
		states.releases[e.ID] = state
	}
	*e = fresh
	return nil
}

func afterMedia(before, after catalog.CurationEvidence, subject, id string) catalog.CurationEvidence {
	if subject == "album_description" {
		before.Description = after.Description
	} else if subject == "artwork" {
		before.ExternalArtwork, before.ArtworkFile = after.ExternalArtwork, after.ArtworkFile
	} else {
		before.Tracks = slices.Clone(before.Tracks)
		target := slices.IndexFunc(after.Tracks, func(t catalog.CurationTrack) bool { return t.ID == id })
		if target >= 0 {
			for i, t := range before.Tracks {
				if t.ID == id {
					before.Tracks[i].ExternalLyrics = after.Tracks[target].ExternalLyrics
					break
				}
			}
		}
	}
	return before
}

func afterMatchFields(before, after catalog.CurationEvidence, fields map[string]catalog.CorrectionIntent) catalog.CurationEvidence {
	auto := maps.Clone(before.Automatic)
	if auto == nil {
		auto = make(map[string]bool)
	}
	for field := range fields {
		if field == "album_types" && after.Automatic["album_type"] {
			auto["album_type"] = true
		}
		if after.Automatic[field] {
			auto[field] = true
		}
	}
	before.Automatic = auto
	return before
}

func usesScanArtist(t catalog.CurationTrack) bool {
	return !t.ArtistCorrected && !t.ArtistAutomatic && t.Artist == t.ScanArtist
}

// 艺人投影会按扫描署名恢复展示顺序。只认可从原扫描值到该计算结果的单向变化。
func afterProjectedArtists(before, after catalog.CurationEvidence) catalog.CurationEvidence {
	before.Tracks = slices.Clone(before.Tracks)
	for i := range min(len(before.Tracks), len(after.Tracks)) {
		t, fresh := &before.Tracks[i], after.Tracks[i]
		if t.ID == fresh.ID && t.Artist != fresh.Artist && usesScanArtist(*t) && usesScanArtist(fresh) &&
			metadata.CanonicalTrackArtist(t.Artist) == fresh.Artist {
			t.Artist, t.ScanArtist, t.EffectiveArtist = fresh.Artist, fresh.Artist, fresh.Artist
		}
	}
	return before
}

// 只允许本次匹配计划的新增对应、自动字段以及归入目标组改变摘要。
// 输入若有其他变化，重新判定，避免把旧候选登记在新的输入上。
func afterMatch(before, after catalog.CurationEvidence, out outcome) catalog.CurationEvidence {
	before = afterGroupMatch(before, after, out)
	if r := out.match.Release; r != nil {
		if before.ExternalID == "" && after.ExternalID == r.ID {
			before.ExternalID, before.ExternalGroupID = r.ID, r.Group.ID
		}
		if out.group == "joined" && after.GroupChangeSource == "curation" && after.GroupExternalID == r.Group.ID {
			before.GroupID, before.GroupChangeSource = after.GroupID, after.GroupChangeSource
			before.GroupExternalID = after.GroupExternalID
		}
		if out.group == "linked" && after.GroupExternalID == r.Group.ID {
			before.GroupExternalID = r.Group.ID
		}
		before = afterMatchFields(before, after, out.releaseFields)
	}
	partners := make(map[string]string, len(out.match.Pairs))
	for _, p := range out.match.Pairs {
		partners[p.TrackID] = p.RecordingID
	}
	trackFields := make(map[string]map[string]catalog.CorrectionIntent)
	for _, req := range out.trackRequests {
		trackFields[req.TrackID] = req.Fields
	}
	before = afterProjectedArtists(before, after)
	for i := range before.Tracks {
		t := &before.Tracks[i]
		if i >= len(after.Tracks) || after.Tracks[i].ID != t.ID {
			continue
		}
		fresh := after.Tracks[i]
		if t.ExternalID == "" && partners[t.ID] == fresh.ExternalID {
			t.ExternalID = fresh.ExternalID
		}
		fields := trackFields[t.ID]
		if fresh.TitleAutomatic && !fresh.TitleCorrected && fresh.LocalTitle == "" && fields["title"].Value == fresh.EffectiveTitle {
			t.LocalTitle = ""
		}
		if fresh.ArtistAutomatic && !fresh.ArtistCorrected && fresh.LocalArtist == "" && fields["artist"].Value == fresh.EffectiveArtist {
			t.LocalArtist = ""
		}
	}
	return before
}

func (out outcome) resultConflicts() []string {
	// 名字查找未产生明确冲突时，来源结论记普通未匹配。
	if out.status == "unmatched" && out.matchReason == "" {
		return []string{}
	}
	return out.match.Conflicts
}

func releaseResult(out outcome) []byte {
	type blockedCandidate struct {
		ID        string   `json:"external_id"`
		Conflicts []string `json:"conflicts"`
	}
	m := out.match
	r := struct {
		releaseReviewState
		AcceptedDifferences []string           `json:"accepted_differences,omitempty"`
		FoundViaHint        bool               `json:"found_via_hint,omitempty"`
		Snapshot            *MatchSnapshot     `json:"match_snapshot,omitempty"`
		RecordingDigest     string             `json:"recording_snapshot_digest,omitempty"`
		Verification        *MatchVerification `json:"verification,omitempty"`
		Provider            string             `json:"provider,omitempty"`
		Blocked             []blockedCandidate `json:"blocked,omitempty"`
		Level               string             `json:"level,omitempty"`
		Rule                string             `json:"rule,omitempty"`
		Credits             []sources.Credit   `json:"credits,omitempty"`
		Mode                string             `json:"mode"`
		Method              string             `json:"method"`
		Fingerprint         string             `json:"fingerprint"`
		SkippedSources      map[string]string  `json:"skipped_sources,omitempty"`
		ExternalID          string             `json:"external_id,omitempty"`
		ExternalGroupID     string             `json:"external_group_id,omitempty"`
		Conflicts           []string           `json:"conflicts"`
		Group               string             `json:"group,omitempty"`
		ReleaseMerge        string             `json:"release_merge,omitempty"`
		ArtistLinks         string             `json:"artist_links,omitempty"`
		SnapshotFields      string             `json:"snapshot_fields,omitempty"`
		SnapshotVersion     int                `json:"snapshot_fields_version,omitempty"`
		TrackFields         string             `json:"track_fields,omitempty"`
	}{AcceptedDifferences: m.AcceptedDifferences, FoundViaHint: m.FoundViaHint, Provider: out.provider, Verification: m.Verification, releaseReviewState: out.review, Level: m.Level, Rule: m.Rule, Credits: m.Credits, ExternalGroupID: m.GroupID, Mode: m.Mode, Method: m.Method, Fingerprint: m.Fingerprint, Conflicts: out.resultConflicts(), Group: out.group, TrackFields: out.trackFields, ArtistLinks: out.artistLinks, ReleaseMerge: out.releaseMerge}
	if m.Fingerprint == "unavailable" {
		r.SkippedSources = map[string]string{"acoustid": "fingerprint"}
	}
	if out.recordingSnapshotDigest != "" || out.status == "conflict" || m.Snapshot.hasReleaseGroupSearch() ||
		out.status == "unmatched" && m.Method == "isrc" && m.Status == "no_match" && len(m.Snapshot.RecordingIDs) > 0 {
		r.Snapshot = &m.Snapshot
		r.RecordingDigest = out.recordingSnapshotDigest
	}
	if m.Release != nil {
		if out.snapshotID != "" {
			r.SnapshotFields = m.Release.ID
			r.SnapshotVersion = curation.SnapshotFieldsVersion
		}
		r.ExternalID, r.ExternalGroupID = m.Release.ID, m.Release.Group.ID
	}
	if out.matchReason == "candidates_revoked" {
		for _, c := range m.Candidates {
			r.Blocked = append(r.Blocked, blockedCandidate{c.ExternalID, c.Conflicts})
		}
	}
	if m.Recording != nil {
		r.ExternalID = m.Recording.ID
	}
	return jsonValue(r)
}

// 规则 111 以前，程序把没定下来的结论登记成 release_match / recording_match 交模型识别。
// 现在不再登记，但历史项仍可能留在库里，每次落下新结论时按结论结清。
func resolveLegacyMatchItems(ctx context.Context, tx *sql.Tx, e catalog.CurationEvidence, state curation.WorkState, m MatchResult) error {
	kind := "release_match"
	if m.Mode == "single" {
		kind = "recording_match"
	}
	// 新一轮程序结论使原先领取的识别失效；旧会话按原项 ID 提交时必须重新核对。
	if _, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='superseded',resolved_at=now(),updated_at=now()
	WHERE target_id=$1 AND kind IN ('release_match','recording_match') AND status='in_progress'`, e.ID); err != nil {
		return err
	}
	resolution := state.Status
	if m.Status == "matched" {
		resolution = "program_matched"
	}
	return curation.ResolvePendingItems(ctx, tx, e.ID, kind, resolution)
}

// 保存查询中断，不生成匹配结论、待定项或新的写入代次。
func (w *Worker) saveQueryFailure(ctx context.Context, state, before curation.WorkState, failed *stepFailure) error {
	retry := failed.retry
	a := currentAttempt(ctx)
	if a == nil {
		return failed.err
	}
	if a.item.Generation != before.Generation || a.item.InputDigest != state.IdentityDigest {
		return errReleaseChanged
	}
	state.FileDigest = a.item.Files
	retry.Files = a.item.Files
	source := "musicbrainz"
	var named *providerFailure
	if errors.As(failed, &named) {
		source = named.source
	}
	retry.Source = source
	prior, err := previousReview(before)
	if err != nil {
		return err
	}
	var last matchRetry
	if prior.Retry != nil && before.IdentityDigest == state.IdentityDigest && before.MatchRuleVersion == state.MatchRuleVersion {
		last = *prior.Retry
	}
	// 换了步骤重新计次；已经查询出错过的，每天的自动重试只有一次机会。
	if last.Kind == "" || last.Step != retry.Step && state.RetryCount < queryFailureLimit {
		state.RetryCount = 0
	}
	now := w.opts.Now().UTC()
	fault := func(first time.Duration) {
		state.RetryCount++
		var next time.Time
		state.Status, next = queryRetry(state.RetryCount, first, now)
		state.NextAttemptAt = &next
		w.logItemFailure(ctx, a.item, source, retry.Reason, failed.err)
	}
	badItem := errors.Is(failed, sources.ErrInvalidResponse) || errors.Is(failed, sources.ErrInvalidQuery) || errors.Is(failed, errLocalPrint)
	caused, atFault := true, false
	var pause, waiting *sources.QueuePause
	if !badItem && errors.As(sourceFailure(ctx, source, failed), &pause) {
		if atFault, err = w.itemAtFault(ctx, pause, ownFault(last.Kind, last.Source)); err != nil {
			return err
		}
	}
	switch {
	case badItem:
		retry.Kind, retry.Reason = "album", "invalid_response"
		if source == "local_fingerprint" {
			retry.Reason = "fingerprint_failed"
		}
		if errors.Is(failed, sources.ErrInvalidQuery) {
			retry.Reason = "invalid_query"
		}
		fault(sources.SourceRetryDelay(0))
		if state.Status == "query_error" && errors.Is(failed, errLocalPrint) {
			// 读文件超时等临时失败最多拖两次，第三次不带声纹，立即从名字查询接着查。
			retry.Step, retry.Fingerprint = "name", "unavailable"
			state.RetryCount, state.Status, state.NextAttemptAt = 0, "try_later", &now
		}
	case atFault:
		retry.Kind, retry.Reason = "album", "request_failed"
		fault(sourceFaultInterval)
	case pause != nil:
		retry.Kind, retry.Source, retry.Reason = "source", pause.Source, pause.Reason
		waiting, caused = pause, pause.Caused
		state.Status, state.NextAttemptAt = "try_later", &pause.RetryAt
		if before.Status == "query_error" && state.RetryCount >= queryFailureLimit && before.ManualRequestedAt == nil && before.RedoRequestedAt == nil {
			// 每天的自动重试碰上来源断开：仍停在查询出错，不拿它反复试探来源，来源恢复后再查。
			next := now.Add(queryErrorInterval)
			state.Status, state.NextAttemptAt = "query_error", &next
		}
	default:
		retry.Kind, retry.Reason = "album", "internal_error"
		fault(sources.SourceRetryDelay(0))
	}
	retry.FailedAt, retry.Since = failureTimes(last.FailedAt, last.Since, caused, now)
	if err := w.ready(ctx); err != nil {
		return err
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{state.TargetID}, w.writer.ArtworkExists)
	if err != nil {
		return err
	}
	e, ok := entries[state.TargetID]
	if !ok || IdentityDigest(e) != state.IdentityDigest {
		return errReleaseChanged
	}
	var locked int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM curation_work_states WHERE subject='release' AND target_id=$1 AND
        generation=$2 AND status=$3 AND updated_at=$4 AND queue_identity=$5 AND manual_requested_at IS NOT DISTINCT FROM $6::timestamptz AND curation_release_file_digest(target_id)=$7 FOR UPDATE`,
		state.TargetID, before.Generation, before.Status, before.UpdatedAt, state.IdentityDigest, before.ManualRequestedAt, retry.Files).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return errReleaseChanged
	}
	if err != nil {
		return err
	}
	var result map[string]json.RawMessage
	if len(state.Result) > 0 {
		if err := json.Unmarshal(state.Result, &result); err != nil {
			return err
		}
	}
	if result == nil {
		result = make(map[string]json.RawMessage)
	}
	if before.ManualRequestedAt != nil {
		result["manual_recheck"] = jsonValue(true)
	}
	result["retry"] = jsonValue(retry)
	if state.Status == "query_error" && stateFullRequery(before, prior) && hasRecheckableLink(e) {
		// 重查连续失败只记录原因；现有对应和来源结论继续生效。
		state.Status, state.NextAttemptAt = "matched", nil
		result["requery_error"] = jsonValue(retry.Reason)
		delete(result, "retry")
		delete(result, "manual_recheck")
	}
	state.Result = jsonValue(result)
	if err := curation.SaveWorkState(ctx, tx, state); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	w.dropPrints(state.TargetID)
	if current, err := w.alignWait(ctx, state, waiting); err != nil {
		return err
	} else if current != nil {
		return current
	}
	if state.Status == "try_later" {
		return errAlbumWaiting
	}
	return nil
}
