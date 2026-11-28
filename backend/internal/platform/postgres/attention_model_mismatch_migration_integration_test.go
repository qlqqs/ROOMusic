package postgres

import (
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLAttentionModelMismatchMigrationRoundTrip(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	databaseURL := postgrestest.NewDatabase(t, "roomusic_mismatch_migration_")
	open := func(version int64) *sql.DB {
		t.Helper()
		db, err := Open(t.Context(), databaseURL, WithMigrationFS(migrationPrefix(available, version)))
		if err != nil {
			t.Fatalf("迁移到 %04d：%v", version, err)
		}
		t.Cleanup(func() { db.Close() })
		var actual int64
		if err := db.QueryRowContext(t.Context(), `SELECT max(version) FROM schema_migrations`).Scan(&actual); err != nil || actual != version {
			t.Fatalf("数据库迁移版本 = %04d，期望 %04d，查询错误 %v", actual, version, err)
		}
		return db
	}

	legacy := open(124)
	const releaseID = "e1130000-0000-4000-8000-000000000002"
	rollbackExec(t, legacy, correctionRollbackSeed)
	rollbackExec(t, legacy, correctionOperationSQL, "release_auto_correction")
	rollbackExec(t, legacy, `UPDATE releases SET label='扫描厂牌' WHERE id=$1`, releaseID)
	rollbackExec(t, legacy, `INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
SELECT target_id,'label','musicbrainz','set','"外部厂牌"',id,'"扫描厂牌"',4 FROM operations WHERE target_id=$1`, releaseID)
	rollbackExec(t, legacy, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
VALUES ('release',$1,1,'synthetic-migration','unmatched')`, releaseID)

	tx, err := legacy.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := governance.RefreshFieldLayers(t.Context(), tx, []string{releaseID}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	check := func(db *sql.DB, step string, want bool) {
		t.Helper()
		var exists bool
		err := db.QueryRowContext(t.Context(), `SELECT EXISTS (
    SELECT FROM catalog_attention_items
    WHERE release_id=$1 AND track_id IS NULL AND field='label' AND kind='model_external_mismatch'
)`, releaseID).Scan(&exists)
		if err != nil {
			t.Fatalf("%s：查询不一致条目：%v", step, err)
		}
		if exists != want {
			t.Errorf("%s：模型与外部不一致条目存在 = %t，期望 %t", step, exists, want)
		}
	}
	check(legacy, "0124 初始", true)
	// 升降级后的读取直接验证迁移重算。
	check(open(125), "升到 0125", false)
	check(open(124), "回退到 0124", true)
}
