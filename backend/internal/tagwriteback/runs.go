package tagwriteback

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type Run struct {
	ID              string         `json:"id"`
	Kind            string         `json:"kind"`
	Source          string         `json:"source"`
	Scope           Scope          `json:"scope"`
	State           string         `json:"state"`
	Waiting         *string        `json:"waiting"`
	TotalFiles      int            `json:"total_files"`
	ProcessedFiles  int            `json:"processed_files"`
	ChangedFiles    int            `json:"changed_files"`
	UnchangedFiles  int            `json:"unchanged_files"`
	ChangedFields   map[string]int `json:"changed_fields"`
	Skipped         map[string]int `json:"skipped"`
	Reason          *string        `json:"reason"`
	StartedAt       time.Time      `json:"started_at"`
	FinishedAt      *time.Time     `json:"finished_at"`
	Restorable      bool           `json:"restorable"`
	RestorableFiles int            `json:"restorable_files"`
}

type Latest struct {
	Current   *Run `json:"current"`
	LastBatch *Run `json:"last_batch"`
}

const runColumns = `id,kind,source,scope,state,waiting,total_files,processed_files,changed_files,unchanged_files,
 changed_fields,skipped,reason,started_at,finished_at,kind='write' AND restorable_files>0 AS restorable,
 CASE WHEN kind='write' THEN restorable_files ELSE 0 END AS restorable_files`

func readRun(row interface{ Scan(...any) error }) (*Run, error) {
	var run Run
	var scope, fields, skipped []byte
	if err := row.Scan(&run.ID, &run.Kind, &run.Source, &scope, &run.State, &run.Waiting, &run.TotalFiles, &run.ProcessedFiles, &run.ChangedFiles, &run.UnchangedFiles, &fields, &skipped, &run.Reason, &run.StartedAt, &run.FinishedAt, &run.Restorable, &run.RestorableFiles); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(scope, &run.Scope); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(fields, &run.ChangedFields); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(skipped, &run.Skipped); err != nil {
		return nil, err
	}
	return &run, nil
}

func (runner *Runner) Get(ctx context.Context, id string) (*Run, error) {
	if !uuid.Valid(id) {
		return nil, ErrInvalidRun
	}
	return readRun(runner.service.db.QueryRowContext(ctx, `SELECT `+runColumns+` FROM tag_writeback_runs WHERE id=$1`, id))
}

func (runner *Runner) Latest(ctx context.Context) (Latest, error) {
	var result Latest
	rows, err := runner.service.db.QueryContext(ctx, `SELECT `+runColumns+` FROM tag_writeback_runs WHERE state='running'
	 UNION ALL (SELECT `+runColumns+` FROM tag_writeback_runs batch WHERE state<>'running' AND scope->>'type' IN ('library','root','filter','run') AND (scope->>'type'<>'run'
	 OR (scope->>'type'='run' AND kind='restore' AND EXISTS (SELECT FROM tag_writeback_runs origin
	 WHERE origin.id=(batch.scope->>'run_id')::uuid AND origin.kind='write' AND origin.scope->>'type' IN ('library','root','filter'))))
	 ORDER BY started_at DESC,id DESC LIMIT 1)`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		run, err := readRun(rows)
		if err != nil {
			return result, err
		}
		if run.State == "running" {
			result.Current = run
		} else {
			result.LastBatch = run
		}
	}
	return result, rows.Err()
}

func (runner *Runner) Start(ctx context.Context, actor, key, source, kind string, scope Scope) (*Run, error) {
	if !uuid.Valid(actor) || !uuid.Valid(key) || kind != "write" && kind != "restore" || source != "ui" && source != "steward" || source == "steward" && scope.Type != "releases" {
		return nil, ErrInvalidRun
	}
	if err := scope.validate(kind == "restore"); err != nil {
		return nil, err
	}
	service := runner.service
	previous := func() (*Run, error) {
		return readRun(service.db.QueryRowContext(ctx, `SELECT `+runColumns+` FROM tag_writeback_runs WHERE requested_by=$1 AND request_key=$2`, actor, key))
	}
	if run, err := previous(); !errors.Is(err, sql.ErrNoRows) {
		return run, err
	}
	var running, authorized bool
	err := service.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM tag_writeback_runs WHERE state='running'),
	 EXISTS(SELECT FROM library_roots WHERE status='active' AND tag_writeback_enabled)`).Scan(&running, &authorized)
	if err != nil {
		return nil, err
	}
	if running {
		if run, err := previous(); !errors.Is(err, sql.ErrNoRows) {
			return run, err
		}
		return nil, ErrRunning
	}
	if kind == "write" && !authorized {
		return nil, ErrNoAuthorizedRoot
	}
	ids, err := service.resolve(ctx, &scope)
	if err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []string{}
	}
	var total int
	err = service.db.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT DISTINCT m.release_id,t.source_root_id,coalesce(t.cue_parent_relative_path,t.relative_path)
	 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=ANY($1::uuid[]) AND t.source_root_id IS NOT NULL
	 AND ($2='' OR t.source_root_id=nullif($2,'')::uuid)) files`, ids, scope.RootID).Scan(&total)
	if err != nil {
		return nil, err
	}
	run, err := readRun(service.db.QueryRowContext(ctx, `INSERT INTO tag_writeback_runs (id,kind,source,requested_by,request_key,scope,release_ids,state,total_files)
	 VALUES($1,$2,$3,$4,$5,$6,$7,'running',$8) ON CONFLICT DO NOTHING RETURNING `+runColumns, uuid.New(), kind, source, actor, key, scope, ids, total))
	if errors.Is(err, sql.ErrNoRows) {
		if run, err := previous(); !errors.Is(err, sql.ErrNoRows) {
			return run, err
		}
		return nil, ErrRunning
	}
	if err == nil {
		runner.Wake()
	}
	return run, err
}

func (runner *Runner) Cancel(ctx context.Context, id string) (*Run, error) {
	if !uuid.Valid(id) {
		return nil, ErrInvalidRun
	}
	run, err := readRun(runner.service.db.QueryRowContext(ctx, `WITH idle AS MATERIALIZED (SELECT pg_try_advisory_xact_lock(`+coordinationKey+`) AS ready)
	 UPDATE tag_writeback_runs SET cancel_requested=true,state=CASE WHEN idle.ready THEN 'canceled' ELSE state END,
	 waiting=NULL,finished_at=CASE WHEN idle.ready THEN now() END FROM idle WHERE id=$1 AND state='running' RETURNING `+runColumns, id))
	if errors.Is(err, sql.ErrNoRows) {
		return runner.Get(ctx, id)
	}
	if err == nil {
		runner.Wake()
	}
	return run, err
}
