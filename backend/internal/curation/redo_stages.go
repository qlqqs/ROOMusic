package curation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

func redoAvailability(reason string) apicontract.RedoAvailability {
	if reason == "" {
		return apicontract.RedoAvailability{Available: true}
	}
	return apicontract.RedoAvailability{Reason: &reason}
}

func modelRedoAvailability(m ModelProgress) apicontract.RedoAvailability {
	switch {
	case !m.Configured:
		return redoAvailability("还没配置整理模型")
	case m.State == "disabled":
		return redoAvailability("自动整理未启用")
	case m.State == "paused":
		return redoAvailability("自动整理已暂停")
	case m.PauseKind != nil && *m.PauseKind != "daily_limit" && *m.PauseKind != "temporary" && *m.PauseKind != "provider_quota":
		return redoAvailability("模型层已暂停")
	case m.State == "unavailable" && m.PauseKind == nil && (m.UnavailableReason == nil || *m.UnavailableReason != "provider_error"):
		return redoAvailability("整理模型不可用")
	}
	return redoAvailability("")
}

func (r *RedoRunner) queryAvailability(ctx context.Context, q operations.Queryer) (apicontract.RedoAvailability, error) {
	registration, ok := r.sources.lookup(apicontract.MusicBrainz)
	enabled := ok && registration.Declaration.DefaultEnabled
	err := q.QueryRowContext(ctx, `SELECT enabled FROM curation_source_settings WHERE source=$1`, apicontract.MusicBrainz).Scan(&enabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return apicontract.RedoAvailability{}, err
	}
	if !enabled {
		var plugins bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(`+enabledIdentificationPlugins+`)`).Scan(&plugins); err != nil {
			return apicontract.RedoAvailability{}, err
		}
		if !plugins {
			return redoAvailability("MusicBrainz 已停用"), nil
		}
	}
	return redoAvailability(""), nil
}

func (r *RedoRunner) Preview(ctx context.Context) (p apicontract.RedoPreview, err error) {
	p.Backup = redoAvailability(r.backup.RedoBackupAvailability())
	if err = r.writer.db.QueryRowContext(ctx, `SELECT count(*) FROM operations o WHERE o.operation_type<>'revert'
 AND NOT EXISTS(SELECT FROM operations undone WHERE undone.reverts_operation_id=o.id)`).Scan(&p.Reset.Operations); err != nil {
		return p, err
	}
	if p.Corrections.Scopes, err = r.writer.CorrectionRedoCount(ctx); err != nil {
		return p, err
	}
	if p.Query.RequeryCounts, err = r.writer.RequeryCounts(ctx); err != nil {
		return p, err
	}
	if p.Query.RedoAvailability, err = r.queryAvailability(ctx, r.writer.db); err != nil {
		return p, err
	}
	if p.Judgement.Unsettled, err = r.writer.CountUnsettledJudgements(ctx); err != nil {
		return p, err
	}
	counts, err := r.writer.CountAllJudgements(ctx)
	if err != nil {
		return p, err
	}
	p.Judgement.All, p.Judgement.Untraceable, p.Judgement.ByKind = counts.All, counts.Untraceable, counts.ByKind
	model, err := r.model.RedoModelStatus(ctx)
	if err != nil {
		return p, err
	}
	p.Model = modelRedoAvailability(model)
	p.Run, err = currentRedo(ctx, r.writer.db, true)
	return p, err
}

func (r *RedoRunner) advance(ctx context.Context) error {
	tx, err := r.writer.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := readRedo(tx.QueryRowContext(ctx, "SELECT "+redoColumns+" FROM curation_redo_runs WHERE state='running'"))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.Stage == "backup" {
		return r.advanceBackup(ctx, tx, row.ID)
	}
	if row.Stage == "scan" && row.scanID == nil && row.Reset != nil {
		if err := tx.Rollback(); err != nil {
			return err
		}
		return r.startResetScan(ctx, row.ID)
	}
	row, err = readRedo(tx.QueryRowContext(ctx, "SELECT "+redoColumns+" FROM curation_redo_runs WHERE id=$1 AND state='running' AND stage=$2 FOR UPDATE", row.ID, row.Stage))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	stage := &row.Stages[row.StageIndex]
	previousRemaining, previousReason := stage.Remaining, row.Reason
	completed, reason, err := r.stageProgress(ctx, tx, row)
	if err != nil {
		return err
	}
	row.Reason = nil
	if reason != "" {
		row.Reason = &reason
	}
	if completed && row.State == "running" {
		if stage.State != "skipped" {
			stage.State = "done"
		}
		if err = r.enterNextStage(ctx, tx, row); err != nil {
			return err
		}
	} else if row.State == "running" && row.Stage != "reset" && sameRedoValue(previousRemaining, stage.Remaining) && sameRedoValue(previousReason, row.Reason) {
		return nil
	}
	if err = row.save(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, after := range row.afterCommit {
		after()
	}
	if row.Stage == "reset" || row.Stage == "scan" && row.scanID == nil {
		r.Wake()
	}
	if completed && (row.Stage == "corrections" || row.Stage == "judgement") {
		r.model.Wake()
	}
	return nil
}

func sameRedoValue[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

func (r *RedoRunner) stageProgress(ctx context.Context, tx *sql.Tx, row *redoRow) (bool, string, error) {
	if row.Stage == "reset" {
		done, err := r.advanceReset(ctx, tx, row)
		return done, "", err
	}
	if row.Stage == "scan" {
		var status string
		var finished *time.Time
		err := tx.QueryRowContext(ctx, "SELECT status,finished_at FROM scan_runs WHERE id=$1", row.scanID).Scan(&status, &finished)
		if err != nil {
			return false, "", err
		}
		switch status {
		case "running":
			return false, "", nil
		case "succeeded":
			if r.program != nil {
				if last := r.program.LastPassFinishedAt(); finished != nil && last != nil && !last.Before(*finished) {
					return true, "", nil
				}
			}
			reason, err := r.programWaitReason(ctx, tx)
			if reason == "" {
				reason = "等待程序整理完成一轮"
			}
			return false, reason, err
		default:
			row.State = "failed"
			return false, map[string]string{"failed": "程序扫描失败", "canceled": "程序扫描已取消", "incomplete": "程序扫描不完整"}[status], nil
		}
	}
	if row.Stage == "query" {
		// 本轮中途停用 MB 时，仍可继续处理已启用的识别插件。
		_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET manual_requested_at=NULL,redo_requested_at=NULL,
 needs_work=(status='pending'),result=result-'full_requery' WHERE subject='release' AND redo_requested_at=$1
 AND manual_requested_at=redo_requested_at AND NOT `+requeryMBEnabledSQL+` AND EXISTS(`+enabledIdentificationPlugins+`)`, row.stamp)
		if err != nil {
			return false, "", err
		}
	}
	remaining, err := r.remaining(ctx, tx, row)
	if err != nil {
		return false, "", err
	}
	row.Stages[row.StageIndex].Remaining = &remaining
	if remaining == 0 {
		return true, "", nil
	}
	if row.Stage == "query" {
		available, err := r.queryAvailability(ctx, tx)
		if err != nil {
			return false, "", err
		}
		if !available.Available {
			if err = r.cancelStage(ctx, tx, row); err != nil {
				return false, "", err
			}
			row.Skipped = append(row.Skipped, row.Stage)
			row.Stages[row.StageIndex].State = "skipped"
			row.Stages[row.StageIndex].Remaining = nil
			return true, "", nil
		}
		reason, err := r.programWaitReason(ctx, tx)
		if err == nil && reason == "" && r.program != nil {
			if r.program.State() == "waiting_for_scan" {
				return false, "等待曲库扫描结束", nil
			}
			var deferred bool
			err = tx.QueryRowContext(ctx, `SELECT coalesce(bool_and(s.status='try_later' AND s.next_attempt_at IS NOT NULL AND s.next_attempt_at>now()),false)
 FROM curation_work_states s JOIN curation_eligible_releases e ON e.id=s.target_id
 WHERE s.subject IN ('release','plugin_release') AND s.redo_requested_at=$1`, row.stamp).Scan(&deferred)
			if deferred {
				reason = "等待外部查询重试"
			}
		}
		return false, reason, err
	}
	model, err := r.model.RedoModelStatus(ctx)
	if err != nil {
		return false, "", err
	}
	reason := ""
	switch {
	case model.State == "limit_reached" || model.PauseKind != nil && *model.PauseKind == "daily_limit":
		reason = "已达到每日模型用量上限"
	case model.State == "waiting_for_scan":
		reason = "等待曲库扫描结束"
	case model.State == "paused" || model.State == "disabled" || model.State == "unavailable":
		reason = "等待整理模型恢复"
		if model.ReasonDetail != nil {
			reason = *model.ReasonDetail
		}
	case row.Stage == "corrections":
		var pause *string
		err = tx.QueryRowContext(ctx, `SELECT correction_pause FROM curation_model_state WHERE id`).Scan(&pause)
		if pause != nil {
			reason = "模型修正已暂停"
		}
	}
	return false, reason, err
}

