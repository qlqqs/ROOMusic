package postgres

import (
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLModelDisplayMigrationRoundTrip(t *testing.T) {
	const version = 119
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, version-1), migrationPrefix(available, version)
	if _, ok := after["0119_model_display_values.sql"]; !ok {
		t.Fatal("缺少 0119 模型显示值迁移")
	}
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, correctionOperationSQL, "model_correction")
	rollbackExec(t, db, `
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,finished_at)
SELECT '合成目录',ARRAY[target_id],'current-source','done',id,now()
FROM operations WHERE operation_type='model_correction';
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id)
SELECT s.directory_key,fixture.digest,s.release_ids[1],fixture.field,'',fixture.value,fixture.sources::jsonb,s.operation_id
FROM curation_correction_scopes s CROSS JOIN (VALUES
 ('current-source','album_type','single','[{"tag":"COMMENT","quote":"single"}]'),
 ('current-source','medium','WEB-DL','[{"directory":"合成目录","segment":0,"quote":"WEB-DL"}]'),
 ('previous-source','medium','Vinyl','[{"directory":"合成目录","segment":0,"quote":"Vinyl"}]')
) AS fixture(digest,field,value,sources);
UPDATE releases SET album_types=ARRAY['Album'],media_type='cd' WHERE id='e1130000-0000-4000-8000-000000000002';`)
	baseline := rollbackSnapshot(t, db)

	checkBackfill := func(t *testing.T) {
		t.Helper()
		var albumType, medium string
		var staleBackfilled bool
		err := db.QueryRowContext(t.Context(), `
SELECT coalesce(max(display_value) FILTER (WHERE field='album_type'),''),
       coalesce(max(display_value) FILTER (WHERE field='medium' AND source_digest='current-source'),''),
       count(display_value) FILTER (WHERE source_digest='previous-source') > 0
FROM curation_correction_values`).Scan(&albumType, &medium, &staleBackfilled)
		if err != nil || albumType != "Single" || medium != "web" || staleBackfilled {
			t.Fatalf("0119 回填专辑类型=%q，介质=%q，过期介质有显示值=%t，错误=%v", albumType, medium, staleBackfilled, err)
		}
		var types, media string
		err = db.QueryRowContext(t.Context(), `
SELECT array_to_string(album_types,','),media_type FROM release_effective
WHERE id='e1130000-0000-4000-8000-000000000002'`).Scan(&types, &media)
		if err != nil || types != "Single" || media != "web" {
			t.Fatalf("0119 升级后发行有效类型=%q，介质=%q，错误=%v", types, media, err)
		}
	}
	rollbackApply(t, db, after)
	checkBackfill(t)
	rollbackApply(t, db, before)
	if diff := postgrestest.Diff(baseline, rollbackSnapshot(t, db)); len(diff) > 0 {
		t.Fatalf("0119 降级后快照不一致：\n%s", strings.Join(diff, "\n"))
	}
	rollbackApply(t, db, after)
	checkBackfill(t)
}
