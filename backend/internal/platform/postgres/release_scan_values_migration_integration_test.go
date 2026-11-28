package postgres

import (
	"maps"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLReleaseScanValuesMigrationRoundTrip(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	previous, current := migrationPrefix(available, 126), migrationPrefix(available, 127)
	rollbackApply(t, db, migrationPrefix(available, 122))
	rollbackExec(t, db, fieldProjectionRollbackSeed)
	rollbackApply(t, db, previous)
	before := rollbackSnapshot(t, db)
	const legacyValues = `SELECT jsonb_build_array(track_id,field,layer,source)::text,
		jsonb_build_array(value,evidence,scan_basis,operation_id,valid_context)::text
		FROM catalog_layer_values WHERE release_id='a1230000-0000-4000-8000-000000000004'
		  AND field NOT IN ('country','release_date','first_release_date','status','language','script')`
	legacy := fieldLayerMigrationRows(t, db, legacyValues)
	if len(legacy) == 0 {
		t.Fatal("迁移前取值夹具为空")
	}

	const values = `SELECT field,value::text FROM catalog_layer_values
		WHERE release_id='a1230000-0000-4000-8000-000000000004'
		  AND track_id IS NULL AND layer='scan'
		  AND field IN ('country','release_date','first_release_date','status','language','script')`
	assertValues := func(want map[string]string) {
		t.Helper()
		if got := fieldLayerMigrationRows(t, db, values); !maps.Equal(got, want) {
			t.Errorf("发行扫描层 = %v，期望 %v", got, want)
		}
		if got := fieldLayerMigrationRows(t, db, legacyValues); !maps.Equal(got, legacy) {
			t.Errorf("旧取值在迁移往返后发生变化：迁移前 %v，当前 %v", legacy, got)
		}
	}
	assertValues(nil)
	rollbackApply(t, db, current)
	upgraded := rollbackSnapshot(t, db)
	assertValues(nil)
	rollbackExec(t, db, `INSERT INTO release_scan_values(release_id,field,value)
		SELECT 'a1230000-0000-4000-8000-000000000004',field,to_jsonb(value)
		FROM (VALUES ('country','JP'),('release_date','2024-03-14'),('first_release_date','1998-09'),
			('status','official'),('language','jpn'),('script','Jpan')) AS tags(field,value)`)
	assertValues(map[string]string{"country": `"JP"`, "release_date": `"2024-03-14"`, "first_release_date": `"1998-09"`})

	rollbackApply(t, db, previous)
	assertValues(nil)
	if diff := postgrestest.Diff(before, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Errorf("0127 回退后的结构差异 = %v", diff)
	}

	rollbackApply(t, db, current)
	if diff := postgrestest.Diff(upgraded, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Errorf("0127 再升级后的结构差异 = %v", diff)
	}
	assertValues(nil)
	if got := fieldLayerMigrationRows(t, db, `SELECT field,value::text FROM release_scan_values`); len(got) != 0 {
		t.Errorf("0127 再升级后出现旧扫描值 %v", got)
	}
}
