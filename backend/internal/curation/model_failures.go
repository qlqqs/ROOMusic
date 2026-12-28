package curation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// ModelFailure 是应用层已分类、可安全展示的调用失败。
type ModelFailure struct {
	Class, Code, Message string
	MessageEn            string `json:"-"`
	Status               int
	Delay                *time.Duration
}

func (f ModelFailure) MessageText() i18n.Text { return i18n.T(f.Message, f.MessageEn) }

func (f *ModelFailure) Error() string { return f.Message }

type ModelState struct {
	DetailText          i18n.Text `json:"-"`
	ConfigKey, ModelKey string
	Pause, Code, Detail *string
	RetryAt             *time.Time
	Verified            bool
}

const modelStateColumns = "config_key,model_key,pause_kind,reason_code,reason_detail,reason_detail_en,retry_at,tools_verified"

func readModelState(ctx context.Context, row *sql.Row) (s ModelState, err error) {
	var en *string
	err = row.Scan(&s.ConfigKey, &s.ModelKey, &s.Pause, &s.Code, &s.Detail, &en, &s.RetryAt, &s.Verified)
	if s.Detail != nil {
		s.DetailText.Zh = *s.Detail
	}
	if en != nil {
		s.DetailText.En = *en
		if i18n.FromContext(ctx) == i18n.En {
			s.Detail = en
		}
	}
	return
}

// ModelState 供整理及独立艺人队列读取同一端点的暂停状态。
func (w *Writer) ModelState(ctx context.Context) (ModelState, error) {
	return readModelState(ctx, w.db.QueryRowContext(ctx, "SELECT "+modelStateColumns+" FROM curation_model_state WHERE id"))
}

func (w *Writer) SyncModelConfig(ctx context.Context, config, model string) (ModelState, error) {
	current, err := w.ModelState(ctx)
	if err != nil || current.ConfigKey == config {
		return current, err
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return ModelState{}, err
	}
	defer tx.Rollback()
	if current.ModelKey != "" && current.ModelKey != model {
		if _, err = tx.ExecContext(ctx, `SELECT id FROM curation_pending_items WHERE status='in_progress' OR model_stop_code IS NOT NULL OR empty_count>0 OR single_request ORDER BY id FOR UPDATE`); err != nil {
			return ModelState{}, err
		}
	}
	current, err = readModelState(ctx, tx.QueryRowContext(ctx, "SELECT "+modelStateColumns+" FROM curation_model_state WHERE id FOR UPDATE"))
	if err != nil {
		return ModelState{}, err
	}
	if current.ConfigKey == config {
		return current, tx.Commit()
	}
	if current.ModelKey != "" && current.ModelKey != model {
		_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET
            status=CASE WHEN status='shelved' THEN 'waiting_model' ELSE status END,
            model_stop_code=NULL,shelved_reason=NULL,shelved_reason_en=NULL,empty_count=0,single_request=false,next_attempt_at=NULL,updated_at=now()
            WHERE model_stop_code IS NOT NULL OR empty_count>0 OR single_request`)
		if err != nil {
			return ModelState{}, err
		}
	}
	current, err = readModelState(ctx, tx.QueryRowContext(ctx, `UPDATE curation_model_state SET config_key=$1,model_key=$2,
        correction_pause=CASE WHEN model_key=$2 THEN correction_pause END,correction_since=CASE WHEN model_key=$2 THEN correction_since ELSE now() END,pause_kind=NULL,reason_code=NULL,reason_detail=NULL,reason_detail_en=NULL,retry_at=NULL,backoff_seconds=0,streak_key='',streak_items='{}',tools_verified=false WHERE id RETURNING `+modelStateColumns, config, model))
	if err != nil {
		return ModelState{}, err
	}
	return current, tx.Commit()
}

type modelConfigContext struct{}

func WithModelConfig(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, modelConfigContext{}, key)
}

func countModelAnswer(ctx context.Context, q Execer, id, conversation string) error {
	key, _ := ctx.Value(modelConfigContext{}).(string)
	if key == "" {
		return nil
	}
	_, err := q.ExecContext(ctx, `WITH answered AS(UPDATE curation_pending_items SET attempts=LEAST(3,attempts+1),empty_count=0,single_request=false
        WHERE id=$1 AND conversation_id=NULLIF($2,'')::uuid AND status='in_progress' RETURNING id)
        UPDATE curation_model_state SET streak_key='',streak_items='{}',backoff_seconds=0 WHERE config_key=$3 AND EXISTS(SELECT FROM answered)`, id, conversation, key)
	return err
}

func (w *Writer) FinishUndetermined(ctx context.Context, p PendingItem, id, reason string) error {
	_, err := w.ResolveUndetermined(ctx, p, id, reason)
	return err
}

func (w *Writer) ResolveUndetermined(ctx context.Context, p PendingItem, id, reason string) (string, error) {
	return w.finishModelDecision(ctx, p, id, reason, "undetermined")
}

func (w *Writer) FinishKept(ctx context.Context, p PendingItem, id, reason string) error {
	_, err := w.finishModelDecision(ctx, p, id, reason, "kept")
	return err
}

// 更新项时同时校验领取和输入，使重复收尾不能重复累计。
func (w *Writer) finishModelDecision(ctx context.Context, p PendingItem, id, reason, resolution string) (string, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = countModelAnswer(ctx, tx, p.ID, id); err != nil {
		return "", err
	}
	err = tx.QueryRowContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution=CASE WHEN $6='undetermined' AND evidence @> '{"rejudge":true}' THEN 'different' WHEN $6='undetermined'
 AND evidence->'redo'->>'prior_resolution' IN ('kept','different') THEN evidence->'redo'->>'prior_resolution' WHEN $6='undetermined' AND kind IN ('verify_artist_credit','verify_artist_merge') THEN 'kept' ELSE $6 END,resolved_at=now(),updated_at=now(),
        claimed_at=NULL,next_attempt_at=NULL,evidence=evidence||jsonb_build_object('decision_reason',$5::text)
        WHERE id=$1 AND input_digest=$2 AND coalesce(identity_digest,'')=$3 AND conversation_id=$4 AND status='in_progress' RETURNING resolution`, p.ID, p.InputDigest, p.IdentityDigest, id, reason, resolution).Scan(&resolution)
	if errors.Is(err, sql.ErrNoRows) {
		return "", staleVerification()
	}
	if err != nil {
		return "", err
	}
	return resolution, tx.Commit()
}

