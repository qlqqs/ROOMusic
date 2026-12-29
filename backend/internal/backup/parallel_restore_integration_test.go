package backup

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

// 在完整迁移后的库上补几类对象和一张较大的表，让并行导入确实有数据、索引、外键可分给多个进程。
const parallelRestoreSeed = `
CREATE TABLE public.restore_parent(id bigserial PRIMARY KEY, body text NOT NULL, CONSTRAINT restore_parent_body CHECK (length(body) > 0));
INSERT INTO public.restore_parent(body)
 SELECT string_agg(md5(g::text || ':' || part::text), '') FROM generate_series(1,2000) g, generate_series(1,64) part GROUP BY g ORDER BY g;
CREATE INDEX restore_parent_prefix ON public.restore_parent(left(body, 8)) WHERE id > 10;
CREATE TABLE public.restore_child(id int PRIMARY KEY REFERENCES public.restore_parent(id) ON DELETE CASCADE, note text UNIQUE);
INSERT INTO public.restore_child SELECT g, 'n' || g FROM generate_series(1,1500) g;
CREATE FUNCTION public.restore_touch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.note := NEW.note || '!'; RETURN NEW; END $$;
CREATE TRIGGER restore_child_touch BEFORE UPDATE ON public.restore_child FOR EACH ROW EXECUTE FUNCTION public.restore_touch();`

