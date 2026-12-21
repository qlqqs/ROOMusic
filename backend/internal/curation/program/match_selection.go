package program

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (m *ModelMatcher) SelectMatch(ctx context.Context, id, actor, key string, in curation.MatchChoice) (curation.ReleaseMatchResult, error) {
	var out curation.ReleaseMatchResult
	if !uuid.Valid(id) || !uuid.Valid(actor) || !uuid.Valid(key) || !uuid.Valid(in.ExternalID) || !uuid.Valid(in.SnapshotID) || in.Source != apicontract.MusicBrainz {
		return out, operations.Invalid("invalid_input", i18n.T("选择参数无效。", "The selection parameters are invalid."))
	}
	// 事务外先取所选条目的详情；锁内若候选已变，prepareSelected 按状态已变化处理。
	detail, err := m.selectionDetail(ctx, id, in)
	if err != nil {
		return out, err
	}
	// 在多步治理操作之间串行化同张发行的选择。事务关闭自动释放锁。
	serial, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer serial.Rollback()
	if err := lockMatchSelection(ctx, serial, id); err != nil {
		return out, err
	}
	var raw, candidates []byte
	var snapshot, status, files string
	err = serial.QueryRowContext(ctx, `SELECT coalesce(m.snapshot_id::text,''),m.status,m.selection,m.candidates,s.file_digest FROM curation_release_match_results m JOIN curation_work_states s ON s.subject='release' AND s.target_id=m.release_id JOIN curation_eligible_releases e ON e.id=s.target_id WHERE m.release_id=$1 AND m.source=$2 AND s.file_digest=curation_release_file_digest(m.release_id) AND NOT EXISTS(SELECT FROM curation_active_match_dismissals d WHERE d.release_id=m.release_id AND d.source=m.source)`, id, in.Source).Scan(&snapshot, &status, &raw, &candidates, &files)
	if errors.Is(err, sql.ErrNoRows) {
		return out, staleItem()
	}
	if err != nil {
		return out, err
	}
	readResult := func() (curation.ReleaseMatchResult, error) {
		rows, err := m.writer.ReleaseMatchResults(ctx, id)
		for _, r := range rows {
			if r.Source == in.Source {
				return r, nil
			}
		}
		return out, err
	}
	var saved struct {
		Key        string
		SnapshotID string `json:"snapshot_id"`
		Input      string
		Plan       json.RawMessage
		curation.MatchSelection
	}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &saved); err != nil {
			return out, err
		}
		if saved.Key != key || saved.SnapshotID != in.SnapshotID || saved.ExternalID != in.ExternalID || saved.SelectedBy != actor {
			return out, staleItem()
		}
		if status == "matched" {
			result, err := readResult()
			if err == nil && result.Selection == nil {
				return out, staleItem()
			}
			return result, err
		}
	}
	if status != "conflict" || snapshot != in.SnapshotID {
		return out, staleItem()
	}
	var rows []Candidate
	if err = json.Unmarshal(candidates, &rows); err != nil {
		return out, err
	}
	var selected Candidate
	for _, c := range rows {
		if c.ExternalID == in.ExternalID {
			selected = c
			break
		}
	}
	if selected.ExternalID == "" {
		return out, staleItem()
	}
	var plan MatchPlan
	if len(saved.Plan) > 0 {
		plan, err = m.ResumeConfirmation(ctx, curation.PendingItem{TargetID: id, InputDigest: saved.Input}, saved.Plan)
	} else {
		e, err := m.evidence(ctx, m.db, id)
		if err != nil {
			return out, err
		}
		selected.Source = in.Source
		plan, err = m.prepareSelected(ctx, e, selected, detail)
		if err != nil {
			return out, err
		}
	}
	if err != nil {
		return out, err
	}
	plan.write.links.RequireAll = true
	proof, err := plan.ConfirmationSnapshot()
	if err != nil {
		return out, err
	}
	receipt := jsonValue(map[string]any{"external_id": in.ExternalID, "selected_by": actor, "snapshot_id": snapshot, "key": key, "input": plan.item.InputDigest, "plan": json.RawMessage(proof)})
	source := curation.Source{WriterLevel: catalog.LevelProgramExternal, Kind: "source", Provider: in.Source, BasisText: i18n.T("人工选定", "Selected manually")}
	opt := ApplyOptions{Key: key, ConfirmedBy: actor, Source: source}
	var previousConflict []byte
	opt.checkSelection = func(ctx context.Context, tx *sql.Tx) error {
		if previousConflict == nil {
			var err error
			previousConflict, err = priorSelectionResult(ctx, tx, id, key)
			if err != nil {
				return err
			}
			if previousConflict == nil {
				return staleItem()
			}
		}
		// 第一个治理操作与重放方案同事务保存；其他候选不能接管半完成的操作。
		res, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET selection=coalesce(selection,$5::jsonb)
 WHERE release_id=$1 AND source=$2 AND snapshot_id=$3 AND status='conflict' AND curation_release_file_digest(release_id)=$4
 AND NOT EXISTS (SELECT FROM curation_active_match_dismissals WHERE release_id=$1 AND source=$2)
 AND (selection IS NULL OR selection->>'key'=$6)`, id, in.Source, snapshot, files, receipt, key)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return staleItem()
		}
		return err
	}
	opt.Finish = func(ctx context.Context, tx *sql.Tx, ids []string) error {
		if len(ids) == 0 {
			return staleItem()
		}
		if _, err := tx.ExecContext(ctx, `UPDATE operations SET before_state=jsonb_set(before_state,'{previous_conflict}',$2::jsonb),origin=origin || $3::jsonb WHERE id=$1`, ids[0], previousConflict, jsonValue(operations.EntryOrigin(ctx))); err != nil {
			return err
		}
		saved := map[string]any{"external_id": in.ExternalID, "selected_by": actor, "selected_at": time.Now().UTC(), "operation_ids": ids, "key": key, "snapshot_id": snapshot}
		_, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET selection=$3,snapshot_id=coalesce(snapshot_id,$4::uuid),match_operation_id=$5 WHERE release_id=$1 AND source=$2`, id, in.Source, jsonValue(saved), snapshot, ids[0])
		if err != nil {
			return err
		}
		for _, kind := range []string{"release_match", "recording_match"} {
			if err := curation.ResolvePendingItems(ctx, tx, id, kind, "user_selected"); err != nil {
				return err
			}
		}
		return nil
	}
	if _, err = m.Apply(ctx, plan, opt); err != nil {
		return out, err
	}
	return readResult()
}

