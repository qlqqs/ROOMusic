package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type ExternalMatchInput = curation.ExternalMatchInput

func normalizeExternalInput(in *ExternalMatchInput) error {
	if in.Source == "musicbrainz" {
		in.Source = ""
	}
	if strings.HasPrefix(in.Source, "plugin:") {
		if !uuid.Valid(in.ReleaseID) || in.Entity != "release" || in.MBID != "" || strings.TrimSpace(in.ExternalID) == "" || strings.ContainsRune(in.ExternalID, 0) || utf8.RuneCountInString(in.ExternalID) > 128 {
			return operations.Invalid("invalid_input", i18n.T("请提供发行编号和插件专辑编号。", "Provide the release ID and the plugin album ID."))
		}
		in.ReleaseID = strings.ToLower(in.ReleaseID)
		return nil
	}
	if in.ExternalID != "" || in.Source != "" || !uuid.Valid(in.ReleaseID) || !uuid.Valid(in.MBID) || in.Entity != "release" && in.Entity != "recording" {
		return operations.Invalid("invalid_input", i18n.T("请输入有效的发行编号、外部类型和 MusicBrainz 编号。", "Enter a valid release ID, external entry type, and MusicBrainz ID."))
	}
	in.ReleaseID, in.MBID = strings.ToLower(in.ReleaseID), strings.ToLower(in.MBID)
	return nil
}

type ExternalMatchPreview = curation.ExternalMatchPreview

type ExternalMatchResult = curation.ExternalMatchResult

// externalCandidate 是 MusicBrainz 编号选择对应的候选。
func externalCandidate(in ExternalMatchInput) Candidate {
	return Candidate{ExternalID: in.MBID, Entity: in.Entity, Method: "model", Source: "musicbrainz"}
}

