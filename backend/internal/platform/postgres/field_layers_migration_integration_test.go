package postgres

import (
	"database/sql"
	"maps"
	"testing"

	"github.com/qlqq/roomusic/backend/migrations"
)

const fieldLayersLegacyOperations = `
INSERT INTO library_roots(id,path) VALUES('c1200000-0000-4000-8000-000000000001','/synthetic/field-layers');
INSERT INTO media(id,release_id,position) VALUES('c1200000-0000-4000-8000-000000000002','e1130000-0000-4000-8000-000000000002',1);
INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
SELECT gen_random_uuid(),'c1200000-0000-4000-8000-000000000002',n,'扫描曲名','扫描艺人',
 'c1200000-0000-4000-8000-000000000001',n||'.flac','present',now()
FROM generate_series(1,4) n;

INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin)
SELECT gen_random_uuid(),'f1130000-0000-4000-8000-000000000001',kind,'release','e1130000-0000-4000-8000-000000000002',
 gen_random_uuid(),name,1,2,'{}','{}','{}','fixture',origin::jsonb
FROM (VALUES
 ('scope','model_correction','{"mode":"model_correction","provider_kind":"model","provider":"model_correction"}'),
 ('release_local','release_auto_correction','{"mode":"local_cleanup","provider_kind":"model","provider":"library_evidence"}'),
 ('release_reference','release_auto_correction','{"provider_kind":"model","provider":"web_search"}'),
 ('release_reference_scoped','release_auto_correction','{"provider_kind":"model","provider":"web_search"}'),
 ('release_model_external','release_auto_correction','{"provider_kind":"model","provider":"fixture"}'),
 ('release_program','release_auto_correction','{"provider_kind":"source","provider":"musicbrainz"}'),
 ('release_null_local','release_auto_correction','{"mode":"local_cleanup","provider_kind":"model","provider":"library_evidence"}'),
 ('release_null_reference','release_auto_correction','{"provider_kind":"model","provider":"web_search"}'),
 ('release_null_external','release_auto_correction','{}'),
 ('track_reference_scoped','track_auto_correction','{"provider_kind":"model","provider":"web_search"}'),
 ('track_local','track_auto_correction','{"mode":"local_cleanup","provider_kind":"model","provider":"library_evidence"}'),
 ('track_reference','track_auto_correction','{"provider_kind":"model","provider":"web_search"}'),
 ('track_model_external','track_auto_correction','{"provider_kind":"model","provider":"fixture"}'),
 ('track_program','track_auto_correction','{"provider_kind":"source","provider":"musicbrainz"}'),
 ('track_null_external','track_auto_correction','{"provider_kind":"source","provider":"fixture"}')
) fixture(name,kind,origin);
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,finished_at)
SELECT '合成分层目录',ARRAY[target_id],'field-layer-fixture','done',id,now() FROM operations WHERE fingerprint='scope';

INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,display_field,before_value,value,sources,operation_id)
SELECT s.directory_key,s.source_digest,s.release_ids[1],t.id,fixture.field,fixture.display_field,fixture.before_value,fixture.value,
 jsonb_build_array(jsonb_build_object('tag',fixture.tag,'quote',fixture.value)),s.operation_id
FROM curation_correction_scopes s
CROSS JOIN (VALUES
 (NULL::integer,'album','title','合成发行','模型专辑','ALBUM'),
 (NULL,'catalog_number','catalog_number','','CAT-2','CATALOGNUMBER'),
 (1,'title','title','扫描曲名','模型曲名','TITLE'),
 (1,'artist','artist','扫描艺人','模型艺人','ARTIST')
) fixture(position,field,display_field,before_value,value,tag)
LEFT JOIN tracks t ON t.position=fixture.position;
`

