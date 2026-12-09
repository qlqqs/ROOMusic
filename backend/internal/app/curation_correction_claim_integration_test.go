package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLCorrectionClaimConcurrency(t *testing.T) {
	t.Run("反序领取与同页投影", func(t *testing.T) {
		f, a, b := correctionClaimPair(t)
		db := f.application.database
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		projection, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		requireCurationOK(t, err)
		defer projection.Rollback()
		requireCurationOK(t, governance.LockCatalogWrites(ctx, projection))
		var pid int
		requireCurationOK(t, projection.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
		// 投影事务自己看到 A 的过期摘要。并行领取仍看到已提交的摘要，旧实现会持有 B 等待 A。
		_, err = projection.ExecContext(ctx, `UPDATE curation_correction_scopes SET source_digest='过期摘要' WHERE directory_key=$1`, a.Key)
		requireCurationOK(t, err)
		ids := []string{a.Releases[0], b.Releases[0]}
		entries, err := catalog.LoadCurationEvidence(ctx, projection, ids)
		requireCurationOK(t, err)

		run := uuid.New()
		var items []curation.FillItem
		var claimErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			items, claimErr = f.writer.ClaimCorrections(ctx, run, []curation.CorrectionClaim{b, a})
		}()
		defer func() {
			_ = projection.Rollback()
			cancel()
			<-done
		}()
		waitForCorrectionClaimBlock(t, ctx, db, pid)
		projectionErr := curation.ProjectCorrectionScopes(ctx, projection, ids, entries)
		if projectionErr == nil {
			projectionErr = projection.Commit()
		} else {
			_ = projection.Rollback()
		}
		<-done
		if projectionErr != nil || claimErr != nil {
			t.Fatalf("投影和领取都应成功，实际投影 %v，领取 %v", projectionErr, claimErr)
		}
		requireCorrectionClaimOrder(t, items, b, a)
		b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_correction_scopes
 WHERE directory_key IN ($1,$2) AND status='in_progress' AND run_id=$3 AND claimed_at IS NOT NULL`, a.Key, b.Key, run)
	})

	t.Run("领取内补投影", func(t *testing.T) {
		f, a, b := correctionClaimPair(t)
		mustExec(t, f.application, `UPDATE tracks SET relative_path=regexp_replace(relative_path, '[^/]+$', '改名.flac')
 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, b.Releases[0])
		run := uuid.New()
		items, err := f.writer.ClaimCorrections(t.Context(), run, []curation.CorrectionClaim{b, a})
		requireCurationOK(t, err)
		requireCorrectionClaimOrder(t, items, a)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
 WHERE directory_key=$1 AND status='in_progress' AND run_id=$2`, a.Key, run)
		ready, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
		requireCurationOK(t, err)
		if len(ready) != 1 || ready[0].Key != b.Key || ready[0].Digest == b.Digest {
			t.Fatalf("B 应以新摘要重新待领，旧摘要 %s，待领范围 %+v", b.Digest, ready)
		}
		items, err = f.writer.ClaimCorrections(t.Context(), run, ready)
		requireCurationOK(t, err)
		requireCorrectionClaimOrder(t, items, ready[0])
	})

	t.Run("同批失败同时归还重做和普通范围", func(t *testing.T) {
		f, a, b := correctionClaimPair(t)
		redoAt := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
		mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='done',redo_requested_at=$2 WHERE directory_key=$1`, b.Key, redoAt)
		// 在批量更新已写入两类范围后注入故障，避免依赖 UPDATE 的行访问顺序。
		mustExec(t, f.application, `CREATE FUNCTION fail_correction_claim_batch() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
   IF EXISTS (SELECT FROM claimed WHERE status='in_progress' AND run_id IS NOT NULL)
      AND EXISTS (SELECT FROM claimed WHERE status='done' AND redo_requested_at IS NOT NULL AND run_id IS NOT NULL) THEN
     RAISE EXCEPTION '批量领取故障' USING ERRCODE='P0001';
   END IF;
   RETURN NULL;
 END $$`)
		mustExec(t, f.application, `CREATE TRIGGER fail_correction_claim_batch AFTER UPDATE ON curation_correction_scopes
 REFERENCING NEW TABLE AS claimed FOR EACH STATEMENT EXECUTE FUNCTION fail_correction_claim_batch()`)
		items, err := f.writer.ClaimCorrections(t.Context(), uuid.New(), []curation.CorrectionClaim{b, a})
		var pgErr *pgconn.PgError
		if len(items) != 0 || !errors.As(err, &pgErr) || pgErr.Code != "P0001" || pgErr.Message != "批量领取故障" {
			t.Fatalf("应返回注入的批量错误且没有领取结果，实际 %+v，%v", items, err)
		}
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
 WHERE directory_key=$1 AND status='done' AND redo_requested_at=$2 AND run_id IS NULL AND claimed_at IS NULL AND attempts=0`, b.Key, redoAt)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
 WHERE directory_key=$1 AND status='waiting' AND redo_requested_at IS NULL AND run_id IS NULL AND claimed_at IS NULL AND attempts=0`, a.Key)
	})
}

