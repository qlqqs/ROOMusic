package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLSonos0170MigrationRoundTrip(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, 169), migrationPrefix(available, 170)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	old := rollbackSnapshot(t, db)
	rollbackApply(t, db, after)
	upgraded := rollbackSnapshot(t, db)
	rollbackApply(t, db, before)
	if diff := postgrestest.Diff(old, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("降级后 0169 模式差异 %v", diff)
	}
	rollbackApply(t, db, after)
	if diff := postgrestest.Diff(upgraded, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("再升级后 0170 模式差异 %v", diff)
	}
}