// ResetModelBackoff 在修正请求拿到正常答复后让临时错误的等待回到起点。只清等待时间，连续失败按待定项计，不在这里清。
func (w *Writer) ResetModelBackoff(ctx context.Context, config string) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_model_state SET backoff_seconds=0 WHERE config_key=$1 AND backoff_seconds<>0`, config)
	return err
}

func (w *Writer) SetModelFailure(ctx context.Context, config string, f ModelFailure, now time.Time) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var pause *string
	var until *time.Time
	var backoff int
	err = tx.QueryRowContext(ctx, `SELECT pause_kind,retry_at,backoff_seconds FROM curation_model_state WHERE config_key=$1 FOR UPDATE`, config).Scan(&pause, &until, &backoff)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if pause != nil && (*pause == "configuration" || *pause == "empty_replies") && f.Class != "configuration" {
		return nil
	}
	if pause != nil && *pause == "provider_quota" && f.Class == "temporary" {
		return nil
	}
	var retry *time.Time
	switch f.Class {
	case "provider_quota":
		t := now.Add(time.Hour)
		retry = &t
	case "temporary":
		delay := f.Delay
		if delay == nil {
			if until == nil || !until.After(now) || backoff == 0 {
				backoff = min(180, max(5, 2*backoff))
			}
			d := time.Duration(backoff) * time.Second
			delay = &d
		}
		t := now.Add(*delay)
		if until != nil && until.After(t) {
			t = *until
		}
		retry = &t
	}
	if f.Code == "" {
		f.Code = f.Class
		if f.Status > 0 {
			f.Code = fmt.Sprintf("http_%d", f.Status)
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_model_state SET pause_kind=$1,reason_code=$2,reason_detail=$3,reason_detail_en=NULLIF($7,''),retry_at=$4,backoff_seconds=$5 WHERE config_key=$6`, f.Class, f.Code, f.Message, retry, backoff, config, f.MessageEn)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (w *Writer) StartQuotaProbe(ctx context.Context, key string, now time.Time) (bool, error) {
	r, err := w.db.ExecContext(ctx, `UPDATE curation_model_state SET retry_at=$2 WHERE config_key=$1 AND pause_kind='provider_quota' AND retry_at<=$3`, key, now.Add(time.Hour), now)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

func (w *Writer) RecordProbeDetail(ctx context.Context, key string, detail i18n.Text) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_model_state SET reason_detail=$2,reason_detail_en=NULLIF($3,'') WHERE config_key=$1`, key, detail.Zh, detail.En)
	return err
}

func (w *Writer) ModelProbeSucceeded(ctx context.Context, key string, tools bool) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_model_state SET pause_kind=NULL,reason_code=NULL,reason_detail=NULL,reason_detail_en=NULL,retry_at=NULL,
        streak_key='',streak_items='{}',backoff_seconds=0,tools_verified=tools_verified OR $2 WHERE config_key=$1 AND ($2 OR pause_kind='provider_quota')`, key, tools)
	return err
}