// planExternal 用事务外取得的详情 detail 生成方案。
func (m *ModelMatcher) planExternal(ctx context.Context, tx *sql.Tx, in ExternalMatchInput, openMatchOnly bool, detail *selectedDetail) (MatchPlan, curation.WorkState, error) {
	var state curation.WorkState
	// 此处直接读目录证据。预览也经过这里，不能登记自动字段作废操作。
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{in.ReleaseID}, m.writer.ArtworkExists)
	if err != nil {
		return MatchPlan{}, state, err
	}
	e, visible := entries[in.ReleaseID]
	if !visible {
		return MatchPlan{}, state, operations.NotFound("not_found", i18n.T("发行不存在或不可见。", "The release is missing or unavailable."))
	}
	var eligible bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_eligible_releases WHERE id=$1)`, e.ID).Scan(&eligible); err != nil {
		return MatchPlan{}, state, err
	}
	if !eligible {
		title := selectedValue(e.Title)
		return MatchPlan{}, state, operations.Conflict("not_eligible", i18n.T(
			"《"+title.Zh+"》不符合整理条件。发行须有在库音频，且须归类为音乐。播客和有声书无法参与整理。",
			"\""+title.En+"\" is ineligible for curation. The release must have audio in the library and be classified as music. Podcasts and audiobooks are excluded.",
		))
	}
	if openMatchOnly {
		if err := checkOpenMatchResult(ctx, tx, in.ReleaseID); err != nil {
			return MatchPlan{}, state, err
		}
	}
	states, err := curation.LoadWorkStates(ctx, tx, "release", []string{e.ID})
	if err != nil {
		return MatchPlan{}, state, err
	}
	state = states[e.ID]
	if state.DismissedFileDigest != "" && state.DismissedFileDigest == e.FileDigest {
		return MatchPlan{}, state, staleItem()
	}
	plan, err := m.prepareSelected(ctx, e, externalCandidate(in), detail)
	return plan, state, err
}

func (m *ModelMatcher) PreviewExternal(ctx context.Context, in ExternalMatchInput, actor string) (ExternalMatchPreview, error) {
	return m.previewExternal(ctx, in, actor, false)
}

func (m *ModelMatcher) PreviewConflictExternal(ctx context.Context, in ExternalMatchInput, actor string) (ExternalMatchPreview, error) {
	return m.previewExternal(ctx, in, actor, true)
}

func (m *ModelMatcher) previewExternal(ctx context.Context, in ExternalMatchInput, actor string, openMatchOnly bool) (ExternalMatchPreview, error) {
	if err := normalizeExternalInput(&in); err != nil {
		return ExternalMatchPreview{}, err
	}
	ctx = curation.WithManualSourceActor(ctx, actor)
	var detail *selectedDetail
	if in.Source == "" {
		detail = m.fetchSelected(ctx, externalCandidate(in))
	}
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ExternalMatchPreview{}, err
	}
	defer tx.Rollback()
	if in.Source != "" {
		return m.previewPlugin(ctx, tx, in)
	}
	plan, _, err := m.planExternal(ctx, tx, in, openMatchOnly, detail)
	if err != nil {
		return ExternalMatchPreview{}, err
	}
	out := ExternalMatchPreview{Changes: []MatchChange{}, Target: plan.Target, Edition: plan.write.links.External, Level: plan.match.Level, MatchedMBID: in.MBID}
	if c := plan.match.Candidates[0]; c.Release != nil {
		out.Edition = curation.ExternalSummary{Title: c.Title, Artist: c.Artist, Date: c.Date, Country: c.Country, DiscCount: len(c.Release.Media), TrackCount: c.TrackCount}
	} else {
		out.Edition.TrackCount = 1
	}
	for _, field := range slices.Sorted(maps.Keys(plan.write.fields)) {
		out.Changes = append(out.Changes, MatchChange{Field: field, After: plan.write.fields[field].Value})
	}
	tracks := make(map[string]catalog.CurationTrack, len(plan.write.evidence.Tracks))
	for _, t := range plan.write.evidence.Tracks {
		tracks[t.ID] = t
	}
	for _, r := range plan.write.tracks {
		t := tracks[r.TrackID]
		for _, field := range slices.Sorted(maps.Keys(r.Fields)) {
			if field == "title" && (t.TitleCorrected || t.TitleAutomatic && t.LocalTitle == "") || field == "artist" && (t.ArtistCorrected || t.ArtistAutomatic && t.LocalArtist == "") {
				continue
			}
			out.Changes = append(out.Changes, MatchChange{Field: "track/" + r.TrackID + "/" + field, After: r.Fields[field].Value})
		}
	}
	return out, tx.Commit()
}

type externalMatchReceipt struct {
	ExternalMatchResult
	Message i18n.Stored `json:"message"`
}

func (m *ModelMatcher) SelectExternal(ctx context.Context, in ExternalMatchInput, actor, key string, origin operations.Origin, requestID string) (ExternalMatchResult, error) {
	var out ExternalMatchResult
	if err := normalizeExternalInput(&in); err != nil {
		return out, err
	}
	if !uuid.Valid(actor) || !uuid.Valid(key) || origin.Source != "web" && origin.Source != "chat" && origin.Source != "mcp" {
		return out, operations.Invalid("invalid_input", i18n.T("操作用户、请求标识或操作来源无效。", "The user, request ID, or source for this action is invalid."))
	}
	ctx = curation.WithManualSourceActor(ctx, actor)
	// MusicBrainz 详情在写事务外取得；写事务内照常核对证据、工作状态与匹配结论。
	// 请求前先记下发行状态，锁内不符即按状态已变化拒绝，报错与详情在事务内请求时一致。
	var detail *selectedDetail
	var baseline string
	if in.Source == "" {
		replayed, err := m.hasExternalReceipt(ctx, actor, key)
		if err != nil {
			return out, err
		}
		if !replayed {
			if baseline, err = externalBaseline(ctx, m.db, in.ReleaseID); err != nil {
				return out, err
			}
			detail = m.fetchSelected(ctx, externalCandidate(in))
		}
	}
	err := m.writer.MatchWrite(ctx, origin, requestID, func(tx *sql.Tx, writer *curation.Writer) error {
		if err := lockMatchSelection(ctx, tx, in.ReleaseID); err != nil {
			return err
		}
		saved, err := operations.LookupResult(ctx, tx, actor, key)
		if err == nil {
			var receipt externalMatchReceipt
			if err := json.Unmarshal(saved.Response, &receipt); err != nil {
				return err
			}
			out = receipt.ExternalMatchResult
			out.Message = receipt.Message.In(i18n.FromContext(ctx))
			if out.ExternalMatchInput != in || out.Level == "" {
				return operations.Conflict("idempotency_conflict", i18n.T("此请求标识已用于其他操作。", "This request ID has already been used for another action."))
			}
			return nil
		}
		if !errors.Is(err, operations.ErrNotFound) {
			return err
		}
		if in.Source != "" {
			var err error
			out, err = m.selectPlugin(ctx, tx, writer, in, actor, key, origin)
			return err
		}
		current, err := externalBaseline(ctx, tx, in.ReleaseID)
		if err != nil {
			return err
		}
		if current != baseline {
			return staleItem()
		}
		plan, state, err := m.planExternal(ctx, tx, in, origin.Source == "web", detail)
		if err != nil {
			return err
		}
		// 艺人身份与拆名留给对应后的回填轮次。
		plan.write.albumCredit = nil
		for i := range plan.write.tracks {
			plan.write.tracks[i].ArtistCredit = nil
		}
		scoped := *m
		scoped.writer = writer
		opt := ApplyOptions{selectionTx: tx, groupChangeSource: origin.Source, Key: key, ConfirmedBy: actor, ConversationID: origin.ConversationID,
			Source: curation.Source{Kind: "source", Provider: "steward", WriterLevel: catalog.LevelProgramExternal, BasisText: i18n.T("管家选定", "Selected by the Steward")}}
		if origin.Source == "web" {
			opt.Source.Provider = "musicbrainz"
			opt.Source.BasisText = i18n.T("人工选定", "Selected manually")
		}
		var previousResult []byte
		locked := false
		opt.checkSelection = func(ctx context.Context, tx *sql.Tx) error {
			if locked {
				return nil
			}
			if err := lockExternalState(ctx, tx, plan.write.evidence, state); err != nil {
				return err
			}
			if origin.Source == "web" {
				if err := checkOpenMatchResult(ctx, tx, in.ReleaseID); err != nil {
					return err
				}
			}
			// 收据随对应提交；撤销时恢复原匹配结论及其文件依据。
			previousResult, err = priorSelectionResult(ctx, tx, in.ReleaseID, "")
			if err != nil {
				return err
			}
			locked = true
			return nil
		}
		opt.Finish = func(ctx context.Context, tx *sql.Tx, ids []string) error {
			if len(ids) == 0 {
				return staleItem()
			}
			out = ExternalMatchResult{ExternalMatchInput: in, MatchApplied: MatchApplied{OperationID: ids[0], OperationIDs: ids}, Level: plan.match.Level, MatchedMBID: in.MBID}
			message := i18n.Stored(i18n.T("署名、封面等稍后自动补齐", "Credits, cover art, and other details will be filled in automatically."))
			out.Message = message.In(i18n.FromContext(ctx))
			// 旧的冲突选择不属于这次新对应。
			if _, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET selection=NULL, match_operation_id=$2, checked_at=statement_timestamp() WHERE release_id=$1 AND source='musicbrainz'`, in.ReleaseID, ids[0]); err != nil {
				return err
			}
			// 运行时也按首条操作的键恢复结果，整次执行的收据随结案一起落库。
			_, err := tx.ExecContext(ctx, `UPDATE operations SET response=response || $2::jsonb,
 before_state=CASE WHEN $3::jsonb IS NULL THEN before_state ELSE jsonb_set(before_state,'{previous_conflict}',$3::jsonb) END
 WHERE id=$1`, ids[0], jsonValue(externalMatchReceipt{out, message}), previousResult)
			return err
		}
		_, err = scoped.Apply(ctx, plan, opt)
		return err
	})
	if retrySnapshot(err) {
		return ExternalMatchResult{}, staleItem()
	}
	if err != nil {
		return ExternalMatchResult{}, err
	}
	return out, nil
}

