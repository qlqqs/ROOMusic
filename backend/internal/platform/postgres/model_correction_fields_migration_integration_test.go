package postgres

import (
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

const modelCorrectionFieldsRollbackScope = `
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,finished_at)
SELECT directory_key,ARRAY[release_id],source_digest,'done',operation_id,now()
FROM curation_correction_values WHERE field='artist';`

const modelCorrectionNewFields = `'label','genre','release_date','isrc'`

const modelCorrectionFieldsRollbackFixture = `
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,display_field,before_value,value,sources,operation_id)
SELECT v.directory_key,v.source_digest,v.release_id,CASE WHEN f.field='isrc' THEN v.track_id END,
 f.field,f.field,'',f.value,jsonb_build_array(jsonb_build_object('quote',f.value)),v.operation_id
FROM curation_correction_values v CROSS JOIN (VALUES
 ('label','Sony Music - Japan'),('genre','Jazz'),('release_date','2024-02'),('isrc','QM-Z9X-24-00001')
) f(field,value) WHERE v.field='artist';
INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown,evidence,operation_id)
SELECT release_id,track_id,field,layer,source,1,value,true,true,evidence,operation_id
FROM catalog_layer_values WHERE layer='model' AND field IN (` + modelCorrectionNewFields + `);`

func TestPostgreSQLModelCorrectionFieldsMigrationRoundTrip(t *testing.T) {
	const version = 128
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, version-1), migrationPrefix(available, version)
	if _, ok := after["0128_model_correction_fields.sql"]; !ok {
		t.Fatal("缺少 0128 模型修正字段迁移")
	}
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, roleCreditRollbackSeed)
	rollbackExec(t, db, modelCorrectionFieldsRollbackScope)
	rollbackExec(t, db, `
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id)
SELECT v.directory_key,v.source_digest,v.release_id,f.field,'',f.value,jsonb_build_array(jsonb_build_object('quote',f.value)),v.operation_id
FROM curation_correction_values v CROSS JOIN (VALUES ('album_type','EP'),('region','JP'),('medium','Vinyl')) f(field,value)
WHERE v.field='artist';
INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
SELECT 'release',target_id,'album_type','合成旧哈希','{"mode":"set","value":["Album"]}',id,actor_id
FROM operations WHERE fingerprint='role-credit-rollback';
INSERT INTO release_scan_values(release_id,field,value)
SELECT target_id,f.field,f.value::jsonb FROM operations
CROSS JOIN (VALUES ('release_date','"2024-02-29"'),('country','"JP"')) f(field,value)
WHERE fingerprint='role-credit-rollback';`)
	baseline := rollbackSnapshot(t, db)
	assertJSON := func(t *testing.T, query, want string) {
		t.Helper()
		var got string
		var equal bool
		err := db.QueryRowContext(t.Context(), `SELECT actual::text,actual=$1::jsonb FROM (`+query+`) checked(actual)`, want).Scan(&got, &equal)
		if err != nil || !equal {
			t.Errorf("0128 查询 %s 返回 %s，期望 %s，错误 %v", query, got, want, err)
		}
	}
	assertBackfill := func(t *testing.T) {
		t.Helper()
		assertJSON(t, `SELECT jsonb_object_agg(field,display_field) FROM curation_correction_values
			WHERE field IN ('album_type','region','medium')`, `{"album_type":"album_types","region":"country","medium":"media_type"}`)
		assertJSON(t, `SELECT jsonb_agg(jsonb_build_array(subject,value_hash,value) ORDER BY subject)
			FROM curation_suppressions WHERE target_type='release'`, `[["album_types","合成旧哈希",{"mode":"set","value":["Album"]}]]`)
	}
	assertModelRows := func(t *testing.T) {
		t.Helper()
		assertJSON(t, `SELECT jsonb_object_agg(field,value) FROM catalog_layer_values WHERE layer='model' AND field IN (`+modelCorrectionNewFields+`)`,
			`{"label":"Sony Music - Japan","genre":["Jazz"],"release_date":"2024-02","isrc":["QMZ9X2400001"]}`)
	}
	assertScanRows := func(t *testing.T) {
		t.Helper()
		assertJSON(t, `SELECT coalesce(jsonb_object_agg(field,value),'{}') FROM catalog_layer_values
			WHERE layer='scan' AND track_id IS NULL AND field IN ('release_date','country')`, `{"release_date":"2024-02-29","country":"JP"}`)
	}

	assertScanRows(t)
	rollbackApply(t, db, after)
	rollbackExec(t, db, modelCorrectionFieldsRollbackFixture)
	t.Run("升级", func(t *testing.T) {
		assertBackfill(t)
		assertModelRows(t)
		assertScanRows(t)
	})
	rollbackApply(t, db, before)
	t.Run("回退", func(t *testing.T) {
		assertScanRows(t)
		if diff := postgrestest.Diff(baseline, rollbackSnapshot(t, db)); len(diff) > 0 {
			t.Errorf("0128 降级后未恢复旧结构和数据：\n%s", strings.Join(diff, "\n"))
		}
		assertCorrectionMigrationConstraint(t, db, modelCorrectionFieldsRollbackFixture, "23514")
	})
	rollbackApply(t, db, after)
	rollbackExec(t, db, modelCorrectionFieldsRollbackFixture)
	t.Run("再次升级", func(t *testing.T) {
		assertBackfill(t)
		assertModelRows(t)
		assertScanRows(t)
	})
}