func (r *RedoRunner) programWaitReason(ctx context.Context, tx *sql.Tx) (string, error) {
	s, err := loadSettings(ctx, tx)
	if err != nil {
		return "", err
	}
	switch {
	case !s.Active:
		return "等待启用自动整理", nil
	case s.Paused:
		return "自动整理已暂停", nil
	}
	return "", nil
}

func (r *RedoRunner) remaining(ctx context.Context, tx *sql.Tx, row *redoRow) (int, error) {
	var n int
	var err error
	switch row.Stage {
	case "corrections":
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM curation_correction_scopes WHERE status IN ('waiting','in_progress') OR run_id IS NOT NULL OR redo_requested_at=$1`, row.stamp).Scan(&n)
	case "query":
		return requeryRemaining(ctx, tx, row.stamp)
	case "judgement":
		if row.Reset != nil {
			err = tx.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items WHERE created_at >= $1 AND status IN ('waiting_model','waiting_route','in_progress') AND artist_web_generation IS NULL`, row.StartedAt).Scan(&n)
			return n, err
		}
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items WHERE status NOT IN ('resolved','shelved')
 AND (evidence#>>'{redo,run}'=$1 OR kind='rejudge' AND evidence->>'redo_run'=$1)`, row.ID).Scan(&n)
	}
	return n, err
}

