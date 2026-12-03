package postgres

import (
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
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

	// 0124 将显示的扫描厂牌与不同的外部厂牌列为差异项。
	rollbackExec(t, legacy, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown,evidence,operation_id,equals_shown)
		SELECT release_id,field,layer,source,CASE layer WHEN 'scan' THEN 3 ELSE 4 END,value,true,layer='scan',evidence,operation_id,
			CASE WHEN layer='external' THEN false END
		FROM catalog_layer_values WHERE release_id=$1 AND track_id IS NULL AND field='label' AND layer IN ('scan','external')`, releaseID)
	rollbackExec(t, legacy, `SELECT catalog_refresh_attention(ARRAY[$1::uuid])`, releaseID)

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

func TestPostgreSQLRemoveMismatchAttentionMigrationRoundTrip(t *testing.T) {
	const version = 134
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, version-1), migrationPrefix(available, version)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	const release = "e1130000-0000-4000-8000-000000000002"
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, roleCreditRollbackSeed)
	rollbackExec(t, db, `UPDATE releases SET label='扫描厂牌',year=2026 WHERE id=$1`, release)
	rollbackExec(t, db, `INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		SELECT target_id,'label','library_evidence','set','"模型厂牌"',id,'"扫描厂牌"',1 FROM operations WHERE target_id=$1`, release)
	rollbackExec(t, db, `INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		SELECT target_id,'label','musicbrainz','set','"外部厂牌"',id,'"扫描厂牌"',4 FROM operations WHERE target_id=$1`, release)
	rollbackExec(t, db, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		VALUES('release',$1,1,'synthetic-remove-mismatch','unmatched')`, release)
	rollbackExec(t, db, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason)
		VALUES($1,'year','"2026"','tag','medium','uncertain_apply','majority_v1','["2026","2025"]','inconsistent_candidates')`, release)

	// 0133 显示模型厂牌，保留与外部厂牌的差异以及独立的年份关注项。
	rollbackExec(t, db, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown,evidence,operation_id,equals_shown)
		SELECT release_id,field,layer,source,CASE layer WHEN 'model' THEN 2 WHEN 'scan' THEN 3 ELSE 4 END,value,true,
			layer='model' OR field='year',evidence,operation_id,CASE WHEN layer='external' THEN false END
		FROM catalog_layer_values WHERE release_id=$1 AND track_id IS NULL
			AND (field='label' AND layer IN ('model','scan','external') OR field='year' AND layer='scan')`, release)
	rollbackExec(t, db, `SELECT catalog_refresh_attention(ARRAY[$1::uuid])`, release)
	check := func(step string, wantMismatch bool, wantCount int64) {
		t.Helper()
		var mismatch, uncertain bool
		err := db.QueryRowContext(t.Context(), `SELECT
		 EXISTS(SELECT FROM catalog_attention_items WHERE release_id=$1 AND field='label' AND kind='model_external_mismatch'),
		 EXISTS(SELECT FROM catalog_attention_items WHERE release_id=$1 AND field='year' AND kind='uncertain')`, release).Scan(&mismatch, &uncertain)
		summary, summaryErr := catalog.NewStore(db).LoadReleaseSummary(t.Context(), release)
		if err != nil || summaryErr != nil || mismatch != wantMismatch || !uncertain || summary.AttentionCount != wantCount {
			t.Fatalf("%s：差异项=%t（期望 %t），年份关注项=%t，计数=%d（期望 %d），错误 %v / %v",
				step, mismatch, wantMismatch, uncertain, summary.AttentionCount, wantCount, err, summaryErr)
		}
	}
	check("0133 初始", true, 2)
	rollbackApply(t, db, after)
	check("升到 0134", false, 1)
	rollbackApply(t, db, before)
	check("回退到 0133", true, 2)
	rollbackApply(t, db, after)
	check("再次升到 0134", false, 1)
}
