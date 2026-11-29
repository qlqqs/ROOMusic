package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLCorrectionFormatRetryMigrationRoundTrip(t *testing.T) {
	const version = 136
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, upgraded := migrationPrefix(available, version-1), migrationPrefix(available, version)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, old)
	rollbackExec(t, db, `INSERT INTO curation_correction_scopes(directory_key, release_ids, source_digest, status,
		attempts, verify_version, result, finished_at, redo_requested_at)
		VALUES('合成旧范围',ARRAY['e1130000-0000-4000-8000-000000000002'::uuid],'合成摘要','done',1,2,
		'[{"reason":"invalid_source","accepted":false,"different":false,"source":{"quote":""}}]',
		'2026-01-01T00:00:00Z','2026-01-02T00:00:00Z')`)
	before := rollbackSnapshot(t, db)
	assertRetried := func(want bool) {
		t.Helper()
		var got bool
		err := db.QueryRowContext(t.Context(), `SELECT format_retried FROM curation_correction_scopes WHERE directory_key='合成旧范围'`).Scan(&got)
		if err != nil || got != want {
			t.Fatalf("format_retried = %t，期望 %t，错误 %v", got, want, err)
		}
	}

	rollbackApply(t, db, upgraded)
	assertRetried(false)
	up := rollbackSnapshot(t, db)
	rollbackExec(t, db, `UPDATE curation_correction_scopes SET format_retried=true WHERE directory_key='合成旧范围'`)
	assertRetried(true)

	rollbackApply(t, db, old)
	if diff := postgrestest.Diff(before, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("回退到 0135 后旧结构或数据发生变化：%v", diff)
	}
	rollbackApply(t, db, upgraded)
	assertRetried(false)
	if diff := postgrestest.Diff(up, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("再次升级到 0136 后结构或数据发生变化：%v", diff)
	}
}
