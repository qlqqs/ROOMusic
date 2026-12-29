package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/migrations"
)

// 0201 只删封面范围索引，回退后的列、表达式和部分索引条件与 0168 建的相同。
func TestPostgreSQLScanArtworkScopeIndexMigration0201(t *testing.T) {
	const index = "scan_observations_artwork_scope_idx"
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	// 返回暂存表各索引的完整定义。
	definitions := func() map[string]string {
		t.Helper()
		rows, err := db.QueryContext(t.Context(), `SELECT indexrelid::regclass::text,pg_get_indexdef(indexrelid)
			FROM pg_index WHERE indrelid='scan_observations'::regclass AND indisvalid`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		result := map[string]string{}
		for rows.Next() {
			var name, definition string
			if err := rows.Scan(&name, &definition); err != nil {
				t.Fatal(err)
			}
			result[name] = definition
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return result
	}

	rollbackApply(t, db, migrationPrefix(available, 168))
	original := definitions()[index]
	var columns, predicate string
	if err := db.QueryRowContext(t.Context(), `SELECT (SELECT string_agg(pg_get_indexdef(i.indexrelid,n,true),', ' ORDER BY n)
			FROM generate_series(1,i.indnkeyatts) n),pg_get_expr(i.indpred,i.indrelid,true)
		FROM pg_index i WHERE i.indexrelid=to_regclass($1)`, index).Scan(&columns, &predicate); err != nil {
		t.Fatal(err)
	}
	if want := "scan_run_id, root_id, organization_scope, md5(observation ->> 'artwork_scope'::text)"; columns != want {
		t.Fatalf("0168 的索引列为 %q，期望 %q", columns, want)
	}
	if want := "observation ? 'artwork'::text OR observation ? 'artwork_deferred'::text"; predicate != want {
		t.Fatalf("0168 的部分索引条件为 %q，期望 %q", predicate, want)
	}

	rollbackApply(t, db, migrationPrefix(available, 200))
	before := definitions()
	if original == "" || before[index] != original {
		t.Fatalf("升级前的索引定义为 %q，0168 建的是 %q", before[index], original)
	}
	for _, step := range []struct {
		name    string
		version int64
		indexed bool
	}{{"升级", 201, false}, {"回退", 200, true}, {"再次升级", 201, false}} {
		rollbackApply(t, db, migrationPrefix(available, step.version))
		got := definitions()
		if definition, exists := got[index]; exists != step.indexed || exists && definition != original {
			t.Errorf("%s后索引存在 = %t、定义为 %q，期望存在 = %t、定义为 %q", step.name, exists, definition, step.indexed, original)
		}
		if want := len(before); step.indexed && len(got) != want || !step.indexed && len(got) != want-1 {
			t.Errorf("%s后暂存表的索引为 %v，其余索引应不变", step.name, got)
		}
		for name, definition := range before {
			if name != index && got[name] != definition {
				t.Errorf("%s后索引 %s 的定义由 %q 变为 %q", step.name, name, definition, got[name])
			}
		}
	}
}
