package library

import (
	"errors"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLMigrateLegacyPaths(t *testing.T) {
	address := postgrestest.NewSchema(t, "migrate_legacy_paths_")
	ctx := t.Context()
	db, err := postgres.Open(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(id, username, password_hash, role)
		VALUES ('00000000-0000-4000-8000-000000000001', 'migration-test', 'synthetic', 'admin');
		INSERT INTO library_roots(id, path, tag_writeback_enabled) VALUES
			('00000000-0000-4000-8000-000000000011', '/music', true),
			('00000000-0000-4000-8000-000000000012', '/music/a', false),
			('00000000-0000-4000-8000-000000000013', '/musicx', true),
			('00000000-0000-4000-8000-000000000014', '/shares/Authorized', false);
		INSERT INTO upload_batches(id, created_by, root_id, root_path)
			SELECT gen_random_uuid(), '00000000-0000-4000-8000-000000000001', id, path FROM library_roots;`)

	type paths struct {
		root, batch string
		writeback   bool
	}
	assertPaths := func(want []paths) {
		t.Helper()
		rows, err := db.QueryContext(ctx, `SELECT r.path, b.root_path, r.tag_writeback_enabled
			FROM library_roots r JOIN upload_batches b ON b.root_id = r.id ORDER BY r.id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []paths
		for rows.Next() {
			var item paths
			if err := rows.Scan(&item.root, &item.batch, &item.writeback); err != nil {
				t.Fatal(err)
			}
			got = append(got, item)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("根目录、上传路径和标签写回设置 = %+v，预期 %+v", got, want)
		}
	}

	const share = "/shares/Music Share"
	exec(`ALTER TABLE upload_batches ADD CONSTRAINT test_reject_new_upload_path CHECK (root_path <> '/shares/Music Share/a')`)
	var pgError *pgconn.PgError
	if err := MigrateLegacyPaths(ctx, db, share); !errors.As(err, &pgError) ||
		pgError.Code != "23514" || pgError.ConstraintName != "test_reject_new_upload_path" {
		t.Fatalf("应在改写上传路径时触发测试约束，实际 %v", err)
	}
	assertPaths([]paths{
		{"/music", "/music", true}, {"/music/a", "/music/a", false},
		{"/musicx", "/musicx", true}, {"/shares/Authorized", "/shares/Authorized", false},
	})
	exec(`ALTER TABLE upload_batches DROP CONSTRAINT test_reject_new_upload_path`)
	if err := MigrateLegacyPaths(ctx, db, share); err != nil {
		t.Fatal(err)
	}
	assertPaths([]paths{
		{share, share, true}, {share + "/a", share + "/a", false},
		{"/musicx", "/musicx", true}, {"/shares/Authorized", "/shares/Authorized", false},
	})
}
