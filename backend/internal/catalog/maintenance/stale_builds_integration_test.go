package maintenance

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

const (
	// 编号一小一大，旧构建排在当前构建（随机编号）前后都要能找到。
	staleBuildLow  = "00000000-0000-4000-8000-000000000001"
	staleBuildHigh = "ffffffff-ffff-4fff-8fff-fffffffffff1"

	staleWorkRows  = `SELECT count(*) FROM catalog_projection_work WHERE build_id NOT IN (SELECT build_id FROM catalog_projection_state)`
	stalePhaseRows = `SELECT count(*) FROM catalog_projection_phases WHERE build_id NOT IN (SELECT build_id FROM catalog_projection_state)`
)

func (f *fixture) staleBuild(id, phase, kind string, rows int) {
	f.t.Helper()
	f.exec(`INSERT INTO catalog_projection_phases(build_id,phase,subject_kind,total) VALUES($1::uuid,$2,$3,$4)`, id, phase, kind, rows)
	f.exec(`INSERT INTO catalog_projection_work(build_id,phase,subject_kind,subject_id,completed)
 SELECT $1::uuid,$2,$3,gen_random_uuid(),n%3<>0 FROM generate_series(1,$4::integer) n`, id, phase, kind, rows)
}

// 两个旧构建：跨三批的阶段、恰好一整批的阶段、没有工作行的阶段。
func (f *fixture) staleBuilds() (rows int64) {
	f.t.Helper()
	f.staleBuild(staleBuildLow, "releases", "release", 3)
	f.staleBuild(staleBuildLow, "tracks", "track", 2*staleWorkBatchLimit+1)
	f.staleBuild(staleBuildHigh, "artist_profiles", "artist", 0)
	f.staleBuild(staleBuildHigh, "artist_releases", "release", staleWorkBatchLimit)
	f.staleBuild(staleBuildHigh, "tracks", "track", staleWorkBatchLimit+1)
	return f.count(staleWorkRows)
}

// currentBuildDigest 覆盖当前构建的全部工作行、阶段行与能力状态。
func (f *fixture) currentBuildDigest() string {
	f.t.Helper()
	var digest string
	if err := f.db.QueryRowContext(f.ctx, `SELECT concat_ws('/',
  (SELECT count(*)||':'||md5(string_agg(w::text,',' ORDER BY w::text)) FROM catalog_projection_work w JOIN catalog_projection_state s USING(build_id)),
  (SELECT count(*)||':'||md5(string_agg(p::text,',' ORDER BY p::text)) FROM catalog_projection_phases p JOIN catalog_projection_state s USING(build_id)),
  (SELECT count(*)||':'||md5(string_agg(s::text,',' ORDER BY s::text)) FROM catalog_projection_state s))`).Scan(&digest); err != nil {
		f.t.Fatal(err)
	}
	return digest
}

func TestPostgreSQLStaleProjectionBuildsPurgedInBatches(t *testing.T) {
	f := newFixture(t, 5)
	f.run()
	before := f.currentBuildDigest()
	if f.count(`SELECT count(*) FROM catalog_projection_work`) == 0 || f.count(`SELECT count(*) FROM catalog_projection_phases`) == 0 {
		t.Fatal("当前构建没有工作行或阶段行，用例失去对照")
	}
	stale := f.staleBuilds()
	// 按语句记录删除行数与所在事务，核对每个事务只删一批。
	f.exec(`CREATE TABLE stale_delete_log(transaction_id xid8,deleted bigint)`)
	f.exec(`CREATE FUNCTION log_stale_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO stale_delete_log SELECT pg_current_xact_id(),count(*) FROM removed; RETURN NULL; END $$`)
	f.exec(`CREATE TRIGGER log_stale_delete AFTER DELETE ON catalog_projection_work
 REFERENCING OLD TABLE AS removed FOR EACH STATEMENT EXECUTE FUNCTION log_stale_delete()`)

	// 第一批提交后中断，重启的维护要接着删完。
	conn := f.lease()
	phase, err := nextStalePhase(f.ctx, conn)
	if err == nil {
		phase = stalePhase{BuildID: phase.BuildID, Phase: "tracks", Kind: "track"}
		_, _, err = deleteStaleWork(f.ctx, conn, phase, "00000000-0000-0000-0000-000000000000")
	}
	releaseLease(conn, f.leaseKey)
	if err != nil {
		t.Fatal(err)
	}
	if left := f.count(staleWorkRows); left != stale-staleWorkBatchLimit {
		t.Fatalf("第一批之后剩 %d 行，预期 %d 行", left, stale-staleWorkBatchLimit)
	}

	f.run()
	if work, phases := f.count(staleWorkRows), f.count(stalePhaseRows); work != 0 || phases != 0 {
		t.Fatalf("旧构建剩余工作行 %d、阶段行 %d", work, phases)
	}
	if after := f.currentBuildDigest(); after != before {
		t.Fatalf("清理改变了当前构建：%s，清理前 %s", after, before)
	}
	if largest := f.count(`SELECT max(total) FROM (SELECT sum(deleted) AS total FROM stale_delete_log GROUP BY transaction_id) t`); largest != staleWorkBatchLimit {
		t.Fatalf("单个事务最多删了 %d 行，预期 %d 行", largest, staleWorkBatchLimit)
	}
	if deleted := f.count(`SELECT sum(deleted) FROM stale_delete_log`); deleted != stale {
		t.Fatalf("共删除 %d 行，预期 %d 行", deleted, stale)
	}
}

func TestPostgreSQLStaleProjectionPurgeWithoutStaleBuildsSkipsWorkTable(t *testing.T) {
	f := newFixture(t, 2)
	f.run()
	before := f.currentBuildDigest()
	// 独占锁挡住对工作表的任何读写：清理若读它，会等到超时而失败。
	holder, err := f.db.BeginTx(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if _, err = holder.ExecContext(f.ctx, `LOCK TABLE catalog_projection_work IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	if err = Run(ctx, f.db, slog.New(slog.NewTextHandler(io.Discard, nil)), artistTestOptions()); err != nil {
		t.Fatalf("没有旧构建时的清理：%v", err)
	}
	if err = holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	if after := f.currentBuildDigest(); after != before {
		t.Fatalf("没有旧构建时改变了当前构建：%s，之前 %s", after, before)
	}
}

func TestPostgreSQLStaleProjectionPurgeWaitsForBothProjections(t *testing.T) {
	f := newFixture(t, 2)
	f.staleBuild(staleBuildLow, "tracks", "track", 5)
	// 缺少发布回调时搜索已发布、艺人没有发布，投影构建还没空闲。
	if err := Run(f.ctx, f.db, slog.New(slog.NewTextHandler(io.Discard, nil))); !errors.Is(err, ErrArtistResolutionRefreshRequired) {
		t.Fatalf("预期缺少回调的装配错误，实际 %v", err)
	}
	if !f.state().Ready() || f.artistState().Ready() {
		t.Fatal("预期搜索已发布、艺人未发布")
	}
	if work, phases := f.count(staleWorkRows), f.count(stalePhaseRows); work != 5 || phases != 1 {
		t.Fatalf("艺人投影未发布就清理了旧构建：工作行 %d、阶段行 %d", work, phases)
	}
	f.run()
	if work, phases := f.count(staleWorkRows), f.count(stalePhaseRows); work != 0 || phases != 0 {
		t.Fatalf("两个投影发布后旧构建剩余工作行 %d、阶段行 %d", work, phases)
	}
}
