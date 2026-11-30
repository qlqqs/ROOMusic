package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLRetireCorrectionGroupMigration(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, 142), migrationPrefix(available, 143)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, correctionGroupRollbackSeed)
	rollbackExec(t, db, correctionGroupRollbackMove)
	assertCorrectionGroupMigration(t, db)
	rollbackExec(t, db, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
 SELECT 'release',id,1,'synthetic','done' FROM releases;
 UPDATE curation_correction_scopes SET result=jsonb_build_array(
   jsonb_build_object('field','group','target','.','value','旧目录名','accepted',false),
   jsonb_build_object('field','year','target',release_ids[1],'value','年份缺失','accepted',false));
 INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
 SELECT release_id,'album_title','model','group_title',2,to_jsonb(value),true,true FROM curation_correction_values WHERE field='group'`)
	require := func(want bool, query string) {
		t.Helper()
		var actual bool
		if err := db.QueryRowContext(t.Context(), query).Scan(&actual); err != nil || actual != want {
			t.Fatalf("迁移校验期望 %t，实际 %t，错误 %v\n%s", want, actual, err, query)
		}
	}
	const hasOldIssue = `SELECT EXISTS(SELECT FROM catalog_attention_items WHERE field='group' AND kind='model_rejected')`
	const hasYearIssue = `SELECT EXISTS(SELECT FROM catalog_attention_items WHERE field='year' AND kind='model_rejected')`
	const oldCorrection = `SELECT curation_correction_revertible('d1170000-0000-4000-8000-000000000001')`
	const keptMembership = `SELECT count(*)=2 AND count(DISTINCT group_id)=1 FROM releases
 WHERE id IN ('e1130000-0000-4000-8000-000000000002','e1170000-0000-4000-8000-000000000002')`
	const keptHistory = `SELECT (SELECT count(*)=2 FROM curation_correction_values WHERE field='group')
 AND (SELECT count(*)=1 FROM operations WHERE after_state->>'correction_key'='合成归组键')
 AND (SELECT result @> '[{"field":"group","accepted":false}]' FROM curation_correction_scopes WHERE directory_key='合成目录')`
	require(true, hasOldIssue)
	require(true, oldCorrection)
	rollbackExec(t, db, `UPDATE catalog_projection_state SET search_projection_version=16, published_search_projection_version=16,
 textnorm_version=published_textnorm_version+1, published_textnorm_version=published_textnorm_version+1,
 target_generation=1,published_generation=1,status='ready',manifest_sealed=true WHERE capability='search'`)
	for _, upgraded := range []bool{true, false, true} {
		if upgraded {
			rollbackApply(t, db, after)
			require(false, `SELECT EXISTS(SELECT FROM catalog_layer_values WHERE field='group' OR source='group_title')`)
			require(false, `SELECT EXISTS(SELECT FROM catalog_field_layers WHERE source='group_title')`)
			require(true, `SELECT to_regclass('curation_release_group_keys') IS NULL AND to_regclass('catalog_local_album_names') IS NOT NULL`)
		} else {
			rollbackApply(t, db, before)
			assertCorrectionGroupMigration(t, db)
			require(true, `SELECT search_projection_version=1 AND status='preparing' FROM catalog_projection_state WHERE capability='search'`)
		}
		require(!upgraded, oldCorrection)
		require(!upgraded, hasOldIssue)
		require(true, hasYearIssue)
		require(true, keptMembership)
		require(true, keptHistory)
	}
}