func (r *RedoRunner) enterNextStage(ctx context.Context, tx *sql.Tx, row *redoRow) error {
	for i := row.StageIndex + 1; i < len(row.Stages); i++ {
		stage := &row.Stages[i]
		row.Stage, row.StageIndex = stage.Name, i
		row.Reason = nil
		if row.Stage == "scan" {
			stage.State = "running"
			row.stamp = nil
			return nil
		}
		var availability apicontract.RedoAvailability
		var err error
		if row.Stage == "query" {
			availability, err = r.queryAvailability(ctx, tx)
		} else {
			var model ModelProgress
			model, err = r.model.RedoModelStatus(ctx)
			availability = modelRedoAvailability(model)
		}
		if err != nil {
			return err
		}
		if !availability.Available {
			stage.State = "skipped"
			row.Skipped = append(row.Skipped, row.Stage)
			continue
		}
		var stamp time.Time
		if err = tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&stamp); err != nil {
			return err
		}
		row.stamp = &stamp
		switch row.Stage {
		case "corrections":
			_, err = QueueCorrectionRedo(ctx, tx, stamp)
		case "query":
			scope := apicontract.RequeryUnsettled
			if row.Mode == apicontract.RedoSettled {
				scope = apicontract.RequeryAll
			}
			_, err = queueRequery(ctx, tx, scope, stamp, row.Reset != nil)
		case "judgement":
			if row.Reset != nil {
				break
			} else if row.Mode == apicontract.RedoSettled {
				_, err = r.writer.QueueAllJudgements(ctx, tx, row.actor, row.ID)
			} else {
				_, err = QueueUnsettledJudgements(ctx, tx, row.ID)
			}
		}
		if err != nil {
			return err
		}
		stage.State = "running"
		n, err := r.remaining(ctx, tx, row)
		stage.Remaining = &n
		return err
	}
	row.StageIndex = len(row.Stages)
	row.Stage, row.State = "done", "succeeded"
	row.stamp = nil
	return nil
}
