package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// RedoScans 把运行登记与扫描创建放在同一事务；取消也与运行终态一起提交。
type RedoScans interface {
	ReserveFreshRedo(context.Context, *sql.Tx) (bool, error)
	StartFullScan(context.Context, func(*sql.Tx, string) error) (bool, error)
	CancelFullScan(context.Context, *sql.Tx, string) error
}

type redoModel interface {
	RedoModelStatus(context.Context) (ModelProgress, error)
	Wake()
}

type RedoBackup interface {
	RedoBackupAvailability() i18n.Text
	BackupBeforeRedo(context.Context, *sql.DB) (string, error)
}

type RedoRunner struct {
	writer   *Writer
	scans    RedoScans
	program  ProgramStatus
	model    redoModel
	sources  *Sources
	backup   RedoBackup
	reverter *Reverter
	wake     chan struct{}
}

func NewRedoRunner(w *Writer, scans RedoScans, program ProgramStatus, model redoModel, sources *Sources, backup RedoBackup, reverter *Reverter) *RedoRunner {
	return &RedoRunner{writer: w, scans: scans, program: program, model: model, sources: sources, backup: backup, reverter: reverter, wake: make(chan struct{}, 1)}
}

func (r *RedoRunner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *RedoRunner) Run(ctx context.Context) {
	poll := time.NewTicker(5 * time.Second)
	defer poll.Stop()
	for ctx.Err() == nil {
		if err := r.advance(ctx); err != nil && ctx.Err() == nil {
			r.writer.logger.ErrorContext(ctx, "全库重扫推进失败", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		case <-r.wake:
		}
	}
}

type redoRow struct {
	apicontract.RedoRun
	reasonEn    *string
	actor       string
	scanID      *string
	stamp       *time.Time
	afterCommit []func()
}

const redoColumns = `id,mode,state,stage,stages,to_json(skipped),reason,reason_en,started_at,finished_at,requested_by,scan_id,stage_stamp,backup_name,reset`

func readRedo(row *sql.Row) (*redoRow, error) {
	var v redoRow
	var stages, skipped, reset []byte
	err := row.Scan(&v.ID, &v.Mode, &v.State, &v.Stage, &stages, &skipped, &v.Reason, &v.reasonEn, &v.StartedAt, &v.FinishedAt, &v.actor, &v.scanID, &v.stamp, &v.BackupName, &reset)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(stages, &v.Stages); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(skipped, &v.Skipped); err != nil {
		return nil, err
	}
	if reset != nil {
		if err = json.Unmarshal(reset, &v.Reset); err != nil {
			return nil, err
		}
	}
	v.StageIndex = len(v.Stages)
	for i, s := range v.Stages {
		if s.Name == v.Stage {
			v.StageIndex = i
			break
		}
	}
	if v.State == "running" && v.StageIndex == len(v.Stages) {
		return nil, errors.New("重扫运行缺少当前阶段记录")
	}
	return &v, nil
}

func currentRedo(ctx context.Context, q operations.Queryer, activeOnly bool) (*apicontract.RedoRun, error) {
	filter := ""
	if activeOnly {
		filter = " WHERE state='running'"
	}
	row, err := readRedo(q.QueryRowContext(ctx, "SELECT "+redoColumns+" FROM curation_redo_runs"+filter+" ORDER BY (state='running') DESC,started_at DESC,id DESC LIMIT 1"))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.localized(ctx), nil
}

func (row *redoRow) localized(ctx context.Context) *apicontract.RedoRun {
	run := row.RedoRun
	run.Stages = slices.Clone(row.Stages)
	for i := range run.Stages {
		stage := &run.Stages[i]
		if i18n.FromContext(ctx) == i18n.En && stage.ReasonEn != "" {
			stage.Reason = stage.ReasonEn
		}
		stage.ReasonEn = ""
	}
	if i18n.FromContext(ctx) == i18n.En && row.reasonEn != nil {
		run.Reason = row.reasonEn
	}
	return &run
}
func (row *redoRow) setReason(reason i18n.Text) {
	row.Reason, row.reasonEn = nil, nil
	if reason.Zh != "" {
		row.Reason = &reason.Zh
	}
	if reason.En != "" {
		row.reasonEn = &reason.En
	}
}

type RedoRunning struct{ Run *apicontract.RedoRun }

func (*RedoRunning) Error() string {
	return "全库重扫正在进行。请等待当前任务结束。"
}
func (*RedoRunning) Unwrap() error {
	return operations.Conflict("redo_running", i18n.T("全库重扫正在进行。请等待当前任务结束。", "A full library rescan is in progress. Wait for it to finish."))
}

// 即便没有运行行，启动与各独立入队命令也要串行检查，以免同时排入两批工作。
func guardStandaloneRedo(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "LOCK TABLE curation_redo_runs IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	return checkRedoIdle(ctx, tx)
}

func checkRedoIdle(ctx context.Context, q operations.Queryer) error {
	run, err := currentRedo(ctx, q, true)
	if err == nil && run != nil {
		return &RedoRunning{run}
	}
	return err
}

func initialRun(id, mode string, started time.Time) *apicontract.RedoRun {
	run := &apicontract.RedoRun{ID: id, Mode: mode, State: "running", Skipped: []string{}, StartedAt: started}
	names := []string{"scan", "corrections", "query", "judgement"}
	if mode == apicontract.RedoSettled {
		names = append([]string{"backup", "reset"}, names...)
		run.Reset = &apicontract.RedoReset{Failed: []apicontract.RedoResetFailure{}}
	}
	for _, name := range names {
		run.Stages = append(run.Stages, apicontract.RedoStage{Name: name, State: "pending"})
	}
	run.Stage, run.Stages[0].State = names[0], "running"
	return run
}

// 启动收据可由运行的三个不可变字段还原，包括运行已经结束之后的重放。
func (r *RedoRunner) previousStart(ctx context.Context, q operations.Queryer, actor, key, mode string) (*apicontract.RedoRun, error) {
	var scope string
	var id *string
	var started *time.Time
	err := q.QueryRowContext(ctx, `SELECT receipt.scope,run.id,run.started_at FROM curation_recheck_receipts receipt
 LEFT JOIN curation_redo_runs run ON run.requested_by=receipt.actor_id AND run.request_key=receipt.request_key
 WHERE receipt.actor_id=$1 AND receipt.request_key=$2`, actor, key).Scan(&scope, &id, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if scope != "redo/start/"+mode || id == nil {
		return nil, operations.Conflict("idempotency_conflict", i18n.T("此请求标识已用于其他操作。", "This request ID has already been used for another action."))
	}
	return initialRun(*id, mode, *started), nil
}

func (r *RedoRunner) Start(ctx context.Context, actor, key, mode string) (*apicontract.RedoRun, error) {
	key, ok := operations.NormalizeKey(key)
	if !ok {
		return nil, operations.Invalid("invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key header with a UUID."))
	}
	if mode != apicontract.RedoKeepSettled && mode != apicontract.RedoSettled {
		return nil, operations.Invalid("invalid_input", i18n.T("全库重扫方式无效。", "The full library rescan mode is invalid."))
	}
	// 启动前检查重放和互斥；真正创建时在扫描事务内再次核对。
	preflight := func() (*apicontract.RedoRun, error) {
		idleErr := checkRedoIdle(ctx, r.writer.db)
		prior, err := r.previousStart(ctx, r.writer.db, actor, key, mode)
		if err != nil || prior != nil {
			return prior, err
		}
		return nil, idleErr
	}
	if prior, err := preflight(); err != nil || prior != nil {
		return prior, err
	}
	var run *apicontract.RedoRun
	replay := errors.New("启动请求已处理")
	register := func(tx *sql.Tx, scan string) error {
		if err := operations.LockRedoStart(ctx, tx); err != nil {
			return err
		}
		fresh, _, err := reserveRecheckReceipt(ctx, tx, actor, key, "redo/start/"+mode)
		if err != nil {
			return err
		}
		if !fresh {
			return replay
		}
		if err = guardStandaloneRedo(ctx, tx); err != nil {
			return err
		}
		if mode == apicontract.RedoSettled {
			available, err := r.scans.ReserveFreshRedo(ctx, tx)
			if err != nil {
				return err
			}
			if !available {
				return operations.Conflict("scan_running", i18n.T("曲库正在扫描。", "A library scan is in progress."))
			}
			if reason := r.backup.RedoBackupAvailability(); reason != (i18n.Text{}) {
				return operations.Conflict("backup_unavailable", reason)
			}
		}
		run = initialRun(uuid.New(), mode, time.Time{})
		stages, err := json.Marshal(run.Stages)
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `INSERT INTO curation_redo_runs(id,mode,state,stage,scan_id,stages,requested_by,request_key,reset)
  VALUES($1,$2,'running',$7,NULLIF($3,'')::uuid,$4,$5,$6,$8) RETURNING started_at`, run.ID, mode, scan, stages, actor, key, run.Stage, run.Reset).Scan(&run.StartedAt)
	}
	var started bool
	var err error
	if mode == apicontract.RedoSettled {
		tx, e := r.writer.db.BeginTx(ctx, nil)
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if err = register(tx, ""); err == nil {
			err = tx.Commit()
			started = err == nil
		}
	} else {
		started, err = r.scans.StartFullScan(ctx, register)
	}
	if errors.Is(err, replay) || err == nil && !started {
		if prior, e := preflight(); e != nil || prior != nil {
			return prior, e
		}
		return nil, operations.Conflict("scan_running", i18n.T("曲库正在扫描。", "A library scan is in progress."))
	}
	if err != nil {
		return nil, err
	}
	r.Wake()
	return run, nil
}

