package curation

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const (
	DescriptionModelCallLimit     = 8
	DescriptionModelTokenLimit    = 40000
	DescriptionModelRunCallLimit  = 400
	DescriptionModelRunTokenLimit = 2000000
)

type DescriptionModelQueueStatus struct {
	ArtistWebQueueStatus
	RunToolCalls     int     `json:"run_tool_calls"`
	RunTokens        int64   `json:"run_tokens"`
	RunToolCallLimit int     `json:"run_tool_call_limit"`
	RunTokenLimit    int     `json:"run_token_limit"`
	StopReason       *string `json:"stop_reason"`
}

type DescriptionModelStatus struct {
	Configured bool               `json:"configured"`
	CanStart   bool               `json:"can_start"`
	CanStop    bool               `json:"can_stop"`
	Queue      *ArtistWebPosition `json:"queue"`
	Usage      ArtistWebUsage     `json:"usage"`
	State      string             `json:"state"`
}

const openDescriptionSQL = `p.kind IN ` + descriptionKinds + ` AND p.status IN ('waiting_model','waiting_route','in_progress')`

func checkDescriptionTarget(ctx context.Context, tx *sql.Tx, target, id string) error {
	if target == "artist" {
		_, err := effectiveArtist(ctx, tx, id)
		return err
	}
	var visible bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM (`+catalog.VisibleReleaseIDsSQL+`) v WHERE id=$1)`, id).Scan(&visible)
	if err == nil && !visible {
		return operations.NotFound("not_found", i18n.T("发行不存在。", "Release not found."))
	}
	return err
}

// 单项只接续指定目标。管理员暂停保留整轮用量，整轮触线后再次启动才分配新代次。
func (w *Writer) StartDescriptionModel(ctx context.Context, actor, target, id string) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var gen int64
	var fresh bool
	err = tx.QueryRowContext(ctx, `SELECT generation,stop_reason IS NOT DISTINCT FROM 'run_limit' OR NOT EXISTS(
 SELECT FROM curation_pending_items p WHERE p.artist_web_generation=q.generation AND `+openDescriptionSQL+`)
 FROM curation_description_model_queue q WHERE id FOR UPDATE`).Scan(&gen, &fresh)
	if err != nil {
		return err
	}
	if id != "" {
		if err = checkDescriptionTarget(ctx, tx, target, id); err != nil {
			return err
		}
	}
	if fresh {
		if err = tx.QueryRowContext(ctx, "SELECT nextval('curation_web_generation_seq')").Scan(&gen); err != nil {
			return err
		}
	}
	added := false
	for _, kind := range []string{"release", "artist"} {
		if target != "" && target != kind {
			continue
		}
		ids := []string{id}
		if id == "" {
			subject := "album_description"
			if kind == "artist" {
				subject = "artist_media"
			}
			ids, err = modelStrings(tx.QueryContext(ctx, `SELECT target_id FROM curation_work_states WHERE subject=$1 AND status='done' AND NOT needs_work ORDER BY target_id`, subject))
			if err != nil {
				return err
			}
		}
		for page := range slices.Chunk(ids, 200) {
			entries, err := descriptionPage(ctx, tx, kind, page)
			if err != nil {
				return err
			}
			if id != "" && len(entries) == 0 {
				return operations.Conflict("description_not_needed", i18n.T("此项不符合模型补全条件。", "This item is not eligible for a generated description."))
			}
			for _, p := range entries {
				ok, err := enqueueDescription(ctx, tx, p, actor, gen)
				if err != nil {
					return err
				}
				added = added || ok
			}
		}
	}
	if !added {
		return tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_description_model_queue SET
 actor_id=CASE WHEN state='running' AND generation=$1 THEN actor_id ELSE $2 END,
 run_tool_calls=CASE WHEN generation=$1 THEN run_tool_calls ELSE 0 END,
 run_tokens=CASE WHEN generation=$1 THEN run_tokens ELSE 0 END,
 started_at=CASE WHEN generation=$1 THEN started_at ELSE now() END,
 generation=$1,stopped_at=NULL,stop_reason=NULL,state='running' WHERE id`, gen, actor)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func descriptionTargetSQL(target string) string {
	if target == "artist" {
		return "target_type='artist' AND artist_id=$2"
	}
	return "target_type='release' AND target_id=$2"
}

