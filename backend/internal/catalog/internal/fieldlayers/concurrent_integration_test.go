package fieldlayers

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLFieldLayersConcurrentRefresh(t *testing.T) {
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "field_refresh_concurrent_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	release, group := uuid.New(), uuid.New()
	if _, err := db.ExecContext(t.Context(), `INSERT INTO release_groups(id) VALUES($1)`, group); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO releases(id,group_id,title,artist,edition)
		VALUES($1,$2,'合成专辑','合成艺人','扫描版本')`, release, group); err != nil {
		t.Fatal(err)
	}
	countRows := func() int {
		t.Helper()
		var count int
		if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1`, release).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}

	baseline, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer baseline.Rollback()
	if err := RefreshReleases(t.Context(), baseline, []string{release}); err != nil {
		t.Fatal(err)
	}
	if err := baseline.Commit(); err != nil {
		t.Fatal(err)
	}
	want := countRows()
	if want == 0 {
		t.Fatal("单次重算未写入取值行")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	first, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback()
	var firstPID int
	if err := first.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&firstPID); err != nil {
		t.Fatal(err)
	}
	if err := RefreshReleases(ctx, first, []string{release}); err != nil {
		t.Fatalf("第一个事务重算失败：%v", err)
	}

	// 直接探测发行行锁，避免先前已有的目录写锁让回归用例在缺失行锁时仍通过。
	probe, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Rollback()
	if _, err := probe.ExecContext(ctx, `SELECT id FROM releases WHERE id=$1 FOR KEY SHARE NOWAIT`, release); err != nil {
		t.Fatalf("重算持有的行锁应允许外键引用：%v", err)
	}
	_, err = probe.ExecContext(ctx, `SELECT id FROM releases WHERE id=$1 FOR NO KEY UPDATE NOWAIT`, release)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Errorf("重算应持有冲突的发行行锁直到提交，探测错误 %v", err)
	}
	if err := probe.Rollback(); err != nil {
		t.Fatal(err)
	}

	second, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Rollback()
	var secondPID int
	if err := second.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&secondPID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		if err := RefreshReleases(ctx, second, []string{release}); err != nil {
			done <- err
			return
		}
		done <- second.Commit()
	}()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := db.QueryRowContext(ctx, `SELECT $1::integer=ANY(pg_blocking_pids($2))`, firstPID, secondPID).Scan(&blocked); err != nil {
			t.Fatalf("检查第二个事务等待状态：%v", err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("第一个事务提交前，第二次重算已结束：%v", err)
		case <-ctx.Done():
			t.Fatalf("等待第二个事务进入重算锁：%v", ctx.Err())
		case <-ticker.C:
		}
	}
	if err := first.Commit(); err != nil {
		t.Fatalf("第一个事务提交失败：%v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("第二个事务重算或提交失败：%v", err)
		}
	case <-ctx.Done():
		t.Fatalf("第二个事务未结束：%v", ctx.Err())
	}
	if got := countRows(); got != want {
		t.Errorf("并发重算后有 %d 行，单次重算有 %d 行", got, want)
	}
}

func TestPostgreSQLFieldLayersRepeatableReadStaleSnapshot(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "field_refresh_stale_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	release, group := uuid.New(), uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO release_groups(id) VALUES($1)`, group); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO releases(id,group_id,title,artist,edition)
		VALUES($1,$2,'合成专辑','合成艺人','扫描版本')`, release, group); err != nil {
		t.Fatal(err)
	}

	first, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback()
	// 在首次取值重算提交前固定快照，此时发行已入库，取值表仍为空。
	const countSQL = `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1`
	var initial int
	if err := first.QueryRowContext(ctx, countSQL, release).Scan(&initial); err != nil {
		t.Fatal(err)
	}
	if initial != 0 {
		t.Fatalf("首次重算前应没有取值行，实际 %d 行", initial)
	}

	second, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Rollback()
	if err := RefreshReleases(ctx, second, []string{release}); err != nil {
		t.Fatalf("第二个事务重算失败：%v", err)
	}
	if err := second.Commit(); err != nil {
		t.Fatal(err)
	}

	var want int
	if err := db.QueryRowContext(ctx, countSQL, release).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if want == 0 {
		t.Fatal("第二个事务提交后没有取值行")
	}

	err = RefreshReleases(ctx, first, []string{release})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.SQLState() != "40001" {
		t.Errorf("旧快照重算应返回 SQLSTATE 40001，实际 %v", err)
	}
	if err := first.Rollback(); err != nil {
		t.Fatal(err)
	}

	var got int
	if err := db.QueryRowContext(ctx, countSQL, release).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("旧快照事务回滚后有 %d 行，单次重算有 %d 行", got, want)
	}
}