const fieldLayersLegacyValues = `
INSERT INTO release_auto_values(release_id,field,mode,text_value,year_value,list_value,operation_id,writer_level,scan_basis)
SELECT o.target_id,field,mode,text_value,year_value,list_value,o.id,writer_level,scan_basis::jsonb
FROM (VALUES
 ('scope','title','set','模型专辑',NULL::integer,NULL::text[],1,'"合成发行"'),
 ('release_reference_scoped','catalog_number','set','CAT-2',NULL,NULL,2,'null'),
 ('release_local','edition','set','模型版本',NULL,NULL,1,NULL),
 ('release_reference','label','set','模型厂牌',NULL,NULL,2,'null'),
 ('release_model_external','year','set',NULL,1998,NULL,3,'null'),
 ('release_program','album_type','set',NULL,NULL,ARRAY['Album','Live'],4,'[]'),
 ('release_null_local','album_artist','set','旧本地艺人',NULL,NULL,NULL,NULL),
 ('release_null_reference','barcode','set','123456789012',NULL,NULL,NULL,NULL),
 ('release_null_external','genre','null',NULL,NULL,NULL,NULL,NULL)
) fixture(owner,field,mode,text_value,year_value,list_value,writer_level,scan_basis)
JOIN operations o ON o.fingerprint=fixture.owner;

INSERT INTO track_auto_values(track_id,field,mode,text_value,operation_id,writer_level,scan_basis)
SELECT t.id,field,'set',text_value,o.id,writer_level,scan_basis::jsonb
FROM (VALUES
 ('scope',1,'title','模型曲名',1,'"扫描曲名"'),
 ('track_reference_scoped',1,'artist','模型艺人',2,'"扫描艺人"'),
 ('track_local',2,'title','无范围模型曲名',1,NULL),
 ('track_reference',2,'artist','无范围模型艺人',2,'"扫描艺人"'),
 ('track_model_external',3,'title','外部模型曲名',3,'"扫描曲名"'),
 ('track_program',3,'artist','程序外部艺人',4,'"扫描艺人"'),
 ('track_null_external',4,'title','旧外部曲名',NULL,NULL)
) fixture(owner,position,field,text_value,writer_level,scan_basis)
JOIN operations o ON o.fingerprint=fixture.owner
JOIN tracks t ON t.position=fixture.position;
`

