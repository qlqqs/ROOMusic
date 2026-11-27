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