var requestID = regexp.MustCompile(`(?i)\b(?:req[-_]|request[-_]id[=: ]+)[a-z0-9_-]+\b`)

// FailureStreakLimit 是暂停模型前连续失败的不同项数，拒绝与空答都按它计。
const FailureStreakLimit = 10

// RejectionKey 判定两次拒绝是否相同：HTTP 状态加错误码，错误码缺失或泛化时用去掉请求编号的原文。
func RejectionKey(f ModelFailure) string {
	detail := f.Code
	if detail == "" || detail == "error" || detail == "invalid_request_error" {
		detail = strings.Join(strings.Fields(requestID.ReplaceAllString(f.Message, "")), " ")
	}
	return fmt.Sprintf("reject/%d/%s", f.Status, detail)
}

// RejectionStreakFailure 是连续 FailureStreakLimit 项相同拒绝后的模型暂停。
func RejectionStreakFailure(f ModelFailure) ModelFailure {
	reason := i18n.T("模型连续拒绝了十项相同类型的请求："+f.Message, "The model rejected ten consecutive requests of the same type: "+f.MessageText().In(i18n.En))
	return ModelFailure{Class: "configuration", Code: "configuration", Message: reason.Zh, MessageEn: reason.En}
}

// 只刷新本会话实际提交且返回过期的项，同批未提交项照常计空答。
func (w *Writer) RefreshStaleSubmissions(ctx context.Context, conversation string, claimed []PendingItem) ([]PendingItem, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT p.id FROM curation_pending_items p
 WHERE p.conversation_id=$1 AND p.status='in_progress' AND EXISTS (
 SELECT FROM steward_messages m JOIN steward_tool_calls c ON c.message_id=m.id
 WHERE m.conversation_id=p.conversation_id AND c.status='failed' AND c.error_code='item_stale'
 AND lower(c.input->>'item_id')=p.id::text) ORDER BY p.id FOR UPDATE`, conversation)
	if err != nil {
		return nil, err
	}
	stale := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		stale[id] = true
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var remaining []PendingItem
	for _, p := range claimed {
		if !stale[p.ID] {
			remaining = append(remaining, p)
			continue
		}
		if p.Kind == "local_cleanup" {
			var members []string
			members, err = modelStrings(tx.QueryContext(ctx, `WITH closed AS (UPDATE curation_pending_items SET status='resolved',resolution='inputs_changed',resolved_at=now(),updated_at=now()
 WHERE id=$1 RETURNING member_release_ids) SELECT jsonb_array_elements_text(member_release_ids) FROM closed`, p.ID))
			if err == nil {
				err = ProjectLocalItems(ctx, tx, members, nil)
			}
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='waiting_model',conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,updated_at=now() WHERE id=$1`, p.ID)
		}
		if err != nil {
			return nil, err
		}
	}
	return remaining, tx.Commit()
}

func limitShelvedReason(reason string) string {
	if len(reason) > 1000 {
		reason = reason[:1000]
		for !utf8.ValidString(reason) {
			reason = reason[:len(reason)-1]
		}
	}
	return reason
}