func correctionClaimPair(t *testing.T) (*curationFixture, curation.CorrectionClaim, curation.CorrectionClaim) {
	t.Helper()
	f := newCurationFixture(t)
	f.enable(t)
	a, _ := seedCorrectionRelease(t, f.application, f.rootID, "目录一", "合成发行一")
	b, _ := seedCorrectionRelease(t, f.application, f.rootID, "目录二", "合成发行二")
	seedCorrectionClaimTiedCandidates(t, f.application, a, b)
	projectCorrections(t, f.application, a, b)
	claims, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(claims) != 2 || len(claims[0].Releases) != 1 || len(claims[1].Releases) != 1 || claims[0].Key >= claims[1].Key {
		t.Fatalf("应有按范围键排序的两个单发行范围，实际 %+v", claims)
	}
	return f, claims[0], claims[1]
}

func seedCorrectionClaimTiedCandidates(t *testing.T, app *integrationTestApplication, releases ...string) {
	t.Helper()
	mustExec(t, app, `INSERT INTO release_field_decisions(release_id,field_key,selected_source,confidence,action,rule_id,candidates,reason)
 SELECT id,'label','tag','low','uncertain_apply','fixture','["合成厂牌甲","合成厂牌乙"]','tied_candidates' FROM unnest($1::uuid[]) id`, releases)
}

func waitForCorrectionClaimBlock(t *testing.T, ctx context.Context, db *sql.DB, blocker int) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		requireCurationOK(t, db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity
 WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, blocker).Scan(&blocked))
		if blocked {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("领取未进入会话 %d 的锁等待：%v", blocker, ctx.Err())
		case <-ticker.C:
		}
	}
}

func requireCorrectionClaimOrder(t *testing.T, items []curation.FillItem, claims ...curation.CorrectionClaim) {
	t.Helper()
	if len(items) != len(claims) {
		t.Fatalf("领取 %d 项，期望 %d 项", len(items), len(claims))
	}
	for i, item := range items {
		if c := claims[i]; item.ID != c.Key || item.Digest != c.Digest || len(item.Releases) != 1 || item.Releases[0].ID != c.Releases[0] {
			t.Fatalf("第 %d 项应对应 %+v，实际 %+v", i+1, claims[i], item)
		}
	}
}

func TestPostgreSQLCorrectionClaimBatchWithoutCatalogWriteLock(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	db := f.application.database
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	const size = 8
	var releases []string
	tracks := make(map[string]string)
	for i := range size {
		release, track := seedCorrectionRelease(t, f.application, f.rootID, fmt.Sprintf("批量目录%d", i), "扫描标题")
		releases = append(releases, release)
		tracks[release] = track
	}
	seedCorrectionClaimTiedCandidates(t, f.application, releases...)
	projectCorrections(t, f.application, releases...)
	claims, err := f.writer.ReadyCorrections(ctx, time.Now(), nil)
	requireCurationOK(t, err)
	if len(claims) != size {
		t.Fatalf("应有 %d 个待领范围，实际 %d", size, len(claims))
	}

	gate, err := db.BeginTx(ctx, nil)
	requireCurationOK(t, err)
	defer gate.Rollback()
	requireCurationOK(t, governance.LockCatalogWrites(ctx, gate))
	row, err := db.BeginTx(ctx, nil)
	requireCurationOK(t, err)
	defer row.Rollback()
	var key string
	requireCurationOK(t, row.QueryRowContext(ctx, `SELECT directory_key FROM curation_correction_scopes WHERE directory_key=$1 FOR UPDATE`, claims[0].Key).Scan(&key))
	type claimResult struct {
		run   string
		items []curation.FillItem
		err   error
	}
	results := make(chan claimResult, 2)
	for range 2 {
		go func() {
			run := uuid.New()
			items, err := f.writer.ClaimCorrections(ctx, run, claims)
			results <- claimResult{run, items, err}
		}()
	}
	// 两个领取者均进入批量写入后才释放测试持有的范围行锁，目录锁继续持有。
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting int
		requireCurationOK(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity
 WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'UPDATE curation_correction_scopes s SET%'`).Scan(&waiting))
		if waiting == 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("两个领取者未同时进入批量写入，最近等待数量 %d", waiting)
		case <-ticker.C:
		}
	}
	requireCurationOK(t, row.Rollback())
	var claimed claimResult
	for range 2 {
		select {
		case result := <-results:
			requireCurationOK(t, result.err)
			if len(result.items) > 0 {
				if len(claimed.items) > 0 {
					t.Fatalf("两个领取者均拿到同一批范围，分别为 %d、%d 项", len(claimed.items), len(result.items))
				}
				claimed = result
			}
		case <-ctx.Done():
			t.Fatal("持有目录写锁时领取未完成")
		}
	}
	requireCorrectionClaimOrder(t, claimed.items, claims...)
	requireCurationOK(t, gate.Rollback())

	stale := claimed.items[0]
	mustExec(t, f.application, `UPDATE tracks SET relative_path=regexp_replace(relative_path,'[^/]+$','新扫描文件.flac') WHERE id=$1`, tracks[stale.Releases[0].ID])
	batch := f.batch(t, "model")
	for _, item := range claimed.items {
		completeCorrection(t, f, claimed.run, batch, item, correctionPathAlbum(item.Releases[0]))
	}
	b3RequireCount(t, f.application, size-1, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND operation_id IS NOT NULL AND run_id IS NULL`)
	b3RequireCount(t, f.application, size-1, `SELECT count(*) FROM curation_correction_values WHERE field='album'`)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1`, stale.Releases[0].ID)
	ready, err := f.writer.ReadyCorrections(ctx, time.Now(), nil)
	requireCurationOK(t, err)
	if len(ready) != 1 || ready[0].Key != stale.ID || ready[0].Digest == stale.Digest {
		t.Fatalf("只应以新摘要重排修改过的范围，实际 %+v", ready)
	}
}