func enqueueDescription(ctx context.Context, tx *sql.Tx, p PendingItem, actor string, gen int64) (bool, error) {
	id, priority := p.TargetID, 0
	if p.TargetType == "artist" {
		id, priority = p.ArtistID, 1
	}
	var status, digest string
	err := tx.QueryRowContext(ctx, `SELECT status,input_digest FROM curation_pending_items WHERE kind=$1 AND
 `+descriptionTargetSQL(p.TargetType)+` AND status<>'resolved' FOR UPDATE`, p.Kind, id).Scan(&status, &digest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if status == "shelved" && digest == p.InputDigest {
		return false, nil
	}
	if status == "in_progress" {
		r, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET artist_web_suspended=false
 WHERE kind=$1 AND `+descriptionTargetSQL(p.TargetType)+` AND artist_web_generation=$3 AND status='in_progress'`, p.Kind, id, gen)
		if err != nil {
			return false, err
		}
		n, err := r.RowsAffected()
		return n > 0, err
	}
	if digest != p.InputDigest {
		if err = UpsertPendingItem(ctx, tx, p); err != nil {
			return false, err
		}
	}
	r, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET artist_web_generation=$3,artist_web_priority=$4,
 artist_web_actor=CASE WHEN artist_web_generation=$3 AND NOT artist_web_suspended THEN artist_web_actor ELSE $5 END,
 artist_web_suspended=false,item_tool_calls=CASE WHEN $6 THEN item_tool_calls ELSE 0 END,
 item_tokens=CASE WHEN $6 THEN item_tokens ELSE 0 END,attempts=CASE WHEN $6 THEN attempts ELSE 0 END,
 next_attempt_at=CASE WHEN $6 THEN next_attempt_at END
 WHERE kind=$1 AND `+descriptionTargetSQL(p.TargetType)+` AND status IN ('waiting_model','waiting_route')`,
		p.Kind, id, gen, priority, actor, digest == p.InputDigest)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

func (w *Writer) StopDescriptionModel(ctx context.Context) error {
	_, err := w.db.ExecContext(ctx, `WITH stopped AS (UPDATE curation_description_model_queue SET state='stopped',stop_reason='admin',stopped_at=now()
 WHERE state='running' RETURNING generation)
 UPDATE curation_pending_items p SET artist_web_suspended=true FROM stopped WHERE p.artist_web_generation=stopped.generation AND `+openDescriptionSQL)
	return err
}

func (w *Writer) FinishDescriptionModel(ctx context.Context, gen int64) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_description_model_queue q SET state='idle',stop_reason='done',stopped_at=now()
 WHERE q.state='running' AND generation=$1 AND NOT EXISTS(SELECT FROM curation_pending_items p
 WHERE p.artist_web_generation=q.generation AND NOT p.artist_web_suspended AND `+openDescriptionSQL+`)`, gen)
	return err
}

func (w *Writer) DescriptionModelQueue(ctx context.Context, configured bool, now time.Time) (q DescriptionModelQueueStatus, err error) {
	q.RunToolCallLimit, q.RunTokenLimit = DescriptionModelRunCallLimit, DescriptionModelRunTokenLimit
	err = w.db.QueryRowContext(ctx, `SELECT q.generation,q.state,q.stop_reason,q.run_tool_calls,q.run_tokens,count(p.id),
 count(*) FILTER(WHERE p.status IN ('waiting_model','waiting_route')),count(*) FILTER(WHERE p.status='in_progress')
 FROM curation_description_model_queue q LEFT JOIN curation_pending_items p ON p.kind IN `+descriptionKinds+` AND p.artist_web_generation=q.generation GROUP BY q.id`).
		Scan(&q.Generation, &q.State, &q.StopReason, &q.RunToolCalls, &q.RunTokens, &q.Total, &q.Queued, &q.Running)
	if err != nil {
		return q, err
	}
	q.Processed = q.Total - q.Running - q.Queued
	q.Configured, q.CanStart, q.CanStop = configured, configured, q.State == "running"
	if q.CanStop {
		settings, err := w.Settings(ctx)
		if err != nil {
			return q, err
		}
		point, err := w.CheckDailyBudget(ctx, now, settings.DailyTokenLimit)
		if err != nil {
			return q, err
		}
		q.RetryAt = point.RetryAt
	}
	return q, nil
}

func (w *Writer) DescriptionModel(ctx context.Context, target, id string) (s DescriptionModelStatus, err error) {
	s.State = "none"
	s.Usage = ArtistWebUsage{ToolCallLimit: DescriptionModelCallLimit, TokenLimit: DescriptionModelTokenLimit}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return s, err
	}
	defer tx.Rollback()
	if err = checkDescriptionTarget(ctx, tx, target, id); err != nil {
		return s, err
	}
	entries, err := descriptionPage(ctx, tx, target, []string{id})
	if err != nil {
		return s, err
	}
	s.CanStart = len(entries) > 0
	var digest, item string
	var gen *int64
	err = tx.QueryRowContext(ctx, `SELECT id,CASE WHEN status IN ('waiting_model','waiting_route') THEN 'queued'
 WHEN status='in_progress' THEN 'running' WHEN status='resolved' THEN 'none' ELSE status END,
 item_tool_calls,item_tokens,artist_web_generation,input_digest FROM curation_pending_items
 WHERE kind=$1 AND `+descriptionTargetSQL(target)+` ORDER BY created_at DESC,id DESC LIMIT 1`, target+"_description", id).
		Scan(&item, &s.State, &s.Usage.ToolCalls, &s.Usage.Tokens, &gen, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var pos ArtistWebPosition
	var running bool
	err = tx.QueryRowContext(ctx, `SELECT q.generation,q.state='running' AND NOT t.artist_web_suspended,count(p.id),
 count(*) FILTER(WHERE (p.artist_web_priority,coalesce(p.target_id,p.artist_id))<=(t.artist_web_priority,coalesce(t.target_id,t.artist_id)))
 FROM curation_description_model_queue q JOIN curation_pending_items t ON t.id=$1
 LEFT JOIN curation_pending_items p ON p.kind IN `+descriptionKinds+` AND p.artist_web_generation=q.generation GROUP BY q.id,t.id`, item).
		Scan(&pos.Generation, &running, &pos.Total, &pos.Position)
	if err != nil {
		return s, err
	}
	if gen != nil && *gen == pos.Generation {
		s.Queue = &pos
		s.CanStop = running && (s.State == "queued" || s.State == "running")
	}
	s.CanStart = s.CanStart && !s.CanStop && s.State != "running" && (s.State != "shelved" || entries[0].InputDigest != digest)
	return s, tx.Commit()
}

func (w *Writer) ReadyWebActor(ctx context.Context, now time.Time) (string, error) {
	actor, err := w.ReadyArtistWebActor(ctx, now)
	if err != nil || actor != "" {
		return actor, err
	}
	err = w.db.QueryRowContext(ctx, `SELECT p.artist_web_actor FROM curation_description_model_queue q
 JOIN curation_pending_items p ON p.artist_web_generation=q.generation AND p.kind IN `+descriptionKinds+`
 JOIN users u ON u.id=p.artist_web_actor
 WHERE q.state='running' AND NOT p.artist_web_suspended AND u.role='admin' AND u.disabled_at IS NULL
 AND p.status IN ('waiting_model','waiting_route') AND (next_attempt_at IS NULL OR next_attempt_at<=$1)
 ORDER BY p.artist_web_priority,coalesce(p.target_id,p.artist_id) LIMIT 1`, now).Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return actor, err
}

func (w *Writer) DescriptionBudget(ctx context.Context, p PendingItem) (calls int, tokens int64, err error) {
	err = w.db.QueryRowContext(ctx, `SELECT $3::int-q.run_tool_calls,$4::bigint-q.run_tokens FROM curation_description_model_queue q
 JOIN curation_pending_items p ON p.artist_web_generation=q.generation AND p.kind IN `+descriptionKinds+`
 WHERE q.state='running' AND q.generation=$1 AND p.id=$2 AND NOT p.artist_web_suspended`, *p.ArtistWebGeneration, p.ID, DescriptionModelRunCallLimit, DescriptionModelRunTokenLimit).Scan(&calls, &tokens)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return
}

func (w *Writer) StopDescriptionAtLimit(ctx context.Context, gen int64) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_description_model_queue SET state='stopped',stop_reason='run_limit',stopped_at=now() WHERE generation=$1 AND state='running'`, gen)
	return err
}
