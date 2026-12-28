package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLReadBackgroundMigrationRollback(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	const target = 179
	if findMigrationByVersion(t, target).Name != "0179_read_background.sql" {
		t.Fatal("0179 不是读取路径迁移")
	}
	db := openMigrationTestDatabase(t)
	before, after := migrationPrefix(available, target-1), migrationPrefix(available, target)
	rollbackApply(t, db, before)
	rollbackExec(t, db, `INSERT INTO library_roots(id,path) VALUES('d1790000-0000-4000-8000-000000000001','/synthetic/read-background')`)

	checkVersions := func() {
		t.Helper()
		ctx := t.Context()
		type revisions struct{ catalog, indexes, sonic, merge, inbox int64 }
		read := func(q interface {
			QueryRowContext(context.Context, string, ...any) *sql.Row
		}) revisions {
			t.Helper()
			var v revisions
			if err := q.QueryRowContext(ctx, `SELECT catalog,indexes,sonic,merge_inputs,inbox FROM catalog_read_versions WHERE id`).
				Scan(&v.catalog, &v.indexes, &v.sonic, &v.merge, &v.inbox); err != nil {
				t.Fatal(err)
			}
			return v
		}
		start := read(db)
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		for _, statement := range []string{
			`UPDATE library_roots SET revision=revision+1`,
			`UPDATE library_roots SET revision=revision+1`,
			`INSERT INTO release_groups(id) VALUES(gen_random_uuid())`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
		if got := read(db); got != start {
			t.Fatalf("未提交事务提前发布版本：%+v，初始 %+v", got, start)
		}
		var queued int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM catalog_read_changes`).Scan(&queued); err != nil || queued != 2 {
			t.Fatalf("两类输入应各排一次，实际 %d，错误 %v", queued, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		committed := read(db)
		if committed.sonic <= start.sonic || committed.catalog <= start.catalog ||
			committed.indexes != start.indexes || committed.merge != start.merge || committed.inbox != start.inbox {
			t.Fatalf("提交前后版本不符：%+v → %+v", start, committed)
		}

		tx, err = db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `DELETE FROM library_roots`); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		rollbackExec(t, db, `UPDATE library_roots SET revision=revision+1 WHERE false`)
		if got := read(db); got != committed {
			t.Fatalf("回滚或零行写入改变版本：%+v → %+v", committed, got)
		}
	}
	beforeSchema := rollbackSnapshot(t, db)
	rollbackApply(t, db, after)
	upgradedSchema := rollbackSnapshot(t, db)
	checkVersions()
	// 还原版本探针写入的业务数据，再比较迁移自身的往返结果。
	rollbackExec(t, db, `UPDATE library_roots SET revision=revision-2; DELETE FROM release_groups`)
	rollbackApply(t, db, before)
	if diff := postgrestest.Diff(beforeSchema, rollbackSnapshot(t, db)); len(diff) > 0 {
		t.Fatalf("降级结构差异：%v", diff)
	}
	var clean bool
	if err := db.QueryRowContext(t.Context(), `SELECT to_regclass('catalog_read_versions') IS NULL
 AND to_regclass('catalog_read_changes') IS NULL AND to_regclass('curation_merge_patrol') IS NULL
 AND NOT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='library_roots'::regclass AND tgname='catalog_read_update')
 AND (SELECT count(*) FROM library_roots)=1`).Scan(&clean); err != nil || !clean {
		t.Fatalf("降级后的派生结构或旧目录数据不符：%t，%v", clean, err)
	}
	rollbackApply(t, db, after)
	if diff := postgrestest.Diff(upgradedSchema, rollbackSnapshot(t, db)); len(diff) > 0 {
		t.Fatalf("再升级结构差异：%v", diff)
	}
	checkVersions()

	// 两个 RR 写事务先取得相同读取版本，随后按与启动相反的顺序提交。
	ctx := t.Context()
	readCatalog := func(tx *sql.Tx) int64 {
		t.Helper()
		var version int64
		if err := tx.QueryRowContext(ctx, `SELECT catalog FROM catalog_read_versions WHERE id`).Scan(&version); err != nil {
			t.Fatal(err)
		}
		return version
	}
	var txs []*sql.Tx
	for i := 0; i < 2; i++ {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		txs = append(txs, tx)
	}
	start := readCatalog(txs[0])
	if other := readCatalog(txs[1]); other != start {
		t.Fatalf("两个写入快照初始版本 %d 和 %d", start, other)
	}
	for _, tx := range txs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO release_groups(id) VALUES(gen_random_uuid())`); err != nil {
			t.Fatal(err)
		}
	}
	committed := start
	for i := 1; i >= 0; i-- {
		if readCatalog(txs[i]) != start {
			t.Fatal("写事务的 RR 快照提前看到另一事务发布的版本")
		}
		if err := txs[i].Commit(); err != nil {
			t.Fatalf("提交第 %d 个同域写入：%v", i+1, err)
		}
		var newest int64
		if err := db.QueryRowContext(ctx, `SELECT catalog FROM catalog_read_versions WHERE id`).Scan(&newest); err != nil || newest <= committed {
			t.Fatalf("第 %d 个写入提交后的版本 %d，提交前 %d，错误 %v", i+1, newest, committed, err)
		}
		committed = newest
	}
}

func TestPostgreSQLReadBackgroundConnectionPool(t *testing.T) {
	url := postgrestest.NewSchema(t, "roomusic_read_pool_")
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	pool, err := Connect(t.Context(), url)
	slog.SetDefault(old)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var config struct {
		MaxOpen  int    `json:"max_open"`
		MaxIdle  int    `json:"max_idle"`
		IdleTime int64  `json:"idle_time"`
		Lifetime int64  `json:"lifetime"`
		ExecMode string `json:"exec_mode"`
	}
	if err := json.Unmarshal(log.Bytes(), &config); err != nil || config.MaxOpen != 32 || config.MaxIdle != 32 ||
		time.Duration(config.IdleTime) != 5*time.Minute || time.Duration(config.Lifetime) != 30*time.Minute || config.ExecMode != pgx.QueryExecModeDescribeExec.String() {
		t.Fatalf("连接池启动参数不符：%s，%v", log.String(), err)
	}
	if got := pool.Stats().MaxOpenConnections; got != 32 {
		t.Fatalf("最大连接数 %d，期望 32", got)
	}
	var connections []*sql.Conn
	for i := 0; i < 10; i++ {
		conn, err := pool.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		connections = append(connections, conn)
	}
	if err := connections[0].Raw(func(driver any) error {
		mode := driver.(*stdlib.Conn).Conn().Config().DefaultQueryExecMode
		if mode != pgx.QueryExecModeDescribeExec {
			t.Errorf("实际 pgx 执行模式 %v", mode)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, conn := range connections {
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if stats := pool.Stats(); stats.Idle != 10 || stats.MaxIdleClosed != 0 {
		t.Fatalf("归还十条连接后的池状态 %+v", stats)
	}
}
