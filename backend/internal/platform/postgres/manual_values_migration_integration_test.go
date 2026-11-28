package postgres

import (
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/migrations"
)

const legacyManualValuesSeed = `
INSERT INTO library_roots(id,path)
VALUES('c1220000-0000-4000-8000-000000000001','/synthetic/manual-values');
INSERT INTO media(id,release_id,position)
VALUES('c1220000-0000-4000-8000-000000000002','e1130000-0000-4000-8000-000000000002',1);
INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
VALUES('c1220000-0000-4000-8000-000000000003','c1220000-0000-4000-8000-000000000002',1,'扫描曲目','扫描曲目艺人',
 'c1220000-0000-4000-8000-000000000001','synthetic.flac','2026-01-01T00:00:00Z');
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
SELECT id::uuid,'f1130000-0000-4000-8000-000000000001',kind,'release','e1130000-0000-4000-8000-000000000002',id::uuid,
 'legacy-manual-values',1,2,'{}','{}','{}','legacy-manual-values'
FROM (VALUES
 ('d1220000-0000-4000-8000-000000000001','release_correction'),
 ('d1220000-0000-4000-8000-000000000002','track_correction')
) AS fixture(id,kind);
INSERT INTO release_corrections(release_id,field,mode,text_value,year_value,list_value,operation_id)
SELECT target_id,field,mode,text_value,year_value,list_value,id
FROM operations CROSS JOIN (VALUES
 ('title','set','合成 "现场" 发行',NULL,NULL),
 ('year','set',NULL,1998,NULL),
 ('genre','set',NULL,NULL,ARRAY['爵士','古典']),
 ('album_type','set',NULL,NULL,ARRAY['EP','Live']),
 ('barcode','null',NULL,NULL,NULL)
) AS fixture(field,mode,text_value,year_value,list_value)
WHERE id='d1220000-0000-4000-8000-000000000001';
INSERT INTO track_corrections(track_id,field,mode,text_value,operation_id)
SELECT 'c1220000-0000-4000-8000-000000000003',field,'set',text_value,id
FROM operations CROSS JOIN (VALUES ('title','手订曲名'),('artist','手订演奏者')) AS fixture(field,text_value)
WHERE id='d1220000-0000-4000-8000-000000000002';`

const extendedManualValuesSeed = `
INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
SELECT gen_random_uuid(),actor_id,operation_type,target_type,target_id,gen_random_uuid(),'extended-manual-values',2,3,
 '{}'::jsonb,'{"manual":"synthetic"}'::jsonb,'{}'::jsonb,'extended-manual-values'
FROM operations WHERE fingerprint='legacy-manual-values';
INSERT INTO release_corrections(release_id,field,mode,value,operation_id)
SELECT target_id,'country','set','"JP"'::jsonb,id
FROM operations WHERE fingerprint='extended-manual-values' AND operation_type='release_correction';
INSERT INTO track_corrections(track_id,field,mode,value,operation_id)
SELECT 'c1220000-0000-4000-8000-000000000003',field,mode,value::jsonb,id
FROM operations CROSS JOIN (VALUES
 ('role_credits','set','[{"role":"composer","name":"合成作曲者"}]'),
 ('works','set','[{"title":"合成作品","credits":[]}]'),
 ('lyrics','null',NULL)
) AS fixture(field,mode,value)
WHERE fingerprint='extended-manual-values' AND operation_type='track_correction';`

func TestPostgreSQLMigration0122ManualValuesDataRoundTrip(t *testing.T) {
	const version = 122
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	previous, next := migrationPrefix(available, version-1), migrationPrefix(available, version)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, previous)
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, legacyManualValuesSeed)

	readRows := func(t *testing.T, query string) string {
		t.Helper()
		var rows string
		if err := db.QueryRowContext(t.Context(), query).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	const releaseRows = `SELECT jsonb_agg(to_jsonb(c) ORDER BY field)::text FROM release_corrections c`
	const trackRows = `SELECT jsonb_agg(to_jsonb(c) ORDER BY field)::text FROM track_corrections c`
	const operationRows = `SELECT jsonb_agg(to_jsonb(o) ORDER BY id)::text FROM operations o`
	beforeRelease, beforeTrack, beforeOperations := readRows(t, releaseRows), readRows(t, trackRows), readRows(t, operationRows)

	rollbackApply(t, db, next)
	type migratedRow struct {
		field, mode string
		value       any
	}
	for _, group := range []struct {
		name, query, operationID string
		rows                     []migratedRow
	}{
		{"release", `SELECT mode,value::text,value IS NOT DISTINCT FROM $2::jsonb,operation_id::text
			FROM release_corrections WHERE field=$1`, "d1220000-0000-4000-8000-000000000001", []migratedRow{
			{"title", "set", `"合成 \"现场\" 发行"`},
			{"year", "set", "1998"},
			{"genre", "set", `["爵士","古典"]`},
			{"album_types", "set", `["EP","Live"]`},
			{"barcode", "null", nil},
		}},
		{"track", `SELECT mode,value::text,value IS NOT DISTINCT FROM $2::jsonb,operation_id::text
			FROM track_corrections WHERE field=$1`, "d1220000-0000-4000-8000-000000000002", []migratedRow{
			{"title", "set", `"手订曲名"`},
			{"artist", "set", `"手订演奏者"`},
		}},
	} {
		t.Run("upgrade_"+group.name, func(t *testing.T) {
			for _, expected := range group.rows {
				t.Run(expected.field, func(t *testing.T) {
					var mode, operationID string
					var value sql.NullString
					var matches bool
					err := db.QueryRowContext(t.Context(), group.query, expected.field, expected.value).Scan(&mode, &value, &matches, &operationID)
					if err != nil || !matches || mode != expected.mode || operationID != group.operationID {
						t.Errorf("升级后的 %s 为 mode=%q value=%+v operation_id=%q，期望 mode=%q value=%v operation_id=%s，查询错误 %v",
							expected.field, mode, value, operationID, expected.mode, expected.value, group.operationID, err)
					}
				})
			}
		})
	}
	if got := readRows(t, `SELECT count(*)::text FROM release_corrections WHERE field='album_type'`); got != "0" {
		t.Errorf("升级后旧字段 album_type 仍有 %s 行，期望 0 行", got)
	}
	if got := readRows(t, operationRows); got != beforeOperations {
		t.Errorf("升级后操作记录为 %s，期望 %s", got, beforeOperations)
	}

	rollbackExec(t, db, extendedManualValuesSeed)
	if got := readRows(t, `SELECT count(*)::text FROM release_corrections WHERE field='country'`); got != "1" {
		t.Fatalf("新版发行人工行有 %s 行，期望 1 行", got)
	}
	if got := readRows(t, `SELECT count(*)::text FROM track_corrections WHERE field IN ('role_credits','works','lyrics')`); got != "3" {
		t.Fatalf("新版曲目人工行有 %s 行，期望 3 行", got)
	}
	withNewOperations := readRows(t, operationRows)
	rollbackApply(t, db, previous)
	t.Run("downgrade", func(t *testing.T) {
		for _, check := range []struct{ name, query, want string }{
			{"发行人工表", releaseRows, beforeRelease},
			{"曲目人工表", trackRows, beforeTrack},
			{"含新版历史的操作表", operationRows, withNewOperations},
		} {
			if got := readRows(t, check.query); got != check.want {
				t.Errorf("降级后的%s为 %s，期望 %s", check.name, got, check.want)
			}
		}
	})
}
