package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLCorrectionUnverifiedMigrationRoundTrip(t *testing.T) {
	const version = 137
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, upgraded := migrationPrefix(available, version-1), migrationPrefix(available, version)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, old)
	rollbackExec(t, db, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,format_retried)
		VALUES ('合成范围',ARRAY['e1130000-0000-4000-8000-000000000002'::uuid],'合成摘要','done',true)`)
	before := rollbackSnapshot(t, db)
	rollbackApply(t, db, upgraded)
	up := rollbackSnapshot(t, db)
	var oldColumn, reviewColumns, reviewView bool
	err = db.QueryRowContext(t.Context(), `SELECT
		EXISTS(SELECT FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='curation_correction_scopes' AND column_name='format_retried'),
		(SELECT count(*)=2 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='curation_correction_values' AND column_name IN ('unverified','review_basis')),
		to_regclass('curation_review_values') IS NOT NULL`).Scan(&oldColumn, &reviewColumns, &reviewView)
	if err != nil || oldColumn || !reviewColumns || !reviewView {
		t.Fatalf("0137 结构，旧列 %t，待核实列 %t，待核实视图 %t，错误 %v", oldColumn, reviewColumns, reviewView, err)
	}

	if err := applyMigrationsFromFS(t.Context(), db, old); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			t.Fatalf("0137 回退失败：%v，PostgreSQL %s %s，详情 %s", err, pg.Code, pg.Message, pg.Detail)
		}
		t.Fatal(err)
	}
	var restored bool
	err = db.QueryRowContext(t.Context(), `SELECT format_retried FROM curation_correction_scopes WHERE directory_key='合成范围'`).Scan(&restored)
	if err != nil || restored {
		t.Fatalf("回退恢复旧列并使用默认假值，实际 %t，错误 %v", restored, err)
	}
	rollbackExec(t, db, `UPDATE curation_correction_scopes SET format_retried=true WHERE directory_key='合成范围'`)
	if diff := postgrestest.Diff(before, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("回退到 0136 后结构不一致：%v", diff)
	}
	rollbackApply(t, db, upgraded)
	if diff := postgrestest.Diff(up, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("再次升级到 0137 后结构不一致：%v", diff)
	}
}
