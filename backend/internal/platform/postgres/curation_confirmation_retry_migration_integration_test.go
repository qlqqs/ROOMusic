package postgres

import (
	"database/sql"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLConfirmationRetryMigration0195(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, upgraded := migrationPrefix(available, 194), migrationPrefix(available, 195)
	rollbackApply(t, db, old)
	cases := []struct {
		title                  string
		confirmed, used, retry bool
	}{
		{title: "Used", used: true, retry: true},
		{title: "Unused"},
		{title: "Confirmed", used: true, confirmed: true},
	}
	group := uuid.New()
	rollbackExec(t, db, `INSERT INTO release_groups(id) VALUES($1)`, group)
	changedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		var attempted any
		if tc.used {
			attempted = changedAt
		}
		rollbackExec(t, db, `INSERT INTO releases(id,group_id,title,artist,curation_confirmed,
			curation_member_signature,curation_changed_at,curation_attempted_change_at)
			VALUES($1,$2,$3,'Artist',$4,sha256(convert_to($3,'UTF8')),$5,$6)`,
			uuid.New(), group, tc.title, tc.confirmed, changedAt, attempted)
	}
	snapshot := func() postgrestest.SchemaSnapshot {
		t.Helper()
		result := rollbackSnapshot(t, db)
		// 回填更新发行时，既有目录变更触发器会发布新的读版本。
		delete(result.Data, "catalog_read_revisions")
		return result
	}
	before := snapshot()

	assertUpgrade := func() {
		t.Helper()
		for _, tc := range cases {
			var retryAt sql.NullTime
			var failures int
			var databaseNow time.Time
			err := db.QueryRowContext(t.Context(), `SELECT curation_retry_at,curation_confirm_failures,now()
				FROM releases WHERE title=$1`, tc.title).Scan(&retryAt, &failures, &databaseNow)
			if err != nil {
				t.Fatal(err)
			}
			if retryAt.Valid != tc.retry || (retryAt.Valid && (!retryAt.Time.After(changedAt) || retryAt.Time.After(databaseNow))) || failures != 0 {
				t.Errorf("升级后 %q 的重试时间为 %v，尝试次数为 %d，期望立即可重试=%t 且次数为 0", tc.title, retryAt, failures, tc.retry)
			}
		}
	}

	rollbackApply(t, db, upgraded)
	assertUpgrade()
	rollbackApply(t, db, old)
	if diff := postgrestest.Diff(before, snapshot()); len(diff) != 0 {
		t.Fatalf("回退到 0194 后结构或原有数据发生变化：%v", diff)
	}
	rollbackApply(t, db, upgraded)
	assertUpgrade()
}