// migratedArchive 返回一份完整迁移后的合成库的归档，以及导出时各表的内容。
func migratedArchive(t *testing.T, ctx context.Context) (string, map[string]string) {
	t.Helper()
	address := postgrestest.NewDatabase(t, "backup_")
	db, err := postgres.Open(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, parallelRestoreSeed); err != nil {
		t.Fatal(err)
	}
	settings := integrationSettings(t, address)
	file, err := NewService(settings, nil).RunNow(ctx, db, SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(settings.Directory, file.Name), tableContents(t, ctx, db)
}

func queryStrings(t *testing.T, ctx context.Context, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return values
}

// tableContents 返回每张表的行数与内容校验和。
func tableContents(t *testing.T, ctx context.Context, db *sql.DB) map[string]string {
	t.Helper()
	contents := map[string]string{}
	for _, table := range queryStrings(t, ctx, db, `SELECT format('%I.%I',schemaname,tablename) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog','information_schema')`) {
		contents[table] = queryStrings(t, ctx, db, `SELECT count(*) || ':' || coalesce(md5(string_agg(r::text, '|' ORDER BY r::text)), '') FROM `+table+` r`)[0]
	}
	return contents
}

// databaseObjects 在表内容之外再收集列、索引、约束、触发器、序列、函数与视图的定义。
func databaseObjects(t *testing.T, ctx context.Context, address string) map[string]string {
	t.Helper()
	db, err := postgres.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	objects := tableContents(t, ctx, db)
	for kind, query := range map[string]string{
		"列": `SELECT attrelid::regclass || '.' || attname || ' ' || format_type(atttypid,atttypmod) || ' ' || attnotnull || ' ' || coalesce(pg_get_expr(adbin,adrelid),'')
 FROM pg_attribute JOIN pg_class c ON c.oid=attrelid LEFT JOIN pg_attrdef ON adrelid=attrelid AND adnum=attnum
 WHERE relnamespace='public'::regnamespace AND relkind IN ('r','p') AND attnum>0 AND NOT attisdropped`,
		"索引":  `SELECT pg_get_indexdef(indexrelid) || ' ' || indisvalid || ' ' || indisready FROM pg_index JOIN pg_class c ON c.oid=indexrelid WHERE relnamespace='public'::regnamespace`,
		"约束":  `SELECT conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid) || ' ' || convalidated FROM pg_constraint WHERE connamespace='public'::regnamespace AND conrelid<>0`,
		"触发器": `SELECT pg_get_triggerdef(oid) || ' ' || tgenabled::text FROM pg_trigger WHERE NOT tgisinternal`,
		"序列":  `SELECT schemaname || '.' || sequencename || ' ' || coalesce(last_value,-1) || ' ' || increment_by FROM pg_sequences`,
		"函数":  `SELECT oid::regprocedure || ' ' || md5(prosrc) || ' ' || provolatile::text FROM pg_proc WHERE pronamespace='public'::regnamespace`,
		"视图":  `SELECT viewname || ' ' || definition FROM pg_views WHERE schemaname='public'`,
		"扩展":  `SELECT extname || ' ' || extversion FROM pg_extension`,
	} {
		for _, value := range queryStrings(t, ctx, db, query) {
			objects[kind+" "+value] = ""
		}
	}
	return objects
}

func requireSameObjects(t *testing.T, got, want map[string]string) {
	t.Helper()
	if maps.Equal(got, want) {
		return
	}
	for name, value := range want {
		if other, ok := got[name]; !ok || other != value {
			t.Errorf("缺少或不同：%s（%q，期望 %q）", name, other, value)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("多出：%s", name)
		}
	}
}

func publicTables(t *testing.T, ctx context.Context, address string) int {
	t.Helper()
	db, err := postgres.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_class WHERE relnamespace='public'::regnamespace`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func isImport(c Command) bool {
	return filepath.Base(c.Path) == "pg_restore" && c.Args[0] == "--no-owner"
}

func TestPostgreSQLBackupParallelRestoreMatchesSingleTransaction(t *testing.T) {
	previous := runtime.GOMAXPROCS(4)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	path, contents := migratedArchive(t, ctx)
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	parallelURL, singleURL := postgrestest.NewDatabase(t, "restore_parallel_"), postgrestest.NewDatabase(t, "restore_single_")
	settings := integrationSettings(t, parallelURL)
	var args []string
	parallel := NewService(settings, nil, WithRunner(runnerFunc(func(ctx context.Context, c Command) error {
		args = c.Args
		return (ExecRunner{}).Run(ctx, c)
	})))
	if err := parallel.restoreArchive(ctx, file); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "--jobs=4") || slices.Contains(args, "--single-transaction") {
		t.Fatalf("没有按并行方式导入：%q", args)
	}

	address, env, err := connectionArguments(singleURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := (ExecRunner{}).Run(ctx, Command{
		Path:  parallel.tool("pg_restore"),
		Args:  []string{"--no-owner", "--no-password", "--exit-on-error", "--single-transaction", "--dbname=" + address},
		Env:   env,
		Stdin: file, Stdout: io.Discard,
	}); err != nil {
		t.Fatal(err)
	}

	got, want := databaseObjects(t, ctx, parallelURL), databaseObjects(t, ctx, singleURL)
	requireSameObjects(t, got, want)
	// 两边都缺同一张表时上面看不出来，再与导出时的原库核对内容。
	for table, content := range contents {
		if got[table] != content {
			t.Errorf("%s 与原库不同：%q，期望 %q", table, got[table], content)
		}
	}
	t.Logf("比较了 %d 个对象，其中 %d 张表", len(want), len(contents))
}

func TestPostgreSQLBackupRestoreUsesConfirmedArchive(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, session *RestoreSession, archive, other string)
	}{
		{"确认后归档被删除", func(t *testing.T, _ *RestoreSession, archive, _ string) {
			if err := os.Remove(archive); err != nil {
				t.Fatal(err)
			}
		}},
		{"确认后被同名文件替换", func(t *testing.T, _ *RestoreSession, archive, other string) {
			if err := os.Rename(other, archive); err != nil {
				t.Fatal(err)
			}
		}},
		{"文件偏移不在开头", func(t *testing.T, session *RestoreSession, _, _ string) {
			if _, err := session.file.Seek(7, io.SeekStart); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, address := integrationDB(t)
			settings := integrationSettings(t, address)
			ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
			defer cancel()
			at := time.Now().Add(-time.Hour)
			archive, err := NewService(settings, nil, WithClock(func() time.Time { return at })).RunNow(ctx, db, SourceManual)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `UPDATE backup_probe SET title='确认之后的内容' WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			later := at.Add(time.Minute)
			other, err := NewService(settings, nil, WithClock(func() time.Time { return later })).RunNow(ctx, db, SourceManual)
			if err != nil {
				t.Fatal(err)
			}
			db.Close()

			s := NewService(settings, nil)
			session, err := s.PrepareRestore(ctx, archive.Name)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			tc.mutate(t, session, filepath.Join(settings.Directory, archive.Name), filepath.Join(settings.Directory, other.Name))
			if _, err := session.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			restored, err := postgres.Connect(ctx, address)
			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()
			if got := queryStrings(t, ctx, restored, `SELECT title FROM backup_probe ORDER BY id`); !slices.Equal(got, []string{"合成数据", "backup-test"}) {
				t.Fatalf("导入的不是确认时的归档：%q", got)
			}
		})
	}
}

