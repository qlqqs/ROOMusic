package postgres

import (
	"database/sql"
	"testing"
)

const artistAliasRollbackBaseline = `
INSERT INTO users(id,username,password_hash,role)
VALUES('a1290000-0000-4000-8000-000000000001','alias-roundtrip','synthetic','admin');
INSERT INTO artists(id,initial_name) VALUES
 ('a1290000-0000-4000-8000-000000000002','署名甲'),
 ('a1290000-0000-4000-8000-000000000003','署名乙'),
 ('a1290000-0000-4000-8000-000000000004','其他艺人');
INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
SELECT gen_random_uuid(),1,spelling,sha256(convert_to(spelling,'UTF8')),artist_id
FROM (VALUES ('a1290000-0000-4000-8000-000000000003'::uuid,'署名乙'),
             ('a1290000-0000-4000-8000-000000000004'::uuid,'历史主名')) AS facts(artist_id,spelling);
INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin)
SELECT gen_random_uuid(),id,normalized_key,key_hash,'scan' FROM artist_name_keys
WHERE initial_artist_id IN ('a1290000-0000-4000-8000-000000000003','a1290000-0000-4000-8000-000000000004');
INSERT INTO artist_overrides(artist_id,display_name) VALUES
 ('a1290000-0000-4000-8000-000000000002','历史主名'),
 ('a1290000-0000-4000-8000-000000000003','署名乙');`

const artistAliasRollbackFixture = `
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
VALUES
 ('a1290000-0000-4000-8000-000000000005','a1290000-0000-4000-8000-000000000001','artist_alias_add','artist',
  'a1290000-0000-4000-8000-000000000002',gen_random_uuid(),'alias-add',1,2,'{}','{}','{}','fixture'),
 ('a1290000-0000-4000-8000-000000000006','a1290000-0000-4000-8000-000000000001','artist_alias_remove','artist',
  'a1290000-0000-4000-8000-000000000002',gen_random_uuid(),'alias-remove',2,3,'{}','{}','{}','fixture');
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
SELECT gen_random_uuid(),actor_id,'revert',target_type,target_id,gen_random_uuid(),'revert-remove',3,4,'{}','{}','{}','fixture',id
FROM operations WHERE id='a1290000-0000-4000-8000-000000000006';
INSERT INTO artist_manual_aliases(artist_id,name,name_hash,operation_id)
VALUES('a1290000-0000-4000-8000-000000000002','人工别名',sha256(convert_to('人工别名','UTF8')),'a1290000-0000-4000-8000-000000000005');
INSERT INTO artist_search_names(artist_id,source_artist_id,original_value,normalized_value,normalization_version,projection_generation,short_grams,manual_alias_id)
SELECT artist_id,artist_id,name,name,1,1,'{}',id FROM artist_manual_aliases WHERE name='人工别名';`

func assertArtistAliasMigrationBackfill(t *testing.T, db *sql.DB) {
	t.Helper()
	var count, matches int
	err := db.QueryRowContext(t.Context(), `
SELECT count(*), count(*) FILTER (WHERE artist_id='a1290000-0000-4000-8000-000000000002'
 AND name='历史主名' AND operation_id IS NULL)
FROM artist_manual_aliases`).Scan(&count, &matches)
	if err != nil || count != 1 || matches != 1 {
		t.Fatalf("0129 应只补齐甲的历史主名：共 %d 条，符合条件 %d 条，错误 %v", count, matches, err)
	}
}
