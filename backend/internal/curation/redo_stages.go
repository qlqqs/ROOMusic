package curation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func redoAvailability(ctx context.Context, text i18n.Text) apicontract.RedoAvailability {
	reason := text.In(i18n.FromContext(ctx))
	if reason == "" {
		return apicontract.RedoAvailability{Available: true}
	}
	return apicontract.RedoAvailability{Reason: &reason}
}

func modelRedoAvailability(ctx context.Context, m ModelProgress) apicontract.RedoAvailability {
	switch {
	case !m.Configured:
		return redoAvailability(ctx, i18n.T("还没配置整理模型", "The curation model is not configured."))
	case m.State == "disabled":
		return redoAvailability(ctx, i18n.T("自动整理未启用", "Automatic curation is disabled."))
	case m.State == "paused":
		return redoAvailability(ctx, i18n.T("自动整理已暂停", "Automatic curation is paused."))
	case m.PauseKind != nil && *m.PauseKind != "daily_limit" && *m.PauseKind != "temporary" && *m.PauseKind != "provider_quota":
		return redoAvailability(ctx, i18n.T("模型层已暂停", "Model processing is paused."))
	case m.State == "unavailable" && m.PauseKind == nil && (m.UnavailableReason == nil || *m.UnavailableReason != "provider_error"):
		return redoAvailability(ctx, i18n.T("整理模型不可用", "The curation model is unavailable."))
	}
	return redoAvailability(ctx, i18n.Text{})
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
			return redoAvailability(ctx, i18n.T("MusicBrainz 已停用", "MusicBrainz is disabled.")), nil
		}
	}
	return redoAvailability(ctx, i18n.Text{}), nil
}

