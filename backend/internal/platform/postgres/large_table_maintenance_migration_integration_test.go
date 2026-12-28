package postgres

import (
	"database/sql"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

// 结构快照不含表的存储参数，往返用例看不到它们，这里直接读 pg_class。
func TestPostgreSQLLargeTableMaintenanceMigration0196(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, upgraded := migrationPrefix(available, 195), migrationPrefix(available, 196)
	large := []string{
		"artist_credits", "artist_effective_credits", "artist_tag_evidence", "catalog_field_layers",
		"catalog_projection_subject_state", "catalog_projection_work", "catalog_search_values", "external_links",
		"library_parse_cache", "operations", "scan_catalog_changes", "track_credits", "track_external_values",
		"track_file_ids", "track_identifiers", "track_observations", "tracks",
	}
	assertState := func(stage string, tables []string, redundantIndex bool) {
		t.Helper()
		var configured string
		if err := db.QueryRowContext(t.Context(), `SELECT coalesce(string_agg(relname,',' ORDER BY relname COLLATE "C"),'') FROM pg_class
			WHERE relnamespace=current_schema()::regnamespace AND relkind='r' AND reloptions @> ARRAY[
				'autovacuum_vacuum_scale_factor=0.02','autovacuum_analyze_scale_factor=0.02','autovacuum_vacuum_insert_scale_factor=0.05']`).Scan(&configured); err != nil {
			t.Fatal(err)
		}
		if want := strings.Join(tables, ","); configured != want {
			t.Errorf("%s：带三个参数的表为 %q，预期 %q", stage, configured, want)
		}
		var leftover int
		if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_class
			WHERE relnamespace=current_schema()::regnamespace AND relkind='r' AND reloptions::text LIKE '%autovacuum%'`).Scan(&leftover); err != nil {
			t.Fatal(err)
		}
		if leftover != len(tables) {
			t.Errorf("%s：有 autovacuum 参数的表共 %d 张，预期 %d 张", stage, leftover, len(tables))
		}
		var exists bool
		if err := db.QueryRowContext(t.Context(), `SELECT to_regclass('catalog_search_values_release_idx') IS NOT NULL`).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists != redundantIndex {
			t.Errorf("%s：catalog_search_values_release_idx 存在 = %t，预期 %t", stage, exists, redundantIndex)
		}
	}

	rollbackApply(t, db, old)
	assertState("升级前", nil, true)
	rollbackApply(t, db, upgraded)
	assertState("升级后", large, false)
	rollbackApply(t, db, old)
	assertState("回退后", nil, true)
	rollbackApply(t, db, upgraded)
	assertState("再次升级后", large, false)
}

// 待执行的迁移共用一个事务：前面的语句留下延迟外键检查时，升级和回退仍要能执行 ALTER TABLE。
func TestPostgreSQLLargeTableMaintenanceMigrationWithDeferredChecks(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	rollbackApply(t, db, migrationPrefix(available, 195))
	migration := findMigrationByVersion(t, 196)
	for _, step := range []struct {
		name string
		sql  []byte
	}{{"升级", migration.SQL}, {"回退", migration.Down.SQL}} {
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(t.Context(), `WITH phase AS (
				INSERT INTO catalog_projection_phases(build_id,phase,subject_kind,total)
				VALUES(gen_random_uuid(),'tracks','track',1) RETURNING build_id,phase,subject_kind)
			INSERT INTO catalog_projection_work(build_id,phase,subject_kind,subject_id)
			SELECT build_id,phase,subject_kind,gen_random_uuid() FROM phase`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(t.Context(), string(step.sql)); err != nil {
			t.Fatalf("同一事务内有延迟外键检查时%s失败：%v", step.name, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

var searchValuesScan = regexp.MustCompile(`(?:Index(?: Only)? Scan using|Bitmap Index Scan on) (\S+)`)

// 删掉单列索引后，按发行删除、查找和外键级联都要由唯一约束的索引承担。
func TestPostgreSQLSearchValuesByReleaseUseUniqueIndex(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	rollbackApply(t, db, migrationPrefix(available, 196))
	group := uuid.New()
	rollbackExec(t, db, `INSERT INTO release_groups(id) VALUES($1)`, group)
	rollbackExec(t, db, `INSERT INTO releases(id,group_id,title,artist)
		SELECT gen_random_uuid(),$1,'合成发行 '||n,'合成艺人' FROM generate_series(1,2000) n`, group)
	rollbackExec(t, db, `INSERT INTO catalog_search_values(id,release_id,field,position,original_value,normalized_value,
			normalization_version,projection_generation,short_grams)
		SELECT gen_random_uuid(),r.id,'label',n,'合成厂牌','合成厂牌',1,1,ARRAY['合成'] FROM releases r CROSS JOIN generate_series(1,10) n`)
	postgrestest.AnalyzeSchema(t, t.Context(), db, "catalog_search_values")

	var unique string
	if err := db.QueryRowContext(t.Context(), `SELECT conindid::regclass::text FROM pg_constraint
		WHERE conrelid='catalog_search_values'::regclass AND contype='u'`).Scan(&unique); err != nil {
		t.Fatal(err)
	}
	var releases []string
	rows, err := db.QueryContext(t.Context(), `SELECT id::text FROM releases ORDER BY id LIMIT 20`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		releases = append(releases, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, statement string
		argument        any
	}{
		{"批量删除", `DELETE FROM catalog_search_values WHERE release_id=ANY($1::uuid[])`, releases},
		{"批量查找", `SELECT original_value FROM catalog_search_values WHERE release_id=ANY($1::uuid[])`, releases},
		{"外键级联的单值删除", `DELETE FROM ONLY catalog_search_values WHERE $1::uuid OPERATOR(pg_catalog.=) release_id`, releases[0]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainText(t, db, tc.statement, tc.argument)
			var used []string
			for _, match := range searchValuesScan.FindAllStringSubmatch(plan, -1) {
				used = append(used, match[1])
			}
			if !slices.Equal(used, []string{unique}) || strings.Contains(plan, "Seq Scan") {
				t.Fatalf("使用的索引为 %q，预期只用 %s：\n%s", used, unique, plan)
			}
		})
	}
}

func explainText(t *testing.T, db *sql.DB, statement string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "EXPLAIN "+statement, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}
