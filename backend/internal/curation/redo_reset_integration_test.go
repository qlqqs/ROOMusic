package curation

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type redoResetCountTracer struct {
	counts int
}

func (tr *redoResetCountTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	query := strings.ToLower(q.SQL)
	if strings.Contains(query, "count(") && strings.Contains(query, "from operations") && strings.Contains(query, "reverts_operation_id") {
		tr.counts++
	}
	return ctx
}

func (*redoResetCountTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestPostgreSQLBatchRedoResetRemaining(t *testing.T) {
	ctx := t.Context()
	scoped := postgrestest.NewSchema(t, "roomusic_redo_batch_")
	setup, err := postgres.Open(ctx, scoped)
	if err != nil {
		t.Fatal(err)
	}
	defer setup.Close()
	cfg, err := pgx.ParseConfig(scoped)
	if err != nil {
		t.Fatal(err)
	}
	trace := new(redoResetCountTracer)
	cfg.Tracer = trace
	cfg.RuntimeParams["jit"] = "off"
	db := stdlib.OpenDB(*cfg)
	defer db.Close()

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := setup.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	actor, run, artist := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'redo-admin','synthetic','admin')`, actor)
	// 不可单独撤销的操作仍须推进游标并扣减剩余数。
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,created_at)
		SELECT gen_random_uuid(),$1,'artist_split','artist',$2,gen_random_uuid(),'synthetic',1,2,'{}','{}','{}','synthetic',
			now()-n*interval '1 minute' FROM generate_series(1,120) n`, actor, artist)
	exec(`INSERT INTO curation_batches(id,tier,actor_id) VALUES($1,'program',$2)`, run, actor)
	exec(`INSERT INTO curation_redo_runs(id,mode,state,stage,stage_stamp,stages,requested_by,request_key,reset)
		VALUES($1,'redo_settled','running','reset',clock_timestamp(),
			'[{"name":"backup","state":"done"},{"name":"reset","state":"running","remaining":120},{"name":"scan","state":"pending"}]',
			$2,$3,'{"reverted":0,"failed":[]}')`, run, actor, uuid.New())

	runner := NewRedoRunner(NewWriter(db, t.TempDir(), nil), nil, nil, nil, nil, nil, nil)
	for i, want := range []int{70, 20, 0, 0} {
		if err := runner.advance(ctx); err != nil {
			t.Fatalf("推进撤销阶段第 %d 轮：%v", i+1, err)
		}
		row, err := readRedo(setup.QueryRowContext(ctx, "SELECT "+redoColumns+" FROM curation_redo_runs WHERE id=$1", run))
		if err != nil {
			t.Fatal(err)
		}
		remaining := row.Stages[1].Remaining
		if remaining == nil || *remaining != want {
			t.Fatalf("第 %d 轮进度=%+v，期望剩余 %d", i+1, row.Stages[1], want)
		}
		wantStage := "reset"
		if i == 3 {
			wantStage = "scan"
		}
		if row.Stage != wantStage {
			t.Fatalf("第 %d 轮阶段=%s，期望 %s", i+1, row.Stage, wantStage)
		}
		failures := []apicontract.RedoResetFailure{{Type: "artist_split", Code: "not_revertible", Count: 120 - want}}
		if row.Reset == nil || row.Reset.Reverted != 0 || len(row.Reset.Failed) != 1 || row.Reset.Failed[0] != failures[0] {
			t.Fatalf("第 %d 轮撤销结果=%+v，期望失败记录 %+v", i+1, row.Reset, failures)
		}
		if trace.counts != 0 {
			t.Fatalf("第 %d 轮后重新计数撤销候选 %d 次，期望 0 次", i+1, trace.counts)
		}
	}
}