func (r *RedoRunner) Preview(ctx context.Context) (p apicontract.RedoPreview, err error) {
	p.Backup = redoAvailability(ctx, r.backup.RedoBackupAvailability())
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
	p.Model = modelRedoAvailability(ctx, model)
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
	previousRemaining, previousReason, previousReasonEn := stage.Remaining, row.Reason, row.reasonEn
	completed, reason, err := r.stageProgress(ctx, tx, row)
	if err != nil {
		return err
	}
	row.setReason(reason)
	if completed && row.State == "running" {
		if stage.State != "skipped" {
			stage.State = "done"
		}
		if err = r.enterNextStage(ctx, tx, row); err != nil {
			return err
		}
	} else if row.State == "running" && row.Stage != "reset" && sameRedoValue(previousRemaining, stage.Remaining) && sameRedoValue(previousReason, row.Reason) && sameRedoValue(previousReasonEn, row.reasonEn) {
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

func redoLayerCondition(ctx context.Context, tx *sql.Tx, stage string) (skip bool, reason i18n.Text, err error) {
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return false, reason, err
	}
	switch stage {
	case "corrections":
		if !settings.CorrectionEnabled {
			return true, i18n.T("模型修正已关闭，已跳过", "Model corrections are disabled. This step was skipped."), nil
		}
		if settings.CorrectionPaused {
			return false, i18n.T("模型修正已暂停", "Model corrections are paused."), nil
		}
	case "judgement":
		if !settings.JudgementEnabled {
			return true, i18n.T("模型判断已关闭，已跳过", "Model judgements are disabled. This step was skipped."), nil
		}
		if settings.JudgementPaused {
			return false, i18n.T("模型判断已暂停", "Model judgements are paused."), nil
		}
	}
	return false, reason, nil
}

func (row *redoRow) skipStage(reason i18n.Text) {
	stage := &row.Stages[row.StageIndex]
	stage.State, stage.Remaining = "skipped", nil
	stage.Reason, stage.ReasonEn = reason.Zh, reason.En
	row.Skipped = append(row.Skipped, row.Stage)
}

func (r *RedoRunner) stageProgress(ctx context.Context, tx *sql.Tx, row *redoRow) (bool, i18n.Text, error) {
	if row.Stage == "reset" {
		done, err := r.advanceReset(ctx, tx, row)
		return done, i18n.Text{}, err
	}
	if row.Stage == "scan" {
		var status string
		var finished *time.Time
		// 只有个别文件或候选失败的扫描与成功同样处理：其余发行照常确认和整理。
		err := tx.QueryRowContext(ctx, `SELECT CASE WHEN status='incomplete' AND error_message=$2 THEN 'succeeded' ELSE status END,finished_at
 FROM scan_runs WHERE id=$1`, row.scanID, ingest.ScanPartialMessage).Scan(&status, &finished)
		if err != nil {
			return false, i18n.Text{}, err
		}
		switch status {
		case "running":
			return false, i18n.Text{}, nil
		case "succeeded":
			if r.program != nil {
				if last := r.program.LastPassFinishedAt(); finished != nil && last != nil && !last.Before(*finished) {
					return true, i18n.Text{}, nil
				}
			}
			reason, err := r.programWaitReason(ctx, tx)
			if reason == (i18n.Text{}) {
				reason = i18n.T("等待程序整理完成一轮", "Waiting for a curation pass to finish.")
			}
			return false, reason, err
		default:
			row.State = "failed"
			return false, map[string]i18n.Text{"failed": i18n.T("程序扫描失败", "The scan failed."), "canceled": i18n.T("程序扫描已取消", "The scan was canceled."), "incomplete": i18n.T("程序扫描不完整", "The scan was incomplete.")}[status], nil
		}
	}
	if row.Stage == "query" {
		// 本轮中途停用 MB 时，仍可继续处理已启用的识别插件。
		_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET manual_requested_at=NULL,redo_requested_at=NULL,
 needs_work=(status='pending'),result=result-'full_requery' WHERE subject='release' AND redo_requested_at=$1
 AND manual_requested_at=redo_requested_at AND NOT `+requeryMBEnabledSQL+` AND EXISTS(`+enabledIdentificationPlugins+`)`, row.stamp)
		if err != nil {
			return false, i18n.Text{}, err
		}
	}
	if row.Stage == "corrections" || row.Stage == "judgement" {
		skip, reason, err := redoLayerCondition(ctx, tx, row.Stage)
		if err != nil {
			return false, i18n.Text{}, err
		}
		if skip {
			if err := r.cancelStage(ctx, tx, row); err != nil {
				return false, i18n.Text{}, err
			}
			row.skipStage(reason)
			return true, i18n.Text{}, nil
		}
		if reason.Zh != "" {
			return false, reason, nil
		}
	}
	remaining, err := r.remaining(ctx, tx, row)
	if err != nil {
		return false, i18n.Text{}, err
	}
	row.Stages[row.StageIndex].Remaining = &remaining
	if remaining == 0 {
		return true, i18n.Text{}, nil
	}
	if row.Stage == "query" {
		available, err := r.queryAvailability(ctx, tx)
		if err != nil {
			return false, i18n.Text{}, err
		}
		if !available.Available {
			if err = r.cancelStage(ctx, tx, row); err != nil {
				return false, i18n.Text{}, err
			}
			row.skipStage(i18n.Text{})
			return true, i18n.Text{}, nil
		}
		reason, err := r.programWaitReason(ctx, tx)
		if err == nil && reason == (i18n.Text{}) && r.program != nil {
			if r.program.State() == "waiting_for_scan" {
				return false, i18n.T("等待曲库扫描结束", "Waiting for the library scan to finish."), nil
			}
			var deferred bool
			err = tx.QueryRowContext(ctx, `SELECT coalesce(bool_and(s.status='try_later' AND s.next_attempt_at IS NOT NULL AND s.next_attempt_at>now()),false)
 FROM curation_work_states s JOIN curation_eligible_releases e ON e.id=s.target_id
 WHERE s.subject IN ('release','plugin_release') AND s.redo_requested_at=$1 AND NOT `+ingest.ConfirmationStalledSQL("s.target_id", "$1"), row.stamp).Scan(&deferred)
			if deferred {
				reason = i18n.T("等待外部查询重试", "Waiting to retry the external lookup.")
			}
		}
		return false, reason, err
	}
	model, err := r.model.RedoModelStatus(ctx)
	if err != nil {
		return false, i18n.Text{}, err
	}
	var reason i18n.Text
	switch {
	case model.State == "limit_reached" || model.PauseKind != nil && *model.PauseKind == "daily_limit":
		reason = i18n.T("已达到每日模型用量上限", "The daily model usage limit has been reached.")
	case model.State == "waiting_for_scan":
		reason = i18n.T("等待曲库扫描结束", "Waiting for the library scan to finish.")
	case model.State == "paused" || model.State == "disabled" || model.State == "unavailable":
		reason = i18n.T("等待整理模型恢复", "Waiting for the curation model to become available.")
		if model.ReasonDetail != nil {
			reason = model.ReasonText
			if reason.Zh == "" {
				reason = i18n.T(*model.ReasonDetail, *model.ReasonDetail)
			}
		}
	case row.Stage == "corrections":
		var pause *string
		err = tx.QueryRowContext(ctx, `SELECT correction_pause FROM curation_model_state WHERE id`).Scan(&pause)
		if pause != nil {
			reason = i18n.T("模型修正已暂停", "Model corrections are paused.")
		}
	}
	return false, reason, err
}

func (r *RedoRunner) programWaitReason(ctx context.Context, tx *sql.Tx) (i18n.Text, error) {
	s, err := loadSettings(ctx, tx)
	if err != nil {
		return i18n.Text{}, err
	}
	switch {
	case !s.Active:
		return i18n.T("等待启用自动整理", "Waiting for automatic curation to be enabled."), nil
	case s.Paused:
		return i18n.T("自动整理已暂停", "Automatic curation is paused."), nil
	}
	return i18n.Text{}, nil
}

// remaining 只等还能处理的项。未确认、也不会自己确认的发行（见 ingest.ConfirmationStalledSQL）领取不到，
// 含这类发行的范围和待定项不计入，标记保留，之后由日常队列处理；已在处理中的照常计入。
func (r *RedoRunner) remaining(ctx context.Context, tx *sql.Tx, row *redoRow) (int, error) {
	var n int
	var err error
	switch row.Stage {
	case "corrections":
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM curation_correction_scopes WHERE (status IN ('waiting','in_progress') OR run_id IS NOT NULL OR redo_requested_at=$1)
 AND (run_id IS NOT NULL OR NOT EXISTS(SELECT FROM unnest(release_ids) member(id) WHERE `+ingest.ConfirmationStalledSQL("member.id", "$1")+`))`, row.stamp).Scan(&n)
	case "query":
		return RequeryRemaining(ctx, tx, row.stamp)
	case "judgement":
		if row.Reset != nil {
			err = tx.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items p WHERE created_at >= $1 AND status IN ('waiting_model','waiting_route','in_progress') AND artist_web_generation IS NULL
 AND kind NOT IN `+descriptionKinds+` AND `+redoJudgementReachableSQL, row.StartedAt, row.stamp).Scan(&n)
			return n, err
		}
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items p WHERE status NOT IN ('resolved','shelved')
 AND judgement_runs @> ARRAY[$1::text] AND `+redoJudgementReachableSQL, row.ID, row.stamp).Scan(&n)
	}
	return n, err
}