func (r *RedoRunner) Cancel(ctx context.Context, actor, key, id string) (*apicontract.RedoRun, error) {
	key, ok := operations.NormalizeKey(key)
	if !ok || !uuid.Valid(id) {
		return nil, operations.Invalid("invalid_input", i18n.T("整理任务编号或请求标识无效。", "The curation task ID or request ID is invalid."))
	}
	id = strings.ToLower(id)
	tx, err := r.writer.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, _, err = reserveRecheckReceipt(ctx, tx, actor, key, "redo/cancel/"+id)
	if err != nil {
		return nil, err
	}
	row, err := readRedo(tx.QueryRowContext(ctx, "SELECT "+redoColumns+" FROM curation_redo_runs WHERE id=$1 FOR UPDATE", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, operations.NotFound("not_found", i18n.T("全库重扫运行不存在。", "Full library rescan not found."))
	}
	if err != nil {
		return nil, err
	}
	if row.State == "running" {
		if err = r.cancelStage(ctx, tx, row); err != nil {
			return nil, err
		}
		row.State = "canceled"
		row.setReason(i18n.Text{})
		if err = row.save(ctx, tx); err != nil {
			return nil, err
		}
	}
	return row.localized(ctx), tx.Commit()
}

func (r *RedoRunner) cancelStage(ctx context.Context, tx *sql.Tx, row *redoRow) error {
	var err error
	switch row.Stage {
	case "reset":
		_, err = tx.ExecContext(ctx, `UPDATE curation_batches SET closed_at=clock_timestamp() WHERE id=$1 AND closed_at IS NULL`, row.ID)
	case "scan":
		if row.scanID != nil {
			return r.scans.CancelFullScan(ctx, tx, *row.scanID)
		}
	case "corrections":
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET redo_requested_at=NULL WHERE redo_requested_at=$1`, row.stamp)
	case "query":
		_, err = tx.ExecContext(ctx, `UPDATE curation_work_states SET redo_requested_at=NULL,manual_requested_at=NULL,
 needs_work=(status='pending' AND subject<>'plugin_release'),result=result-'full_requery'-'requery_sources'
 WHERE manual_requested_at=$1 AND redo_requested_at=$1`, row.stamp)
	case "judgement":
		_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status=evidence#>>'{redo,prior_status}',resolution=evidence#>>'{redo,prior_resolution}',
 resolved_at=(evidence#>>'{redo,prior_resolved_at}')::timestamptz,
 conversation_id=(SELECT id FROM steward_conversations WHERE id=(evidence#>>'{redo,prior_conversation_id}')::uuid FOR KEY SHARE),
 shelved_reason=evidence#>>'{redo,prior_shelved_reason}',shelved_reason_en=evidence#>>'{redo,prior_shelved_reason_en}',model_stop_code=evidence#>>'{redo,prior_model_stop_code}',
 evidence=CASE WHEN evidence#>>'{redo,prior_status}'='resolved' THEN evidence-'redo'-'rejudge' ELSE evidence-'redo' END,
 reset_item_usage_on_claim=false,updated_at=now() WHERE judgement_runs @> ARRAY[$1::text] AND evidence#>>'{redo,run}'=$1 AND status IN ('waiting_model','waiting_route')`, row.ID)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='canceled',resolved_at=now(),updated_at=now(),
 evidence=evidence-'redo_run' WHERE judgement_runs @> ARRAY[$1::text] AND kind='rejudge' AND evidence->>'redo_run'=$1 AND status IN ('waiting_model','waiting_route') AND NOT has_verdict`, row.ID)
		}
		// 在途原地项仍需原结论来处理“拿不准”，只移除运行归属。
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=(evidence #- '{redo,run}')-'redo_run'
 WHERE judgement_runs @> ARRAY[$1::text]`, row.ID)
		}
	}
	return err
}

func (row *redoRow) save(ctx context.Context, tx *sql.Tx) error {
	stages, err := json.Marshal(row.Stages)
	if err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `UPDATE curation_redo_runs SET state=$2,stage=$3,stages=$4,skipped=$5,reason=$6,reason_en=$10,
 stage_stamp=$7,backup_name=$8,reset=CASE WHEN $9::jsonb IS NULL THEN NULL ELSE coalesce(reset,'{}'::jsonb)||$9 END,
 finished_at=CASE WHEN $2<>'running' THEN coalesce(finished_at,clock_timestamp()) END WHERE id=$1 RETURNING finished_at`,
		row.ID, row.State, row.Stage, stages, row.Skipped, row.Reason, row.stamp, row.BackupName, row.Reset, row.reasonEn).Scan(&row.FinishedAt)
}
