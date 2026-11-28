package postgres

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

const correctionRollbackSeed = `
INSERT INTO users(id,username,password_hash,role) VALUES('f1130000-0000-4000-8000-000000000001','migration_correction','synthetic','admin');
INSERT INTO release_groups(id) VALUES('e1130000-0000-4000-8000-000000000001');
INSERT INTO releases(id,group_id,title,artist)
VALUES('e1130000-0000-4000-8000-000000000002','e1130000-0000-4000-8000-000000000001','合成发行','合成艺人');`

const correctionOperationSQL = `
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
VALUES(gen_random_uuid(),'f1130000-0000-4000-8000-000000000001',$1,'release','e1130000-0000-4000-8000-000000000002',gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture')`

const correctionRollbackFixture = `
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
SELECT id::uuid,'f1130000-0000-4000-8000-000000000001',kind,'release','e1130000-0000-4000-8000-000000000002',gen_random_uuid(),'fixture',1,2,'[]','[]','{}','fixture',original::uuid
FROM (VALUES
 ('d1130000-0000-4000-8000-000000000001','model_correction',NULL),
 ('d1130000-0000-4000-8000-000000000002','model_correction_withdrawal',NULL),
 ('d1130000-0000-4000-8000-000000000003','revert','d1130000-0000-4000-8000-000000000001')
) AS fixture(id,kind,original);
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,finished_at)
VALUES('合成目录',ARRAY['e1130000-0000-4000-8000-000000000002']::uuid[],'source','done','d1130000-0000-4000-8000-000000000001',now());
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id,withdrawn_by)
VALUES('合成目录','source','e1130000-0000-4000-8000-000000000002','medium','','WEB','[{"quote":"WEB"}]','d1130000-0000-4000-8000-000000000001','d1130000-0000-4000-8000-000000000002');
INSERT INTO release_auto_values(release_id,field,mode,text_value,operation_id,writer_level)
VALUES('e1130000-0000-4000-8000-000000000002','title','set','修正值','d1130000-0000-4000-8000-000000000001',1);
INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
VALUES('release','e1130000-0000-4000-8000-000000000002','correction_medium','fixture','"WEB"','d1130000-0000-4000-8000-000000000002','f1130000-0000-4000-8000-000000000001');
UPDATE curation_model_state SET correction_pause='correction_rejections',correction_since=now() WHERE id;`

const roleCreditRollbackSeed = `
INSERT INTO library_roots(id,path) VALUES('c1160000-0000-4000-8000-000000000001','/synthetic/role-credit-rollback');
INSERT INTO media(id,release_id,position) VALUES('c1160000-0000-4000-8000-000000000002','e1130000-0000-4000-8000-000000000002',1);
INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
VALUES('c1160000-0000-4000-8000-000000000003','c1160000-0000-4000-8000-000000000002',1,'合成曲目','合成甲 / 合成乙',
 'c1160000-0000-4000-8000-000000000001','synthetic.flac',now());
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
VALUES('d1160000-0000-4000-8000-000000000001','f1130000-0000-4000-8000-000000000001','model_correction','release',
 'e1130000-0000-4000-8000-000000000002',gen_random_uuid(),'role-credit-rollback',1,2,'[]','[]','{}','fixture');
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,operation_id)
VALUES('合成目录','source','e1130000-0000-4000-8000-000000000002','c1160000-0000-4000-8000-000000000003',
 'artist','合成甲 / 合成乙','合成甲 / 合成乙','[{"tag":"ARTIST","occurrence_index":0,"quote":"合成甲 / 合成乙"}]',
 'd1160000-0000-4000-8000-000000000001');
INSERT INTO local_credit_parts(operation_id,target_id,role,source_ref,raw,parts,joins)
VALUES('d1160000-0000-4000-8000-000000000001','c1160000-0000-4000-8000-000000000003','track_artist',
 'c1160000-0000-4000-8000-000000000003/ARTIST/0','合成甲 / 合成乙','["合成甲","合成乙"]','[" / "]');
INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
VALUES('track','c1160000-0000-4000-8000-000000000003','credit_parts_track_artist','fixture',
 '{"parts":["合成甲","合成乙"],"joins":[" / "]}','d1160000-0000-4000-8000-000000000001','f1130000-0000-4000-8000-000000000001');`

const roleCreditRollbackFixture = `
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,operation_id)
SELECT directory_key,source_digest,release_id,track_id,role,'合成丙 & 合成丁','合成丙 / 合成丁',
 jsonb_build_array(jsonb_build_object('tag',upper(role),'occurrence_index',0,'quote','合成丙 & 合成丁')),operation_id
FROM curation_correction_values CROSS JOIN unnest(ARRAY['lyricist','composer','arranger','conductor','performer','producer']) AS role
WHERE field='artist';
INSERT INTO local_credit_parts(operation_id,target_id,role,source_ref,raw,parts,joins)
SELECT operation_id,track_id,field,track_id::text||'/'||upper(field)||'/0','合成丙 & 合成丁','["合成丙","合成丁"]','[" & "]'
FROM curation_correction_values WHERE field<>'artist';
INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
SELECT 'track',v.track_id,'credit_parts_'||v.field,'fixture','{"parts":["合成丙","合成丁"],"joins":[" & "]}',
 v.operation_id,o.actor_id
FROM curation_correction_values v JOIN operations o ON o.id=v.operation_id WHERE v.field<>'artist';`

