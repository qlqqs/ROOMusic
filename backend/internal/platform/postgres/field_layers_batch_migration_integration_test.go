package postgres

import (
	"maps"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

const fieldLayersBatchLegacyManualAndMatch = `
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin)
SELECT gen_random_uuid(),'f1130000-0000-4000-8000-000000000001',kind,'release','e1130000-0000-4000-8000-000000000002',
 gen_random_uuid(),fingerprint,1,2,'{}','{}','{}','batch-fixture',origin::jsonb
FROM (VALUES
 ('release_correction','manual-release','{}'),
 ('track_correction','manual-track','{}'),
 ('external_link','match','{"source":"curation","provider_kind":"source","provider":"musicbrainz"}')
) fixture(kind,fingerprint,origin);

INSERT INTO release_corrections(release_id,field,mode,year_value,list_value,operation_id)
SELECT target_id,field,mode,year_value,list_value,id FROM operations
CROSS JOIN (VALUES
 ('year','set',2001,NULL::text[]),
 ('genre','set',NULL,ARRAY['爵士','古典']),
 ('album_type','set',NULL,ARRAY['EP','Live']),
 ('barcode','null',NULL,NULL)
) fixture(field,mode,year_value,list_value)
WHERE fingerprint='manual-release';
INSERT INTO track_corrections(track_id,field,mode,text_value,operation_id)
SELECT t.id,'title','set','手订曲名',o.id
FROM operations o JOIN media m ON m.release_id=o.target_id AND m.position=1
JOIN tracks t ON t.medium_id=m.id AND t.position=1 WHERE o.fingerprint='manual-track';

INSERT INTO curation_release_match_results(release_id,source,status,checked_at,match_operation_id)
SELECT target_id,'musicbrainz','matched',now(),id FROM operations WHERE fingerprint='match';
INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
SELECT gen_random_uuid(),'musicbrainz','release',target_id,'e1210000-0000-4000-8000-000000000031','structure','certain',id
FROM operations WHERE fingerprint='match';`

func TestPostgreSQLFieldLayersBatchUpgradeFrom0119(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	databaseURL := postgrestest.NewDatabase(t, "roomusic_field_layers_batch_")
	legacy, err := Open(t.Context(), databaseURL, WithMigrationFS(migrationPrefix(available, 119)))
	if err != nil {
		t.Fatalf("迁到 0119：%v", err)
	}
	defer legacy.Close()
	rollbackExec(t, legacy, correctionRollbackSeed)
	rollbackExec(t, legacy, fieldLayersLegacyOperations)
	rollbackExec(t, legacy, fieldLayersLegacyValues)
	rollbackExec(t, legacy, fieldLayersBatchLegacyManualAndMatch)

	// 与应用启动相同，一次调用在同一事务内应用全部待执行迁移。
	db, err := Open(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("从 0119 一批升级：%v", err)
	}
	defer db.Close()

	var latest int64
	var fieldVersionCount int
	err = db.QueryRowContext(t.Context(), `SELECT max(version),
 count(*) FILTER (WHERE version BETWEEN 120 AND 124) FROM schema_migrations`).Scan(&latest, &fieldVersionCount)
	if want := available[len(available)-1].Version; err != nil || latest != want || fieldVersionCount != 5 {
		t.Fatalf("迁移记录的最高版本为 %d，0120–0124 有 %d 条，期望 %d 和 5 条，查询错误 %v", latest, fieldVersionCount, want, err)
	}

	got := fieldLayerMigrationRows(t, db, `
SELECT o.fingerprint, concat_ws('|',a.field,a.source,a.writer_level,a.value) FROM release_external_values a
JOIN operations o ON o.id=a.operation_id WHERE o.fingerprint='release_program'
UNION ALL
SELECT o.fingerprint, concat_ws('|',a.field,a.source,a.writer_level,a.value) FROM track_external_values a
JOIN operations o ON o.id=a.operation_id WHERE o.fingerprint='track_program'
UNION ALL
SELECT o.fingerprint, concat_ws('|',a.field,a.source,a.writer_level,a.value) FROM release_unscoped_model_values a
JOIN operations o ON o.id=a.operation_id WHERE o.fingerprint='release_local'
UNION ALL
SELECT o.fingerprint, concat_ws('|',a.field,a.source,a.writer_level,a.value) FROM track_unscoped_model_values a
JOIN operations o ON o.id=a.operation_id WHERE o.fingerprint='track_reference'
UNION ALL
SELECT 'scope/'||v.field, concat_ws('|',v.value,v.scan_basis,prior.fingerprint)
FROM curation_correction_values v JOIN curation_correction_scopes s USING (directory_key,source_digest,operation_id)
JOIN operations prior ON prior.id=(v.previous_auto_slot->>'operation_id')::uuid
WHERE s.status='done' AND v.release_id=ANY(s.release_ids) AND v.field IN ('album','title')
UNION ALL
SELECT o.fingerprint||'/'||c.field, concat_ws('|',c.mode,coalesce(c.value::text,'SQL NULL'))
FROM release_corrections c JOIN operations o ON o.id=c.operation_id AND o.target_id=c.release_id
UNION ALL
SELECT o.fingerprint||'/'||c.field, concat_ws('|',c.mode,c.value)
FROM track_corrections c JOIN tracks t ON t.id=c.track_id JOIN media m ON m.id=t.medium_id
JOIN operations o ON o.id=c.operation_id AND o.target_id=m.release_id
UNION ALL
SELECT 'match', concat_ws('|',m.status,l.source,l.external_id)
FROM curation_release_match_results m JOIN external_links l ON l.object_id=m.release_id AND l.source=m.source
 AND l.operation_id=m.match_operation_id AND l.object_type='release'
`)
	want := map[string]string{
		"release_program":            `album_types|musicbrainz|4|["Album", "Live"]`,
		"track_program":              `artist|musicbrainz|4|"程序外部艺人"`,
		"release_local":              `edition|library_evidence|1|"模型版本"`,
		"track_reference":            `artist|web_search|2|"无范围模型艺人"`,
		"scope/album":                `模型专辑|"合成发行"|scope`,
		"scope/title":                `模型曲名|"扫描曲名"|scope`,
		"manual-release/album_types": `set|["EP", "Live"]`,
		"manual-release/year":        `set|2001`,
		"manual-release/genre":       `set|["爵士", "古典"]`,
		"manual-release/barcode":     `null|SQL NULL`,
		"manual-track/title":         `set|"手订曲名"`,
		"match":                      `matched|musicbrainz|e1210000-0000-4000-8000-000000000031`,
	}
	if !maps.Equal(got, want) {
		t.Errorf("批量升级后的抽查值为 %v，期望 %v", got, want)
	}
}
