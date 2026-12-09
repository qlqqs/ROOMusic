package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLQueueMigration178Rollback(t *testing.T) {
	const version = 178
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	db := openMigrationTestDatabase(t)
	before, after := migrationPrefix(available, version-1), migrationPrefix(available, version)
	rollbackApply(t, db, before)
	rollbackExec(t, db, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work,manual_requested_at)
 VALUES('release','01780000-0000-4000-8000-000000000001',120,'合成输入','unmatched',true,'2026-12-09 00:00:00+00')`)
	indexes := []string{"operations_projection_unbatched_idx", "operations_projection_batch_idx", "scan_runs_finished_idx", "curation_work_manual_queue_idx"}
	check := func(wantVersion int, wantIndexes int) {
		t.Helper()
		var actualVersion, actualIndexes, rows int
		err := db.QueryRowContext(t.Context(), `SELECT
 (SELECT max(version) FROM schema_migrations),
 (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid
  WHERE c.relnamespace=current_schema()::regnamespace AND c.relname::text=ANY($1::text[]) AND i.indisvalid AND i.indpred IS NOT NULL),
 (SELECT count(*) FROM curation_work_states WHERE target_id='01780000-0000-4000-8000-000000000001'
  AND rule_version=120 AND input_digest='合成输入' AND status='unmatched' AND needs_work AND manual_requested_at='2026-12-09 00:00:00+00')`, indexes).Scan(&actualVersion, &actualIndexes, &rows)
		if err != nil || actualVersion != wantVersion || actualIndexes != wantIndexes || rows != 1 {
			t.Fatalf("版本 %d，索引 %d，原队列行 %d，期望 %d/%d/1，错误 %v", actualVersion, actualIndexes, rows, wantVersion, wantIndexes, err)
		}
	}
	check(version-1, 0)
	rollbackApply(t, db, after)
	check(version, len(indexes))
	rollbackApply(t, db, before)
	check(version-1, 0)
	rollbackApply(t, db, after)
	check(version, len(indexes))
}
