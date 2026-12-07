package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLDirectoryStatesMigrationRoundTrip(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, 165), migrationPrefix(available, 166)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	rollbackExec(t, db, `INSERT INTO library_roots(id,path,status)
		VALUES('f1660000-0000-4000-8000-000000000001','/synthetic-directory-states','active')`)

	check := func(query string, want bool) {
		t.Helper()
		var got bool
		if err := db.QueryRowContext(t.Context(), query).Scan(&got); err != nil || got != want {
			t.Fatalf("迁移检查 %q = %v，期望 %v，错误 %v", query, got, want, err)
		}
	}
	for _, upgraded := range []bool{true, false, true} {
		if upgraded {
			rollbackApply(t, db, after)
			check(`SELECT NOT EXISTS (SELECT FROM library_directory_states)`, true)
			rollbackExec(t, db, `INSERT INTO library_directory_states(root_id,directory,signature,versions_digest,scan_run_id)
				SELECT id,'',repeat('a',64)||':'||repeat('b',64),'synthetic',gen_random_uuid() FROM library_roots
				WHERE id='f1660000-0000-4000-8000-000000000001'`)
			check(`SELECT count(*)=1 FROM library_directory_states WHERE directory='' AND signature IS NOT NULL`, true)
		} else {
			rollbackApply(t, db, before)
		}
		check(`SELECT to_regclass('library_directory_states') IS NOT NULL`, upgraded)
		check(`SELECT count(*)=1 FROM library_roots WHERE id='f1660000-0000-4000-8000-000000000001'`, true)
	}
}