// 目标或成员发行不会自己确认的待定项，以及 MusicBrainz 停用期间的 verify_name，都领取不到；$2 为本步骤开始的时间。
var redoJudgementReachableSQL = `(p.status='in_progress' OR ` + verifyNameSourceReadySQL + ` AND NOT ` + ingest.ConfirmationStalledSQL("p.target_id", "$2::timestamptz") + `
 AND NOT EXISTS(SELECT FROM jsonb_array_elements_text(p.member_release_ids) m(id) WHERE ` + ingest.ConfirmationStalledSQL("m.id::uuid", "$2::timestamptz") + `))`

func (r *RedoRunner) enterNextStage(ctx context.Context, tx *sql.Tx, row *redoRow) error {
	for i := row.StageIndex + 1; i < len(row.Stages); i++ {
		stage := &row.Stages[i]
		row.Stage, row.StageIndex = stage.Name, i
		row.setReason(i18n.Text{})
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
			skip, reason, err := redoLayerCondition(ctx, tx, row.Stage)
			if err != nil {
				return err
			}
			if skip {
				row.skipStage(reason)
				continue
			}
			row.setReason(reason)
			availability.Available = true
			if reason.Zh == "" {
				model, err := r.model.RedoModelStatus(ctx)
				if err != nil {
					return err
				}
				availability = modelRedoAvailability(ctx, model)
			}
		}
		if err != nil {
			return err
		}
		if !availability.Available {
			row.skipStage(i18n.Text{})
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
			// 全新重做的旧结论已在清扫时清除，不重判，只等新待定项结束。
			switch {
			case row.Reset != nil:
			case row.Mode == apicontract.RedoSettled:
				_, err = r.writer.QueueAllJudgements(ctx, tx, row.actor, row.ID)
			default:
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