// hasExternalReceipt 判断同键请求是否已有收据；重放不需要再请求来源，收据在写事务内照常读取和核对。
func (m *ModelMatcher) hasExternalReceipt(ctx context.Context, actor, key string) (bool, error) {
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	_, err = operations.LookupResult(ctx, tx, actor, key)
	if errors.Is(err, operations.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// externalBaseline 读发行的工作状态代次、状态与在库文件摘要，用来发现事务外请求详情期间发行是否被改动。
func externalBaseline(ctx context.Context, q catalog.Queryer, id string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT coalesce((SELECT generation||':'||status FROM curation_work_states WHERE subject='release' AND target_id=$1),'')
 ||'/'||coalesce(curation_release_file_digest($1),'')`, id).Scan(&v)
	return v, err
}

// 写入目录锁内按后台结案的顺序先结束待定项，再锁工作状态。任何复核失败都随整次对应回滚。
func lockExternalState(ctx context.Context, tx *sql.Tx, e catalog.CurationEvidence, state curation.WorkState) error {
	for _, kind := range []string{"release_match", "recording_match"} {
		if err := curation.ResolvePendingItems(ctx, tx, e.ID, kind, "user_selected"); err != nil {
			return err
		}
	}
	if state.TargetID == "" {
		r, err := tx.ExecContext(ctx, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
 VALUES('release',$1,$2,'','pending') ON CONFLICT DO NOTHING`, e.ID, MatchRuleVersion)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return staleItem()
		}
		state.Status = "pending"
	}
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_work_states s JOIN curation_eligible_releases e ON e.id=s.target_id
 WHERE s.subject='release' AND s.target_id=$1 AND curation_release_file_digest(e.id)=$2 AND s.generation=$3 AND s.status=$4 FOR UPDATE OF s)`,
		e.ID, e.FileDigest, state.Generation, state.Status).Scan(&valid)
	if err == nil && !valid {
		return staleItem()
	}
	return err
}

func checkOpenMatchResult(ctx context.Context, tx *sql.Tx, id string) error {
	var current bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_release_match_results m
 JOIN curation_work_states s ON s.subject='release' AND s.target_id=m.release_id
 WHERE m.release_id=$1 AND m.source='musicbrainz' AND (m.status='conflict'
 OR m.status='unmatched' AND s.status='unmatched' AND coalesce(s.match_rule_version,s.rule_version)=$2) AND m.selection IS NULL
 AND s.file_digest=curation_release_file_digest(m.release_id)
 AND NOT EXISTS(SELECT FROM curation_active_match_dismissals d WHERE d.release_id=m.release_id))`, id, MatchRuleVersion).Scan(&current)
	if err == nil && !current {
		return operations.Conflict("item_stale", i18n.T("当前 MusicBrainz 匹配结果已变化。请刷新列表。", "The MusicBrainz match results have changed. Refresh the list."))
	}
	return err
}