// selectionDetail 不加锁读一次冲突候选，为所选条目取详情。已保存方案（续做）或没有这个候选时不请求，交给锁内的判断。
func (m *ModelMatcher) selectionDetail(ctx context.Context, id string, in curation.MatchChoice) (*selectedDetail, error) {
	var raw []byte
	var resumed bool
	err := m.db.QueryRowContext(ctx, `SELECT candidates, coalesce(selection ? 'plan',false) FROM curation_release_match_results WHERE release_id=$1 AND source=$2 AND status='conflict'`, id, in.Source).Scan(&raw, &resumed)
	if errors.Is(err, sql.ErrNoRows) || err == nil && resumed {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []Candidate
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	for _, c := range rows {
		if c.ExternalID == in.ExternalID {
			c.Source = in.Source
			return m.fetchSelected(ctx, c), nil
		}
	}
	return nil, nil
}

func lockMatchSelection(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,1))`, id)
	return err
}

func priorSelectionResult(ctx context.Context, tx *sql.Tx, id, key string) ([]byte, error) {
	var previous []byte
	err := tx.QueryRowContext(ctx, `SELECT (SELECT jsonb_build_object('match',to_jsonb(m)-'selection',
 'work',jsonb_build_object('file_digest',s.file_digest,'input_digest',s.input_digest,'identity_digest',s.identity_digest,
 'gap_digest',s.gap_digest,'match_rule_version',s.match_rule_version,'local_rule_version',s.local_rule_version,
 'next_attempt_at',s.next_attempt_at,'result',s.result-'judge'-'retry'))
 FROM curation_release_match_results m JOIN curation_work_states s ON s.subject='release' AND s.target_id=m.release_id
 WHERE m.release_id=$1 AND m.source='musicbrainz' AND (m.status='conflict' OR m.status='unmatched' AND s.status='unmatched' AND $2='')
 AND (m.selection IS NULL OR m.selection->>'key'=$2)
 AND s.file_digest=curation_release_file_digest(m.release_id) FOR UPDATE OF m)`, id, key).Scan(&previous)
	return previous, err
}

func selectedValue(s string) i18n.Text {
	if value := summaryText(s); value != "" {
		return i18n.T(value, value)
	}
	return i18n.T("未提供", "Not provided")
}

// selectedDetail 是所选条目的 MusicBrainz 详情，由 fetchSelected 在事务外取得，事务内只核对与使用。
// 请求失败时记下错误，由 prepareSelected 在原先请求的位置返回，先报的仍是状态已变化等锁内判断。
type selectedDetail struct {
	release   *sources.Release
	recording *sources.Recording
	err       error
}

// fetchSelected 按候选的类型向来源请求详情。调用方不得持有事务。
func (m *ModelMatcher) fetchSelected(ctx context.Context, selected Candidate) *selectedDetail {
	if selected.Entity == "recording" {
		finder, ok := m.sources.RecordingFinder(selected.Source)
		if !ok {
			return &selectedDetail{err: sources.ErrUnavailable}
		}
		rec, err := finder.RecordingByID(ctx, selected.ExternalID)
		if err := selectedDetailError(selected.ExternalID, rec.ID, err); err != nil {
			return &selectedDetail{err: err}
		}
		return &selectedDetail{recording: &rec}
	}
	finder, ok := m.sources.ReleaseFinder(selected.Source)
	if !ok {
		return &selectedDetail{err: sources.ErrUnavailable}
	}
	r, err := finder.ReleaseByID(ctx, selected.ExternalID)
	if err := selectedDetailError(selected.ExternalID, r.ID, err); err != nil {
		return &selectedDetail{err: err}
	}
	return &selectedDetail{release: &r}
}

// prepareSelected 用事务外取得的详情生成对应方案；详情缺失或类型与候选不符时按状态已变化处理，请求失败时返回当时的错误。
func (m *ModelMatcher) prepareSelected(ctx context.Context, e catalog.CurationEvidence, selected Candidate, detail *selectedDetail) (MatchPlan, error) {
	existing := cmp.Or(e.ExternalID, e.ReleaseGroupMatchID)
	target, id := "release", e.ID
	if selected.Entity == "recording" {
		if e.CandidateKind != "loose_unknown" || len(e.Tracks) != 1 {
			return MatchPlan{}, operations.Invalid("invalid_input", i18n.T("录音对应仅适用于单轨散曲。", "Recording matches are available only for standalone single-track releases."))
		}
		target, id = "track", e.Tracks[0].ID
		existing = cmp.Or(existing, e.Tracks[0].ExternalID)
	} else if e.CandidateKind == "loose_unknown" {
		return MatchPlan{}, operations.Invalid("invalid_input", i18n.T("请为散曲选择录音对应。", "Select a recording match for the standalone track."))
	}
	if existing != "" {
		title := selectedValue(e.Title)
		return MatchPlan{}, operations.Conflict("already_matched", i18n.T(
			"本地《"+title.Zh+"》已有 MusicBrainz 对应 "+existing+"，此次选择的是 "+selected.ExternalID+"。请先撤销原对应。",
			"Local item \""+title.En+"\" already matches MusicBrainz ID "+existing+". You selected "+selected.ExternalID+". Undo the existing match first.",
		))
	}
	if hasMarker(e.Suppressions, target, id, "external_link", "musicbrainz\x00"+selected.ExternalID) {
		title := selectedValue(e.Title)
		return MatchPlan{}, operations.Conflict("suppressed", i18n.T(
			"本地《"+title.Zh+"》与 MusicBrainz 编号 "+selected.ExternalID+" 的对应已忽略。请先在自动整理设置中取消忽略。",
			"The match between local item \""+title.En+"\" and MusicBrainz ID "+selected.ExternalID+" is ignored. Unignore it in automatic curation settings first.",
		))
	}

	match := newMatch("album", selected.Method)
	match.Status, match.Rule = "matched", "selected"
	if target == "track" {
		if detail != nil && detail.err != nil {
			return MatchPlan{}, detail.err
		}
		if detail == nil || detail.recording == nil {
			return MatchPlan{}, staleItem()
		}
		rec := *detail.recording
		match.Mode, match.Level, match.Recording = "single", "recording", &rec
		match.Pairs = []TrackPair{{TrackID: id, RecordingID: rec.ID}}
		match.Candidates = recordingCandidates(selected.Method, []sources.Recording{rec})
	} else {
		if detail != nil && detail.err != nil {
			return MatchPlan{}, detail.err
		}
		if detail == nil || detail.release == nil {
			return MatchPlan{}, staleItem()
		}
		r := *detail.release
		if r.Group.ID != "" && hasMarker(e.Suppressions, "release_group_match", e.ID, "external_link", "musicbrainz\x00"+r.Group.ID) {
			return MatchPlan{}, operations.Conflict("suppressed", i18n.Tf("所选发行所属的发行组 %s 已忽略。", "The selected release belongs to release group %s, which is ignored.", r.Group.ID))
		}
		match.Level, match.Release, match.GroupID = "release", &r, r.Group.ID
		match.Candidates = []Candidate{releaseCandidate(selected.Method, r)}
		match.Pairs, match.SelectedTrackIDs = selectedPairs(e, r)
		if err := checkSelectedTrackLinks(e, match.Pairs); err != nil {
			return MatchPlan{}, err
		}
	}
	match.Candidates[0].Entity = match.Level
	p, err := planMatch(ctx, m.db, e, match)
	if err != nil {
		return MatchPlan{}, err
	}
	p.links.RequireAll = true
	item := curation.PendingItem{TargetID: e.ID, InputDigest: ReleaseDigest(e)}
	return MatchPlan{write: p, match: match, item: item, Target: e.Title}, nil
}

func selectedDetailError(want, got string, err error) error {
	if errors.Is(err, sources.ErrNotFound) || err == nil && got == "" {
		return operations.NotFound("not_found", i18n.Tf("MusicBrainz 中没有匹配的条目。所选编号：%s", "No MusicBrainz entry matches the selected ID %s", want))
	}
	if err == nil && got != want {
		return sources.ErrUnavailable
	}
	return err
}

func checkSelectedTrackLinks(e catalog.CurationEvidence, pairs []TrackPair) error {
	tracks := make(map[string]catalog.CurationTrack, len(e.Tracks))
	for _, t := range e.Tracks {
		tracks[t.ID] = t
	}
	for _, pair := range pairs {
		t := tracks[pair.TrackID]
		codes := linkConflicts(e, "track", t.ID, t.ExternalID, pair.RecordingID)
		if slices.Contains(codes, "suppressed") {
			title := selectedValue(t.Title)
			message := i18n.Tf(
				"第 %d 碟第 %d 首《%[3]s》与外部录音 %s 的对应已忽略。请先在自动整理设置中取消忽略。",
				"The match between disc %d, track %d \"%[5]s\" and external recording %[4]s is ignored. Unignore it in automatic curation settings first.",
				t.Disc, t.Position, title.Zh, pair.RecordingID, title.En,
			)
			err := operations.Conflict("suppressed", message)
			err.Details = map[string]string{"conflicts": "suppressed"}
			return err
		}
		if slices.Contains(codes, "existing_link") {
			title := selectedValue(t.Title)
			return operations.Conflict("already_matched", i18n.T(
				"曲目《"+title.Zh+"》已有录音对应 "+t.ExternalID+"，此次选择的录音是 "+pair.RecordingID,
				"Track \""+title.En+"\" already matches recording "+t.ExternalID+". You selected recording "+pair.RecordingID,
			))
		}
	}
	return nil
}