const currentCorrectionScopeRollbackFixture = correctionRollbackSeed + roleCreditRollbackSeed + modelCorrectionFieldsRollbackScope + `
UPDATE operations SET origin='{"mode":"model_correction"}' WHERE fingerprint='role-credit-rollback';
UPDATE curation_correction_values SET display_field='artist' WHERE field='artist';
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin)
SELECT 'd1300000-0000-4000-8000-000000000001',actor_id,operation_type,target_type,target_id,gen_random_uuid(),'old-correction-round',
 1,2,'[]','[]','{}','fixture',origin FROM operations WHERE fingerprint='role-credit-rollback';
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,display_field,before_value,value,sources,operation_id)
SELECT directory_key,source_digest,release_id,'label','label','','旧厂牌','[{"quote":"旧厂牌"}]',
 'd1300000-0000-4000-8000-000000000001' FROM curation_correction_values WHERE field='artist';
INSERT INTO track_unscoped_model_values(track_id,field,source,mode,value,operation_id,writer_level)
SELECT track_id,'artist','fixture','set',to_jsonb(value),operation_id,1 FROM curation_correction_values WHERE field='artist';
INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,writer_level)
SELECT release_id,'label','fixture','set',to_jsonb(value),operation_id,1 FROM curation_correction_values WHERE field='label';`

func assertCurrentCorrectionScopeMigration(t *testing.T, db *sql.DB, upgraded bool) {
	t.Helper()
	var current, old, candidates int
	err := db.QueryRowContext(t.Context(), `SELECT
 count(*) FILTER(WHERE field='artist' AND valid_context @> '{"scope_valid":true}'),
 count(*) FILTER(WHERE field='label' AND valid_context @> '{"scope_valid":true}'),
 count(*)
 FROM catalog_layer_values WHERE layer='model' AND field IN ('artist','label')`).Scan(&current, &old, &candidates)
	wantOld := 2
	if upgraded {
		wantOld = 0
	}
	if err != nil || current != 2 || old != wantOld || candidates != 4 {
		t.Fatalf("0131（升级=%t）模型行：当前有效=%d、旧轮有效=%d、候选=%d，期望 2/%d/4，错误 %v",
			upgraded, current, old, candidates, wantOld, err)
	}
}

const tryRoleCreditCorrection = `
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,operation_id)
SELECT directory_key,source_digest,release_id,track_id,'composer',before_value,value,sources,operation_id
FROM curation_correction_values WHERE field='artist'`

const correctionRetryRollbackFixture = `
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,attempts,last_error,next_attempt_at,run_id,claimed_at,result)
SELECT directory,ARRAY['e1140000-0000-4000-8000-000000000001']::uuid[],directory,status,attempts,last_error,
 '2026-01-04T00:00:00Z',run_id::uuid,claimed_at::timestamptz,'[{"accepted":false}]'
FROM (VALUES
 ('恢复范围','shelved',3,'invalid_row',NULL,NULL),
 ('其他错误','shelved',3,'digest_mismatch',NULL,NULL),
 ('无错误','shelved',3,NULL,NULL,NULL),
 ('已在等待','waiting',1,'invalid_row',NULL,NULL),
 ('已在处理','in_progress',2,'invalid_row','a1140000-0000-4000-8000-000000000002','2026-01-02T00:00:00Z'),
 ('已经完成','done',2,'invalid_row',NULL,NULL)
) AS fixture(directory,status,attempts,last_error,run_id,claimed_at);`

const correctionGroupRollbackSeed = `
INSERT INTO library_roots(id,path) VALUES('c1170000-0000-4000-8000-000000000001','/synthetic/correction-group-rollback');
INSERT INTO release_groups(id) VALUES('e1170000-0000-4000-8000-000000000001');
INSERT INTO releases(id,group_id,title,artist)
VALUES('e1170000-0000-4000-8000-000000000002','e1170000-0000-4000-8000-000000000001','合成发行周年版','合成艺人');
INSERT INTO media(id,release_id,position) VALUES
 ('c1170000-0000-4000-8000-000000000002','e1130000-0000-4000-8000-000000000002',1),
 ('c1170000-0000-4000-8000-000000000003','e1170000-0000-4000-8000-000000000002',1);
INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
SELECT gen_random_uuid(),id,1,'合成曲目','合成艺人','c1170000-0000-4000-8000-000000000001',id::text||'.flac','present',now()
FROM media;
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
VALUES('d1170000-0000-4000-8000-000000000001','f1130000-0000-4000-8000-000000000001','model_correction','release',
 'e1130000-0000-4000-8000-000000000002',gen_random_uuid(),'correction-group-keys',1,2,'[]','[]','{}','fixture');
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,finished_at)
VALUES('合成目录',ARRAY['e1130000-0000-4000-8000-000000000002','e1170000-0000-4000-8000-000000000002']::uuid[],
 'source','done','d1170000-0000-4000-8000-000000000001',now());
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id)
SELECT s.directory_key,s.source_digest,r.id,'group',r.title,'合成归组键','[{"quote":"合成归组键"}]',s.operation_id
FROM curation_correction_scopes s JOIN releases r ON r.id=ANY(s.release_ids);`

