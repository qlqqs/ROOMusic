package curation

import (
	"context"
	"time"
)

type ModelUsage struct {
	Date              string `json:"date"`
	InputTokens       int64  `json:"input_tokens"`
	OutputTokens      int64  `json:"output_tokens"`
	CachedInputTokens int64  `json:"cached_input_tokens"`
	CacheWriteTokens  int64  `json:"cache_write_tokens"`
}

func (w *Writer) AddModelUsage(ctx context.Context, day time.Time, in, out, cached, cacheWrite int64) error {
	return w.RecordItemUsage(ctx, day, "", "", in, out, cached, cacheWrite)
}

// 共享日额度和当前项记在同一事务。审查及摘要也经过这个入口。
func (w *Writer) RecordItemUsage(ctx context.Context, day time.Time, itemID, conversation string, in, out, cached, cacheWrite int64) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO curation_model_usage(day,input_tokens,output_tokens,cached_input_tokens,cache_write_tokens)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(day) DO UPDATE SET input_tokens=curation_model_usage.input_tokens+excluded.input_tokens,
 output_tokens=curation_model_usage.output_tokens+excluded.output_tokens,
 cached_input_tokens=curation_model_usage.cached_input_tokens+excluded.cached_input_tokens,
 cache_write_tokens=curation_model_usage.cache_write_tokens+excluded.cache_write_tokens,updated_at=now()`, day.Format(time.DateOnly), in, out, cached, cacheWrite)
	if err != nil {
		return err
	}
	if itemID != "" {
		err = addWebUsage(ctx, tx, itemID, conversation, 0, in+out, false)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (w *Writer) AddItemCalls(ctx context.Context, itemID, conversation string, calls int) error {
	return addWebUsage(ctx, w.db, itemID, conversation, calls, 0, false)
}

const runLimitReached = `(q.run_tool_calls+$3::int >= $5 OR q.run_tokens+$4::bigint >= $6)`

// 同一条语句累计本项与本轮用量。最后一次工具调用仍可提交本项，后续调用受队列状态限制。
func addWebUsage(ctx context.Context, db Execer, item, conversation string, calls int, tokens int64, estimated bool) error {
	_, err := db.ExecContext(ctx, `WITH charged AS (
 UPDATE curation_pending_items SET item_tool_calls=item_tool_calls+$3::int,item_tokens=item_tokens+$4::bigint
 WHERE id=$1 AND conversation_id=$2 AND (status='in_progress' OR
 ($3>0 AND kind='artist_identity' AND artist_web_generation IS NOT NULL AND resolution='suggestion_recorded'))
 AND (NOT $7::boolean OR (artist_web_generation IS NOT NULL AND (kind='artist_identity' OR kind IN `+descriptionKinds+`)))
 RETURNING artist_web_generation,kind)
 UPDATE curation_description_model_queue q SET run_tool_calls=q.run_tool_calls+$3,run_tokens=q.run_tokens+$4,
 state=CASE WHEN `+runLimitReached+` THEN 'stopped' ELSE state END,
 stop_reason=CASE WHEN `+runLimitReached+` THEN 'run_limit' ELSE stop_reason END,
 stopped_at=CASE WHEN `+runLimitReached+` THEN now() ELSE stopped_at END
 FROM charged p WHERE p.kind IN `+descriptionKinds+` AND p.artist_web_generation=q.generation`, item, conversation, calls, tokens, DescriptionModelRunCallLimit, DescriptionModelRunTokenLimit, estimated)
	return err
}

func (w *Writer) TodayUsage(ctx context.Context, day time.Time) (ModelUsage, error) {
	total := ModelUsage{Date: day.Format(time.DateOnly)}
	err := w.db.QueryRowContext(ctx, `SELECT coalesce(sum(input_tokens),0),coalesce(sum(output_tokens),0),
 coalesce(sum(cached_input_tokens),0),coalesce(sum(cache_write_tokens),0) FROM curation_model_usage WHERE day=$1`, total.Date).
		Scan(&total.InputTokens, &total.OutputTokens, &total.CachedInputTokens, &total.CacheWriteTokens)
	return total, err
}

func (u ModelUsage) AtLimit(limit *int64) bool {
	return limit != nil && u.InputTokens+u.OutputTokens >= *limit
}

func NextBudgetDay(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
}

// 端点未报告用量时，仅对手动联网项扣除本次完整请求的估算。
func (w *Writer) AddEstimatedItemTokens(ctx context.Context, item, conversation string, n int64) error {
	return addWebUsage(ctx, w.db, item, conversation, 0, n, true)
}
