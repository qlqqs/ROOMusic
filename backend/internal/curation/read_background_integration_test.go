package curation

import (
	"fmt"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLRedoJudgementCountsByRunWithoutEvidence(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "roomusic_judgement_runs_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// 包含两种运行标记、同一项的双重标记、另一运行和不再阻塞的已解决/搁置项。
	for i, item := range []struct {
		kind, status, evidence string
	}{
		{"release_match", "waiting_model", `{"redo":{"run":"run-a"}}`},
		{"rejudge", "waiting_model", `{"redo_run":"run-a"}`},
		{"rejudge", "waiting_model", `{"redo":{"run":"run-a"},"redo_run":"run-a"}`},
		{"rejudge", "waiting_model", `{"redo":{"run":"run-b"},"redo_run":"run-a"}`},
		{"release_match", "waiting_model", `{"redo":{"run":"run-b"}}`},
		{"release_match", "waiting_model", `{"redo_run":"run-a"}`},
		{"release_match", "resolved", `{"redo":{"run":"run-a"}}`},
		{"rejudge", "shelved", `{"redo_run":"run-a"}`},
	} {
		exec(`WITH album_group AS (INSERT INTO release_groups(id) VALUES(gen_random_uuid()) RETURNING id),
 album AS (INSERT INTO releases(id,group_id,title,artist)
 SELECT gen_random_uuid(),id,'合成专辑','合成艺人' FROM album_group RETURNING id)
 INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,resolution,resolved_at)
 SELECT 'release',album.id,$1,$2,1,$3,
 $4::jsonb || jsonb_build_object('synthetic_payload',repeat('合成证据',4096)),
 CASE WHEN $2='resolved' THEN 'kept' END,CASE WHEN $2='resolved' THEN now() END FROM album`,
			item.kind, item.status, fmt.Sprintf("judgement-%d", i), item.evidence)
	}
	// 在移走列名之前用旧查询取得数量；生成列保留已物化的运行标记。
	testCases := []struct {
		run  string
		want int
	}{{"run-a", 4}, {"run-b", 2}, {"run-c", 0}}
	for _, tc := range testCases {
		var old int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items
 WHERE status NOT IN ('resolved','shelved')
 AND (evidence#>>'{redo,run}'=$1 OR (kind='rejudge' AND evidence->>'redo_run'=$1))`, tc.run).Scan(&old); err != nil || old != tc.want {
			t.Fatalf("旧口径 %s 返回 %d，期望 %d，错误 %v", tc.run, old, tc.want, err)
		}
	}
	exec(`ALTER TABLE curation_pending_items RENAME COLUMN evidence TO synthetic_evidence`)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	runner := &RedoRunner{}
	for _, tc := range testCases {
		row := redoRow{RedoRun: apicontract.RedoRun{Stage: "judgement", ID: tc.run}}
		if got, err := runner.remaining(ctx, tx, &row); err != nil || got != tc.want {
			t.Fatalf("判断阶段 %s 返回 %d，期望 %d，错误 %v", tc.run, got, tc.want, err)
		}
	}
}