const correctionGroupRollbackMove = `
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin)
SELECT 'd1170000-0000-4000-8000-000000000002','f1130000-0000-4000-8000-000000000001','release_group_change','release',
 member.release_id,gen_random_uuid(),'correction-group-join',1,2,
 jsonb_build_object('group_id','e1170000-0000-4000-8000-000000000001'),
 jsonb_build_object('action','join','group_id','e1130000-0000-4000-8000-000000000001','correction_key',member.value,
   'anchor_release_id',anchor.release_id,'anchor_value_id',anchor.id,'member_value_id',member.id),
 '{}','fixture','{"source":"curation","provider":"model_correction"}'
FROM curation_correction_values member CROSS JOIN curation_correction_values anchor
WHERE member.release_id='e1170000-0000-4000-8000-000000000002' AND anchor.release_id='e1130000-0000-4000-8000-000000000002';
UPDATE releases SET group_id='e1130000-0000-4000-8000-000000000001',edit_revision=2
WHERE id='e1170000-0000-4000-8000-000000000002';`

func assertCorrectionGroupMigration(t *testing.T, db *sql.DB) {
	t.Helper()
	var keyCount, joinCount int
	var groupTitle sql.NullString
	err := db.QueryRowContext(t.Context(), `SELECT
 (SELECT count(*) FROM curation_release_group_keys WHERE group_key='合成归组键'),
 (SELECT count(*) FROM curation_owned_group_joins WHERE operation_id='d1170000-0000-4000-8000-000000000002'),
 catalog_correction_group_title('e1130000-0000-4000-8000-000000000001')`).Scan(&keyCount, &joinCount, &groupTitle)
	if err != nil || keyCount != 2 || joinCount != 1 || !groupTitle.Valid || groupTitle.String != "合成归组键" {
		t.Fatalf("0117 的有效键数=%d、归组操作数=%d、入口标题=%+v，错误=%v", keyCount, joinCount, groupTitle, err)
	}
}

func assertCorrectionRetryMigration(t *testing.T, db *sql.DB) {
	t.Helper()
	var valid bool
	err := db.QueryRowContext(t.Context(), `
WITH expected(directory,status,attempts,last_error) AS (VALUES
 ('恢复范围','waiting',0,NULL),
 ('其他错误','shelved',3,'digest_mismatch'),
 ('无错误','shelved',3,NULL),
 ('已在等待','waiting',1,'invalid_row'),
 ('已在处理','in_progress',2,'invalid_row'),
 ('已经完成','done',2,'invalid_row')
)
SELECT count(*)=6 AND bool_and(coalesce(
 actual.status=expected.status AND actual.attempts=expected.attempts
 AND actual.last_error IS NOT DISTINCT FROM expected.last_error
 AND actual.next_attempt_at IS NOT DISTINCT FROM (CASE WHEN expected.directory<>'恢复范围' THEN '2026-01-04T00:00:00Z'::timestamptz END)
 AND actual.run_id IS NOT DISTINCT FROM (CASE WHEN expected.directory='已在处理' THEN 'a1140000-0000-4000-8000-000000000002'::uuid END)
 AND actual.claimed_at IS NOT DISTINCT FROM (CASE WHEN expected.directory='已在处理' THEN '2026-01-02T00:00:00Z'::timestamptz END)
 AND actual.source_digest=expected.directory AND actual.result='[{"accepted":false}]'::jsonb
 AND actual.release_ids=ARRAY['e1140000-0000-4000-8000-000000000001']::uuid[],false))
FROM curation_correction_scopes actual FULL JOIN expected ON actual.directory_key=expected.directory`).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("0114 升级应只重排 invalid_row 搁置范围：valid=%t，错误 %v", valid, err)
	}
}

func assertCorrectionMigrationConstraint(t *testing.T, db *sql.DB, statement, state string, args ...any) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(t.Context(), statement, args...)
	if err == nil {
		_, err = tx.ExecContext(t.Context(), "SET CONSTRAINTS ALL IMMEDIATE")
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != state {
		t.Fatalf("修正迁移约束返回 %v，期望 SQLSTATE %s，操作 %s", err, state, statement)
	}
}
