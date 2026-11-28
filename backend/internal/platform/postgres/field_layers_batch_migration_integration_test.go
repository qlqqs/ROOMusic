package postgres

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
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

func TestPostgreSQLFieldLayersLegacyMissingScanBasis(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	databaseURL := postgrestest.NewDatabase(t, "roomusic_field_layers_legacy_")
	legacy, err := Open(t.Context(), databaseURL, WithMigrationFS(migrationPrefix(available, 119)))
	if err != nil {
		t.Fatalf("迁到 0119：%v", err)
	}
	defer legacy.Close()
	rollbackExec(t, legacy, correctionRollbackSeed)
	rollbackExec(t, legacy, `
UPDATE releases SET title='旧模型发行' WHERE title='合成发行';
INSERT INTO releases(id,group_id,title,artist)
SELECT gen_random_uuid(),id,title,'合成艺人' FROM release_groups
CROSS JOIN (VALUES ('旧外部发行'),('新写入发行')) AS fixture(title);

INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id,origin)
SELECT gen_random_uuid(),u.id,fixture.kind,'release',r.id,gen_random_uuid(),fixture.owner,
 1,2,'{}','{}','{}','legacy-basis',fixture.origin::jsonb
FROM (VALUES
 ('旧外部发行','legacy-external','release_auto_correction','{"provider_kind":"source","provider":"musicbrainz"}'),
 ('旧模型发行','legacy-model','model_correction','{"mode":"model_correction","provider_kind":"model","provider":"model_correction"}'),
 ('新写入发行','new-external','release_auto_correction','{"provider_kind":"source","provider":"musicbrainz"}'),
 ('新写入发行','new-model','release_auto_correction','{"provider_kind":"model","provider":"library_evidence"}')
) AS fixture(title,owner,kind,origin)
JOIN releases r USING (title) CROSS JOIN users u;

INSERT INTO release_auto_values(release_id,field,mode,list_value,operation_id,writer_level,scan_basis)
SELECT target_id,'album_type','set',ARRAY['Live'],id,4,NULL FROM operations WHERE fingerprint='legacy-external';
INSERT INTO curation_correction_scopes(directory_key,source_digest,release_ids,status,operation_id,finished_at)
SELECT '旧模型目录','旧文件摘要',ARRAY[target_id],'done',id,now() FROM operations WHERE fingerprint='legacy-model';
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,display_field,before_value,value,sources,operation_id)
SELECT s.directory_key,s.source_digest,s.release_ids[1],f.field,f.display_field,'',f.value,
 jsonb_build_array(jsonb_build_object('tag','COMMENT','quote',f.value)),s.operation_id
FROM curation_correction_scopes s
CROSS JOIN (VALUES ('medium',NULL,'CD'),('album_type',NULL,'EP'),('edition','edition','Deluxe Edition'))
 AS f(field,display_field,value);
`)

	db, err := Open(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("从 0119 一批升级到最新版本：%v", err)
	}
	defer db.Close()

	bases := fieldLayerMigrationRows(t, db, `
SELECT o.fingerprint||'/'||v.field, coalesce(v.scan_basis::text,'SQL NULL')
FROM catalog_layer_values v JOIN operations o ON o.id=v.operation_id
WHERE o.fingerprint IN ('legacy-external','legacy-model')`)
	wantBases := map[string]string{
		"legacy-external/album_types": "SQL NULL",
		"legacy-model/album_types":    "SQL NULL",
		"legacy-model/media_type":     "SQL NULL",
		"legacy-model/edition":        "SQL NULL",
	}
	if !maps.Equal(bases, wantBases) {
		t.Errorf("升级后的旧扫描依据为 %v，期望 %v", bases, wantBases)
	}

	if err := maintenance.Initialize(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, value := range []struct {
		owner, field, layer, source, value, basis string
		level                                     catalog.AutoWriterLevel
	}{
		{"new-external", "album_types", "external", "musicbrainz", `["Single"]`, `[]`, catalog.LevelProgramExternal},
		{"new-model", "edition", "model", "library_evidence", `"Anniversary Edition"`, `null`, catalog.LevelModelLocal},
	} {
		var release, operation string
		err := tx.QueryRowContext(t.Context(), `SELECT target_id,id FROM operations WHERE fingerprint=$1`, value.owner).Scan(&release, &operation)
		if err != nil {
			t.Fatal(err)
		}
		prior, blocked, err := governance.WriteLayerValue(t.Context(), tx, governance.LayerChange{
			LayerField: governance.LayerField{Target: "release", ID: release, Layer: value.layer, Field: value.field, Source: value.source},
			Next: &governance.LayerValue{Mode: "set", Value: json.RawMessage(value.value), ScanBasis: json.RawMessage(value.basis),
				OperationID: operation, WriterLevel: value.level},
		})
		if err != nil || blocked || prior != nil {
			t.Fatalf("新写入 %s 的前态为 %+v，受抑制 %t，错误 %v", value.field, prior, blocked, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var rawReleases []byte
	if err := db.QueryRowContext(t.Context(), `SELECT jsonb_agg(id ORDER BY id) FROM releases`).Scan(&rawReleases); err != nil {
		t.Fatal(err)
	}
	var releases []string
	if err := json.Unmarshal(rawReleases, &releases); err != nil {
		t.Fatal(err)
	}
	refresh := func(t *testing.T) {
		t.Helper()
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := governance.RefreshFieldLayers(t.Context(), tx, releases); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	const projected = `
SELECT r.title||'/'||f.field, concat_ws('|',f.layer,f.valid::text,f.shown::text,f.value)
FROM catalog_field_layers f JOIN releases r ON r.id=f.release_id WHERE f.operation_id IS NOT NULL
UNION ALL
SELECT '显示/'||r.title||'/'||f.field, f.value::text
FROM release_effective e JOIN releases r ON r.id=e.id
CROSS JOIN LATERAL (VALUES ('album_types',to_jsonb(e.album_types)),('media_type',to_jsonb(e.media_type)),
 ('edition',to_jsonb(e.edition))) AS f(field,value)
WHERE f.value IS NOT NULL AND f.value<>'[]'::jsonb`
	want := map[string]string{
		"旧外部发行/album_types":    `external|true|true|["Live"]`,
		"旧模型发行/album_types":    `model|true|true|["EP"]`,
		"旧模型发行/media_type":     `model|true|true|"cd"`,
		"旧模型发行/edition":        `model|true|true|"Deluxe Edition"`,
		"新写入发行/album_types":    `external|true|true|["Single"]`,
		"新写入发行/edition":        `model|true|true|"Anniversary Edition"`,
		"显示/旧外部发行/album_types": `["Live"]`,
		"显示/旧模型发行/album_types": `["EP"]`,
		"显示/旧模型发行/media_type":  `"cd"`,
		"显示/旧模型发行/edition":     `"Deluxe Edition"`,
		"显示/新写入发行/album_types": `["Single"]`,
		"显示/新写入发行/edition":     `"Anniversary Edition"`,
	}
	t.Run("升级后", func(t *testing.T) {
		refresh(t)
		if got := fieldLayerMigrationRows(t, db, projected); !maps.Equal(got, want) {
			t.Errorf("取值表与显示视图为 %v，期望 %v", got, want)
		}
	})
	t.Run("重扫后", func(t *testing.T) {
		// 模拟扫描提交新字段值后重算，目录摘要和成员保持相同。
		rollbackExec(t, db, `UPDATE releases SET album_types=ARRAY['Album'];
UPDATE releases SET media_type='web',edition='新扫描版本' WHERE title='旧模型发行';
UPDATE releases SET edition='新扫描版本' WHERE title='新写入发行'`)
		refresh(t)
		want["旧外部发行/album_types"] = `external|true|false|["Live"]`
		want["新写入发行/album_types"] = `external|false|false|["Single"]`
		want["新写入发行/edition"] = `model|false|false|"Anniversary Edition"`
		want["显示/旧外部发行/album_types"] = `["Album"]`
		want["显示/新写入发行/album_types"] = `["Album"]`
		want["显示/新写入发行/edition"] = `"新扫描版本"`
		if got := fieldLayerMigrationRows(t, db, projected); !maps.Equal(got, want) {
			t.Errorf("取值表与显示视图为 %v，期望 %v", got, want)
		}
	})
}