func fieldLayerMigrationRows(t *testing.T, db *sql.DB, query string) map[string]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		if previous, exists := result[key]; exists {
			t.Errorf("%s 有重复行 %q 与 %q", key, previous, value)
		}
		result[key] = value
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPostgreSQLFieldLayersMigrationData(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	previous, current := migrationPrefix(available, 119), migrationPrefix(available, 120)
	rollbackApply(t, db, previous)
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, fieldLayersLegacyOperations)
	rollbackExec(t, db, fieldLayersLegacyValues)

	// 整行 JSON 核对所有旧列，并另记扫描依据的 SQL NULL 状态。
	const legacyRowsSQL = `
SELECT 'release/'||release_id||'/'||field, (to_jsonb(a)||jsonb_build_object('basis_is_sql_null',scan_basis IS NULL))::text FROM release_auto_values a
UNION ALL
SELECT 'track/'||track_id||'/'||field, (to_jsonb(a)||jsonb_build_object('basis_is_sql_null',scan_basis IS NULL))::text FROM track_auto_values a
UNION ALL
SELECT 'scope/'||id,to_jsonb(v)::text FROM curation_correction_values v`
	before := fieldLayerMigrationRows(t, db, legacyRowsSQL)
	rollbackApply(t, db, current)

	stored := fieldLayerMigrationRows(t, db, `
SELECT fingerprint, concat_ws('|',destination,field,source,coalesce(writer_level::text,'SQL NULL'),mode,
 value::text,coalesce(scan_basis::text,'SQL NULL'),coalesce(snapshot_id::text,'SQL NULL'))
FROM (
 SELECT '发行外部' AS destination,field,source,writer_level,mode,value,scan_basis,snapshot_id,operation_id FROM release_external_values
 UNION ALL SELECT '发行无范围模型',field,source,writer_level,mode,value,scan_basis,NULL,operation_id FROM release_unscoped_model_values
 UNION ALL SELECT '曲目外部',field,source,writer_level,mode,value,scan_basis,snapshot_id,operation_id FROM track_external_values
 UNION ALL SELECT '曲目无范围模型',field,source,writer_level,mode,value,scan_basis,NULL,operation_id FROM track_unscoped_model_values
) values_by_layer JOIN operations o ON o.id=values_by_layer.operation_id`)
	wantStored := map[string]string{
		"release_local":          `发行无范围模型|edition|library_evidence|1|set|"模型版本"|SQL NULL|SQL NULL`,
		"release_reference":      `发行无范围模型|label|web_search|2|set|"模型厂牌"|null|SQL NULL`,
		"release_model_external": `发行外部|year|fixture|3|set|1998|null|SQL NULL`,
		"release_program":        `发行外部|album_types|musicbrainz|4|set|["Album", "Live"]|[]|SQL NULL`,
		"release_null_local":     `发行无范围模型|album_artist|library_evidence|SQL NULL|set|"旧本地艺人"|SQL NULL|SQL NULL`,
		"release_null_reference": `发行无范围模型|barcode|web_search|SQL NULL|set|"123456789012"|SQL NULL|SQL NULL`,
		"release_null_external":  `发行外部|genre||SQL NULL|null|null|SQL NULL|SQL NULL`,
		"track_local":            `曲目无范围模型|title|library_evidence|1|set|"无范围模型曲名"|SQL NULL|SQL NULL`,
		"track_reference":        `曲目无范围模型|artist|web_search|2|set|"无范围模型艺人"|"扫描艺人"|SQL NULL`,
		"track_model_external":   `曲目外部|title|fixture|3|set|"外部模型曲名"|"扫描曲名"|SQL NULL`,
		"track_program":          `曲目外部|artist|musicbrainz|4|set|"程序外部艺人"|"扫描艺人"|SQL NULL`,
		"track_null_external":    `曲目外部|title|fixture|SQL NULL|set|"旧外部曲名"|SQL NULL|SQL NULL`,
	}
	if !maps.Equal(stored, wantStored) {
		t.Errorf("分层值实际 %v，期望 %v", stored, wantStored)
	}

	scoped := fieldLayerMigrationRows(t, db, `
SELECT v.field,concat_ws('|',prior.fingerprint,v.previous_auto_slot->>'writer_level',v.value,
 coalesce((v.previous_auto_slot->'scan_basis')::text,'SQL NULL'),coalesce(v.scan_basis::text,'SQL NULL'))
FROM curation_correction_values v
JOIN operations prior ON prior.id=(v.previous_auto_slot->>'operation_id')::uuid
JOIN operations owner ON owner.id=v.operation_id AND owner.fingerprint='scope'`)
	wantScoped := map[string]string{
		"album":          `scope|1|模型专辑|"合成发行"|"合成发行"`,
		"catalog_number": `release_reference_scoped|2|CAT-2|null|SQL NULL`,
		"title":          `scope|1|模型曲名|"扫描曲名"|"扫描曲名"`,
		"artist":         `track_reference_scoped|2|模型艺人|"扫描艺人"|SQL NULL`,
	}
	if !maps.Equal(scoped, wantScoped) {
		t.Errorf("范围修正迁移实际 %v，期望 %v", scoped, wantScoped)
	}

	rollbackApply(t, db, previous)
	after := fieldLayerMigrationRows(t, db, legacyRowsSQL)
	if !maps.Equal(after, before) {
		for key, want := range before {
			if got := after[key]; got != want {
				t.Errorf("回退行 %s 实际 %s，期望 %s", key, got, want)
			}
		}
		for key, got := range after {
			if _, exists := before[key]; !exists {
				t.Errorf("回退产生额外行 %s：%s", key, got)
			}
		}
	}
}
