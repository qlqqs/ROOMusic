package postgres

import (
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

const albumDescriptionBaseline = correctionRollbackSeed + matchDismissalRollbackBaseline + `
UPDATE curation_settings SET correction_enabled=true, judgement_enabled=true;
UPDATE curation_artist_web_queue SET generation=17;
INSERT INTO artists(id,initial_name) VALUES('a1900000-0000-4000-8000-000000000001','合成艺人');
INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence)
SELECT 'release',id,'release_match','waiting_model',1,'existing','{}' FROM releases;
INSERT INTO curation_pending_items(target_type,artist_id,kind,status,rule_version,input_digest,evidence)
SELECT 'artist',id,'artist_identity','waiting_model',1,'existing','{}' FROM artists WHERE id='a1900000-0000-4000-8000-000000000001';
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id)
SELECT gen_random_uuid(),u.id,'release_correction','release',r.id,gen_random_uuid(),'existing',1,2,'{}','{}','{}','existing'
FROM releases r CROSS JOIN users u WHERE u.username='migration_correction';
INSERT INTO operations_release_targets(operation_id,release_id) SELECT id,target_id FROM operations;`

const albumDescriptionRollbackFixture = `
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id)
SELECT gen_random_uuid(),actor_id,kind,'release',target_id,gen_random_uuid(),kind,2,3,'{}','{}','{}','description'
FROM operations CROSS JOIN unnest(ARRAY['release_external_description','release_manual_description']) kind WHERE fingerprint='existing';
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
SELECT gen_random_uuid(),actor_id,'revert','release',target_id,gen_random_uuid(),'undo',3,4,'{}','{}','{}','description',id
FROM operations WHERE operation_type='release_external_description';
INSERT INTO operations_release_targets(operation_id,release_id) SELECT id,target_id FROM operations WHERE request_id='description';
UPDATE steward_plan_items SET operation_id=(SELECT id FROM operations WHERE fingerprint='undo');
INSERT INTO release_external_descriptions(release_id,text,lang,source,external_id,source_url,basis_source,basis_id,operation_id)
SELECT target_id,'介绍','zh','wikipedia','article','https://zh.wikipedia.org/wiki/Album','musicbrainz',gen_random_uuid(),id
FROM operations WHERE operation_type='release_external_description';
INSERT INTO release_manual_descriptions(release_id,text,lang,operation_id)
SELECT target_id,'Manual','en',id FROM operations WHERE operation_type='release_manual_description';
INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
SELECT 'release',target_id,'album_description',repeat('a',64),'{}',id,actor_id FROM operations WHERE fingerprint='undo';
INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
SELECT 'album_description',id,1,'description','pending' FROM releases;
INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence)
SELECT 'release',id,'release_description','waiting_model',1,'description','{}' FROM releases;
INSERT INTO curation_pending_items(target_type,artist_id,kind,status,rule_version,input_digest,evidence)
SELECT 'artist',id,'artist_description','waiting_model',1,'description','{}' FROM artists WHERE id='a1900000-0000-4000-8000-000000000001';
INSERT INTO curation_source_order(capability,source,position) VALUES('album_description','wikipedia',0);`

func TestPostgreSQLAlbumDescriptionRoundTrip(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	db := openMigrationTestDatabase(t)
	previous, current := migrationPrefix(available, 189), migrationPrefix(available, 190)
	rollbackApply(t, db, previous)
	rollbackExec(t, db, albumDescriptionBaseline)
	before := rollbackSnapshot(t, db)
	rollbackApply(t, db, current)
	upgraded := rollbackSnapshot(t, db)
	check := func(query string) {
		t.Helper()
		var ok bool
		if err := db.QueryRowContext(t.Context(), query).Scan(&ok); err != nil || !ok {
			t.Fatalf("迁移断言失败 %s，错误 %v", query, err)
		}
	}
	check(`SELECT generation=17 FROM curation_artist_web_queue WHERE id`)
	check(`SELECT correction_enabled AND judgement_enabled AND NOT description_enabled AND NOT description_paused FROM curation_settings WHERE id=1`)
	rollbackExec(t, db, "UPDATE curation_settings SET description_enabled=true,description_paused=true WHERE id=1")
	check(`SELECT count(*)=1 FROM curation_source_order_versions WHERE capability='album_description'`)
	const caps = `curation_order_capabilities('["artist_bio","album_description"]')`
	check("SELECT " + caps + "=ARRAY['artist_bio','album_description']")
	rollbackExec(t, db, albumDescriptionRollbackFixture)
	check(`SELECT count(*)=4 FROM curation_pending_items WHERE status='waiting_model'`)
	check(`SELECT count(*)=4 FROM operations_release_targets`)
	check(`SELECT count(*)=1 FROM steward_plan_items WHERE operation_id IS NOT NULL`)
	assertAlbumDescriptionConstraints(t, db)
	rollbackApply(t, db, previous)
	// 操作、屏蔽与待定项的写入和清理各自推进目录读版本。
	after := rollbackSnapshot(t, db)
	before.Data["catalog_read_revisions"] = after.Data["catalog_read_revisions"]
	upgraded.Data["catalog_read_revisions"] = after.Data["catalog_read_revisions"]
	if diff := postgrestest.Diff(before, after); len(diff) != 0 {
		t.Fatalf("降级未恢复原约束和数据：%v", diff)
	}
	check("SELECT " + caps + "=ARRAY['artist_bio']")
	check(`SELECT NOT EXISTS(SELECT FROM pg_attribute WHERE attrelid='curation_settings'::regclass
 AND attname IN ('description_enabled','description_paused') AND NOT attisdropped)`)
	for _, kind := range []string{"release_manual_description", "release_external_description"} {
		assertCorrectionMigrationConstraint(t, db, correctionOperationSQL, "23514", kind)
	}
	assertCorrectionMigrationConstraint(t, db, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
 SELECT 'album_description',id,1,'fixture','pending' FROM releases`, "23514")
	for _, kind := range []string{"release_description", "artist_description"} {
		assertCorrectionMigrationConstraint(t, db, `UPDATE curation_pending_items SET kind=$1 WHERE target_type=split_part($1,'_',1)`, "23514", kind)
	}
	rollbackApply(t, db, current)
	if diff := postgrestest.Diff(upgraded, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("再次升级差异：%v", diff)
	}
	rollbackExec(t, db, albumDescriptionRollbackFixture)
	rollbackExec(t, db, "DELETE FROM releases")
	check("SELECT NOT EXISTS(SELECT FROM release_manual_descriptions) AND NOT EXISTS(SELECT FROM release_external_descriptions)")
}

func assertAlbumDescriptionConstraints(t *testing.T, db *sql.DB) {
	t.Helper()
	const external = "UPDATE release_external_descriptions SET "
	for _, table := range []string{"release_external_descriptions", "release_manual_descriptions"} {
		update := "UPDATE " + table + " SET "
		for _, value := range []string{"text=''", "text=repeat('字',4001)", "lang='fr'"} {
			assertCorrectionMigrationConstraint(t, db, update+value, "23514")
		}
		assertCorrectionMigrationConstraint(t, db, update+"operation_id=gen_random_uuid()", "23503")
		rollbackExec(t, db, update+"text=repeat('字',4000)")
	}
	for _, value := range []string{
		"source='other'", "source='plugin:ab'", "source='plugin:ABC'", "source='plugin:'||repeat('a',41)",
		"external_id=''", "external_id=repeat('a',2049)", "source_url=''", "source_url=repeat('a',2049)",
		"basis_source='other'", "basis_id=NULL", "basis_source=NULL", "basis_source=NULL,basis_id=NULL",
		"citations='{}'", "citations='[1,2,3,4,5,6]'", "source='web_search',citations='[1]'",
		"source='web_search',basis_source=NULL,basis_id=NULL",
	} {
		assertCorrectionMigrationConstraint(t, db, external+value, "23514")
	}
	rollbackExec(t, db, external+`source='plugin:abc',basis_source='plugin',basis_id='plugin:abc',source_url=repeat('a',2048),external_id=repeat('b',2048)`)
	rollbackExec(t, db, external+`source='web_search',basis_source=NULL,basis_id=NULL,citations='[{"url":"https://example.test"}]'`)
	for _, kind := range []string{"release_description", "artist_description"} {
		assertCorrectionMigrationConstraint(t, db, `INSERT INTO curation_pending_items(target_type,target_id,artist_id,kind,status,rule_version,input_digest,evidence)
 SELECT target_type,target_id,artist_id,kind,status,rule_version,input_digest,evidence FROM curation_pending_items WHERE kind=$1`, "23505", kind)
		assertCorrectionMigrationConstraint(t, db, `UPDATE curation_pending_items SET kind=$1 WHERE target_type<>split_part($1,'_',1) AND input_digest='description'`, "23514", kind)
	}
}