func (w *Writer) FailModelItems(ctx context.Context, config, conversation string, items []PendingItem, f ModelFailure, now time.Time) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var itemIDs []string
	for _, p := range items {
		itemIDs = append(itemIDs, p.ID)
	}
	if _, err = tx.ExecContext(ctx, `SELECT id FROM curation_pending_items WHERE conversation_id=$1 AND id=ANY($2::uuid[]) AND status='in_progress' ORDER BY id FOR UPDATE`, conversation, itemIDs); err != nil {
		return err
	}
	var key string
	var ids []string
	var encoded string
	err = tx.QueryRowContext(ctx, `SELECT streak_key,coalesce(array_to_string(streak_items,','),'') FROM curation_model_state WHERE config_key=$1 FOR UPDATE`, config).Scan(&key, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if encoded != "" {
		ids = strings.Split(encoded, ",")
	}
	split := f.Class == "request_rejected" && f.Status == 400 && len(items) > 1
	for _, p := range items {
		state, code, series := "shelved", f.Class, ""
		reason := f.MessageText()
		var next *time.Time
		empty := p.EmptyCount
		switch {
		case split:
			state, code, reason = "waiting_model", "", i18n.Text{}
		case f.Class == "empty_reply":
			series = "empty"
			empty = min(3, empty+1)
			if empty < 3 {
				state, code, reason = "waiting_model", "", i18n.Text{}
				t := now.Add((5 * time.Second) << (empty - 1))
				next = &t
			} else {
				code, reason = "no_result", i18n.T("模型没给出结果", "The model returned no result.")
			}
		case f.Class == "request_rejected":
			series = RejectionKey(f)
			reason = i18n.T("模型拒绝了请求："+reason.Zh, "The model rejected the request: "+reason.In(i18n.En))
		}

		r, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET status=$5,model_stop_code=NULLIF($6,''),shelved_reason=NULLIF($7,''),shelved_reason_en=NULLIF($11,''),
            empty_count=$8,single_request=(single_request OR $9),conversation_id=NULL,claimed_at=NULL,next_attempt_at=$10,updated_at=now()
            WHERE id=$1 AND conversation_id=$2 AND input_digest=$3 AND coalesce(identity_digest,'')=$4 AND status='in_progress'`, p.ID, conversation, p.InputDigest, p.IdentityDigest, state, code, limitShelvedReason(reason.Zh), empty, split, next, limitShelvedReason(reason.En))
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 || series == "" {
			continue
		}
		if series != key {
			key, ids = series, nil
		}
		if len(ids) < FailureStreakLimit && !slices.Contains(ids, p.ID) {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) >= FailureStreakLimit {
		pause := RejectionStreakFailure(f)
		kind, reason := pause.Class, pause.MessageText()
		if key == "empty" {
			kind, reason = "empty_replies", i18n.T("模型没有按要求的格式提交结果", "The model did not submit a result in the required format.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_model_state SET pause_kind=$1,reason_code=$1,reason_detail=$2,reason_detail_en=$4,retry_at=NULL WHERE config_key=$3 AND (pause_kind IS NULL OR pause_kind='temporary')`, kind, reason.Zh, config, reason.En)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_model_state SET streak_key=$2,streak_items=$3::uuid[] WHERE config_key=$1`, config, key, append([]string{}, ids...))
	if err != nil {
		return err
	}
	return tx.Commit()
}

type RequestBudgetSnapshot struct {
	Setting, Window, ReplyLimit int64
	Model                       string
}

func (w *Writer) StopLongInputs(ctx context.Context, config string, snapshot RequestBudgetSnapshot, items []PendingItem) error {
	var ids []string
	var versions []time.Time
	for _, p := range items {
		ids = append(ids, p.ID)
		versions = append(versions, p.UpdatedAt)
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current Settings
	if err = tx.QueryRowContext(ctx, `SELECT max_request_tokens,max_output_tokens,model FROM curation_settings WHERE id=1 FOR SHARE`).Scan(&current.MaxRequestTokens, &current.MaxOutputTokens, &current.Model); err != nil {
		return err
	}
	if current.MaxRequestTokens != snapshot.Setting || current.RequestOutputLimit() != snapshot.ReplyLimit || current.Model != snapshot.Model {
		return nil
	}
	if _, err = tx.ExecContext(ctx, `SELECT id FROM curation_pending_items WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`, ids); err != nil {
		return err
	}
	budget, _ := EffectiveRequestBudget(snapshot.Setting, snapshot.Window, snapshot.ReplyLimit)
	reason := i18n.Tf("内容超过单次发送上限（%d token）", "The content exceeds the per-request limit (%d tokens).", budget)
	_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='shelved',model_stop_code='content_too_long',shelved_reason=$4,shelved_reason_en=$5,next_attempt_at=NULL,updated_at=now()
        WHERE (id,updated_at) IN (SELECT * FROM unnest($1::uuid[],$2::timestamptz[])) AND status IN ('waiting_model','waiting_route')
        AND EXISTS(SELECT FROM curation_model_state WHERE config_key=$3 FOR SHARE)`, ids, versions, config, reason.Zh, reason.En)
	if err != nil {
		return err
	}
	return tx.Commit()
}
