package postgres

import (
	"database/sql"
	"testing"
)

const fieldProjectionRollbackSeed = `
INSERT INTO users(id,username,password_hash,role) VALUES('a1230000-0000-4000-8000-000000000001','projection-roundtrip','synthetic','admin');
INSERT INTO library_roots(id,path) VALUES('a1230000-0000-4000-8000-000000000002','/synthetic/field-projection');
INSERT INTO release_groups(id) VALUES('a1230000-0000-4000-8000-000000000003');
INSERT INTO releases(id,group_id,title,artist,label) VALUES('a1230000-0000-4000-8000-000000000004','a1230000-0000-4000-8000-000000000003','合成扫描专辑','合成艺人','扫描厂牌');
INSERT INTO media(id,release_id,position) VALUES('a1230000-0000-4000-8000-000000000005','a1230000-0000-4000-8000-000000000004',1);
INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
VALUES('a1230000-0000-4000-8000-000000000006','a1230000-0000-4000-8000-000000000005',1,'合成扫描曲目','合成艺人',
	'a1230000-0000-4000-8000-000000000002','synthetic.flac','present',now());
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
VALUES('a1230000-0000-4000-8000-000000000007','a1230000-0000-4000-8000-000000000001','release_correction','release',
	'a1230000-0000-4000-8000-000000000004','a1230000-0000-4000-8000-000000000008','fixture',1,2,'{}','{}','{}','fixture');
INSERT INTO release_corrections(release_id,field,mode,value,operation_id)
VALUES('a1230000-0000-4000-8000-000000000004','title','set','"人工合成专辑"','a1230000-0000-4000-8000-000000000007');
INSERT INTO track_corrections(track_id,field,mode,value,operation_id)
VALUES('a1230000-0000-4000-8000-000000000006','artist','set','"人工合成艺人"','a1230000-0000-4000-8000-000000000007');
INSERT INTO external_snapshots(id,source,entity_type,entity_id,request,body,fetched_at)
VALUES('a1230000-0000-4000-8000-000000000009','musicbrainz','release','a1230000-0000-4000-8000-000000000010','/synthetic','{"fixture":true}',now());
INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis,snapshot_id)
VALUES('a1230000-0000-4000-8000-000000000004','label','musicbrainz','set','"外部厂牌"','a1230000-0000-4000-8000-000000000007',
	'"扫描厂牌"','a1230000-0000-4000-8000-000000000009');
INSERT INTO track_external_values(track_id,field,source,mode,value,operation_id,scan_basis,snapshot_id)
VALUES('a1230000-0000-4000-8000-000000000006','title','musicbrainz','set','"外部曲名"','a1230000-0000-4000-8000-000000000007',
	'"合成扫描曲目"','a1230000-0000-4000-8000-000000000009');
INSERT INTO curation_correction_scopes(directory_key,source_digest,release_ids,status,operation_id,finished_at)
VALUES('合成目录','synthetic',ARRAY['a1230000-0000-4000-8000-000000000004']::uuid[],'done','a1230000-0000-4000-8000-000000000007',now());
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,display_value,sources,operation_id,scan_basis)
VALUES('合成目录','synthetic','a1230000-0000-4000-8000-000000000004','album_type','','ep','EP','[{"tag":"ALBUMTYPE","quote":"ep"}]',
	'a1230000-0000-4000-8000-000000000007','[]');
INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,writer_level,scan_basis)
VALUES('a1230000-0000-4000-8000-000000000004','label','fixture','set','"模型厂牌"','a1230000-0000-4000-8000-000000000007',2,'"扫描厂牌"');
`

func assertFieldProjectionMigrationCandidates(t *testing.T, db *sql.DB) {
	t.Helper()
	var candidates, constraints int
	err := db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM catalog_layer_values WHERE release_id='a1230000-0000-4000-8000-000000000004' AND
			((layer='manual' AND field IN ('title','artist')) OR (layer='scan' AND field IN ('title','label') AND value <> 'null')
			OR (layer='external' AND source='musicbrainz' AND evidence->>'snapshot_id'='a1230000-0000-4000-8000-000000000009')
			OR (layer='model' AND ((field='album_types' AND evidence @? '$[*].tag') OR (field='label' AND source='fixture'))))),
		(SELECT count(*) FROM pg_constraint WHERE contype='f' AND confrelid='external_snapshots'::regclass
			AND conrelid IN ('release_external_values'::regclass,'track_external_values'::regclass))`).Scan(&candidates, &constraints)
	if err != nil || candidates != 9 || constraints != 2 {
		t.Errorf("0123 升级后公共候选 %d 行、快照外键 %d 条、错误 %v，期望 9 行及 2 条外键", candidates, constraints, err)
	}
}

func fieldProjectionRollbackDisplay(t *testing.T, db *sql.DB) string {
	t.Helper()
	var value string
	err := db.QueryRowContext(t.Context(), `SELECT jsonb_build_array(to_jsonb(r),to_jsonb(t))::text
		FROM release_effective r, track_effective t WHERE r.id='a1230000-0000-4000-8000-000000000004'
		  AND t.id='a1230000-0000-4000-8000-000000000006'`).Scan(&value)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