// 归档的目录与迁移记录完好、数据区损坏：能通过确认前的检查，导入到一半才失败。
func TestPostgreSQLWebRestoreCorruptedArchiveRollsBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	path, _ := migratedArchive(t, ctx)
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	// 有的约束第一次重建时会被改写成等价的文本，所以先把归档恢复到新库，再以它为恢复前的状态。
	address := postgrestest.NewDatabase(t, "web_restore_")
	settings := integrationSettings(t, address)
	if err := NewService(settings, nil).restoreArchive(ctx, file); err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `INSERT INTO public.restore_parent(body) VALUES('只在恢复前的库里'); DELETE FROM public.restore_child WHERE id<=5`); err != nil {
		t.Fatal(err)
	}
	before := databaseObjects(t, ctx, address)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 文件开头是目录，其后主要是 restore_parent 的数据。
	for i := range 16 {
		data[len(data)*3/4+i] ^= 0xff
	}
	const corrupted = "roomusic-20261105-120000-manual.dump"
	if err := os.WriteFile(filepath.Join(settings.Directory, corrupted), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(settings, nil).RequestRestore(ctx, db, corrupted, "admin"); err != nil {
		t.Fatalf("损坏的归档没有通过预览，测不到导入中途失败：%v", err)
	}
	db.Close()

	var imports []error
	partial := 0
	startup := NewService(settings, nil, WithRunner(runnerFunc(func(ctx context.Context, c Command) error {
		err := (ExecRunner{}).Run(ctx, c)
		if isImport(c) {
			if imports = append(imports, err); err != nil {
				partial = publicTables(t, ctx, address)
			}
		}
		return err
	})))
	if err := startup.RunPendingRestore(ctx); err != nil {
		t.Fatal(err)
	}
	if len(imports) != 2 || imports[0] == nil || imports[1] != nil || partial == 0 {
		t.Fatalf("应先导入失败并留下部分数据，再导入恢复前备份：%v，残留 %d 个对象", imports, partial)
	}
	state, err := startup.readRestoreState()
	if err != nil || state.Phase != "finished" || state.Result != "rolled_back" || state.Reason == nil || *state.Reason != "restore" {
		t.Fatalf("恢复状态 %+v，%v", state, err)
	}
	requireSameObjects(t, databaseObjects(t, ctx, address), before)
	assertNoPartial(t, settings.Directory)
}

// 网页恢复退回失败后由命令行接手，再次失败时同样不能留下半个库，状态仍要求人工恢复。
func TestPostgreSQLBackupBlockedRecoveryFailureEmptiesDatabase(t *testing.T) {
	db, address := integrationDB(t)
	settings := integrationSettings(t, address)
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	s := NewService(settings, nil)
	safety, err := s.RunNow(ctx, db, SourcePreRestore)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	at := time.Now().UTC()
	state := restoreState{Version: 1, ActorID: "admin", LastRestore: LastRestore{
		Name: "roomusic-20261105-120000-manual.dump", BackupCreatedAt: at, RequestedAt: at, SafetyBackup: &safety.Name,
	}}
	if err := s.finishRestore(&state, "failed", "rollback_failed"); err != nil {
		t.Fatal(err)
	}
	partial := 0
	failing := NewService(settings, nil, WithRunner(runnerFunc(func(ctx context.Context, c Command) error {
		err := (ExecRunner{}).Run(ctx, c)
		if isImport(c) {
			partial = publicTables(t, ctx, address)
			return errors.Join(err, errors.New("测试注入导入失败"))
		}
		return err
	})))
	session, err := failing.PrepareRestore(ctx, safety.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if !session.RecoveringBlocked() {
		t.Fatal("没有进入人工恢复")
	}
	_, err = session.Restore(ctx)
	requireRestoreReason(t, err, "restore")
	if partial == 0 {
		t.Fatal("失败前没有导入数据，测不到清空")
	}
	if left := publicTables(t, ctx, address); left != 0 {
		t.Errorf("导入失败后库里还有 %d 个对象", left)
	}
	// 状态没有解除，下次启动仍要求人工恢复。
	requireRestoreReason(t, s.RunPendingRestore(ctx), "rollback_failed")
}
