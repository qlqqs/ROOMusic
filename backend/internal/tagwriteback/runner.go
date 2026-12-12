package tagwriteback

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
)

type busyReason string

func (reason busyReason) Error() string { return string(reason) }
func (reason busyReason) Unwrap() error { return ErrBusy }

type Runner struct {
	service  *Service
	wake     chan struct{}
	activeID string
	ids      []string
}

func NewRunner(service *Service) *Runner {
	return &Runner{service: service, wake: make(chan struct{}, 1)}
}

func (runner *Runner) Wake() {
	select {
	case runner.wake <- struct{}{}:
	default:
	}
}

func (runner *Runner) Run(ctx context.Context) {
	for ctx.Err() == nil {
		more, err := runner.advance(ctx)
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "文件标签任务推进失败", "error", err)
		}
		delay := 5 * time.Second
		if more {
			delay = 25 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-runner.wake:
		case <-time.After(delay):
		}
	}
}

func (runner *Runner) advance(ctx context.Context) (bool, error) {
	service, unlock, err := runner.service.claim(ctx)
	if errors.Is(err, ErrBusy) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unlock()
	cleanupErr := service.cleanupPending(ctx)
	var request batchRequest
	var kind string
	var cancel bool
	var ids, fields, skips, recovered []byte
	err = service.db.QueryRowContext(ctx, `SELECT id,kind,cancel_requested,cursor,coalesce(scope->>'root_id',''),coalesce(scope->>'run_id',''),
	 CASE WHEN id::text<>$1 THEN to_json(release_ids) END,changed_fields,skipped,recovered FROM tag_writeback_runs WHERE state='running'`, runner.activeID).
		Scan(&request.RunID, &kind, &cancel, &request.Cursor, &request.RootID, &request.RestoreRunID, &ids, &fields, &skips, &recovered)
	if errors.Is(err, sql.ErrNoRows) {
		runner.activeID, runner.ids = "", nil
		if errors.Is(cleanupErr, ErrBusy) {
			return false, nil
		}
		return false, cleanupErr
	}
	if err != nil {
		return false, err
	}
	if cancel {
		_, err = service.db.ExecContext(ctx, `UPDATE tag_writeback_runs SET state='canceled',finished_at=now(),waiting=NULL WHERE id=$1`, request.RunID)
		return false, err
	}
	if runner.activeID != request.RunID {
		if err = json.Unmarshal(ids, &runner.ids); err != nil {
			return false, err
		}
		runner.activeID = request.RunID
	}
	request.ReleaseIDs = runner.ids
	if err = json.Unmarshal(recovered, &request.recovered); err != nil {
		return false, err
	}
	request.Limit, request.MaxBytes = 20, 512<<20
	request.Checkpoint = func(ctx context.Context, tx *sql.Tx, result batchResult) error {
		if len(request.recovered) > 0 {
			var fresh []File
			for _, file := range result.Files {
				if _, counted := request.recovered[file.TrackID]; !counted {
					fresh = append(fresh, file)
				}
			}
			result.Summary = tally(fresh)
		}
		return checkpoint(ctx, tx, request.RunID, result, fields, skips)
	}
	var result batchResult
	if err = cleanupErr; err == nil {
		switch {
		case len(request.ReleaseIDs) == 0:
			_, err = service.db.ExecContext(ctx, `UPDATE tag_writeback_runs SET state=CASE WHEN cancel_requested THEN 'canceled' ELSE 'succeeded' END,waiting=NULL,finished_at=now() WHERE id=$1`, request.RunID)
			return false, err
		case kind == "write":
			result, err = service.writeBatch(ctx, request)
		default:
			result, err = service.restoreBatch(ctx, request)
		}
	}
	if err == nil {
		return !result.Done, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, ErrBusy) {
		reason := busyReason("source_changed")
		errors.As(err, &reason)
		_, err = service.db.ExecContext(ctx, `UPDATE tag_writeback_runs SET waiting=$2 WHERE id=$1 AND state='running' AND waiting IS DISTINCT FROM $2`, request.RunID, string(reason))
		return false, err
	}
	_, saveErr := service.db.ExecContext(ctx, `UPDATE tag_writeback_runs SET state='failed',waiting=NULL,reason='batch_failed',finished_at=now() WHERE id=$1 AND state='running'`, request.RunID)
	return false, errors.Join(err, saveErr)
}

func checkpoint(ctx context.Context, tx *sql.Tx, id string, result batchResult, fields, skips []byte) error {
	add := func(previous []byte, delta map[string]int) (map[string]int, error) {
		var counts map[string]int
		if err := json.Unmarshal(previous, &counts); err != nil {
			return nil, err
		}
		for key, count := range delta {
			counts[key] += count
		}
		return counts, nil
	}
	summary := result.Summary
	changed, err := add(fields, summary.Fields)
	if err != nil {
		return err
	}
	skipped, err := add(skips, summary.Skipped)
	if err != nil {
		return err
	}
	saved, err := tx.ExecContext(ctx, `UPDATE tag_writeback_runs SET cursor=$2,processed_files=processed_files+$3,
	 changed_files=changed_files+$4,unchanged_files=unchanged_files+$5,changed_fields=$6,skipped=$7,waiting=NULL,
	 recovered=recovered-$9::text[],
	 state=CASE WHEN cancel_requested THEN 'canceled' WHEN $8 THEN 'succeeded' ELSE 'running' END,
	 finished_at=CASE WHEN cancel_requested OR $8 THEN now() END WHERE id=$1 AND state='running'`, id, result.Next, summary.Files, summary.ChangedFiles, summary.UnchangedFiles, changed, skipped, result.Done, batchTrackIDs(result.Files))
	if err != nil {
		return err
	}
	return requireCount(saved, 1)
}

func batchTrackIDs(files []File) []string {
	ids := make([]string, len(files))
	for index, file := range files {
		ids[index] = file.TrackID
	}
	return ids
}
