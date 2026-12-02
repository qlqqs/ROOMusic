package app

import (
	"database/sql"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLAdminMusicUploadMigrationRoundTrip(t *testing.T) {
	address := postgrestest.NewSchema(t, "roomusic_upload_migration_")
	files, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	previous, current := fstest.MapFS{}, fstest.MapFS{}
	for _, name := range files {
		if name[:4] > "0145" {
			continue
		}
		content, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file := &fstest.MapFile{Data: content}
		current[name] = file
		if name[:4] < "0145" {
			previous[name] = file
		}
	}
	open := func(source fstest.MapFS, version int) *sql.DB {
		t.Helper()
		db, err := postgres.Open(t.Context(), address, postgres.WithMigrationFS(source))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		var actual int
		if err := db.QueryRowContext(t.Context(), "SELECT max(version) FROM schema_migrations").Scan(&actual); err != nil || actual != version {
			t.Fatalf("迁移版本为 %d，期望 %d，查询错误为 %v", actual, version, err)
		}
		return db
	}
	snapshot := func(db *sql.DB) postgrestest.SchemaSnapshot {
		t.Helper()
		value, err := postgrestest.Snapshot(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}

	db := open(previous, 144)
	app := &integrationTestApplication{database: db}
	admin := app.createUser(t, "admin")
	rootID := uuid.New()
	mustExec(t, app, "INSERT INTO library_roots(id,path) VALUES($1,'/synthetic/uploads')", rootID)
	before := snapshot(db)

	db = open(current, 145)
	app.database = db
	if got := countRows(t, app, `SELECT count(*) FROM library_roots WHERE id=$1 AND path='/synthetic/uploads'`, rootID); got != 1 {
		t.Fatal("迁移后原有目录应保持不变")
	}
	firstUp := snapshot(db)
	uploadRootID := uuid.New()
	mustExec(t, app, "INSERT INTO library_roots(id,path) VALUES($1,'/synthetic/removed')", uploadRootID)
	batchID, folderID := uuid.New(), uuid.New()
	mustExec(t, app, "INSERT INTO upload_batches(id,created_by,root_id,root_path) VALUES($1,$2,$3,'/synthetic/removed')", batchID, admin.id, uploadRootID)
	mustExec(t, app, "INSERT INTO upload_folders(id,batch_id,name,position,track_count,total_bytes) VALUES($1,$2,NULL,0,1,4)", folderID, batchID)
	mustExec(t, app, "INSERT INTO upload_files(id,folder_id,relative_path,size,is_audio) VALUES($1,$2,'01.flac',4,true)", uuid.New(), folderID)
	mustExec(t, app, "DELETE FROM library_roots WHERE id=$1", uploadRootID)
	if got := countRows(t, app, `SELECT count(*) FROM upload_batches b JOIN upload_folders d ON d.batch_id=b.id JOIN upload_files f ON f.folder_id=d.id
		WHERE b.id=$1 AND b.root_id IS NULL AND b.root_path='/synthetic/removed' AND d.name IS NULL AND f.relative_path='01.flac' AND f.is_audio`, batchID); got != 1 {
		t.Fatal("删除目录后应保留批次原路径和零散文件组，并清空目录外键")
	}

	db = open(previous, 144)
	if diff := postgrestest.Diff(before, snapshot(db)); len(diff) != 0 {
		t.Fatalf("0145 回退后的结构或数据与 0144 不符：\n%s", strings.Join(diff, "\n"))
	}
	db = open(current, 145)
	if diff := postgrestest.Diff(firstUp, snapshot(db)); len(diff) != 0 {
		t.Fatalf("0145 再升级后的结构或数据与首次升级不符：\n%s", strings.Join(diff, "\n"))
	}
}
