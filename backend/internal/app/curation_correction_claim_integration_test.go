package app

import (
	"context"
	"database/sql"
	"errors"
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

	t.Run("第二项失败归还先领的重做范围", func(t *testing.T) {
		f, a, b := correctionClaimPair(t)
		redoAt := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
		mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='done',redo_requested_at=$2 WHERE directory_key=$1`, b.Key, redoAt)
		// 只有同一轮已经领取重做范围后，才在后续普通范围写入时触发故障。
		mustExec(t, f.application, `CREATE FUNCTION fail_second_correction_claim() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
   IF OLD.status='waiting' AND NEW.status='in_progress' AND EXISTS (
     SELECT FROM curation_correction_scopes WHERE run_id=NEW.run_id AND redo_requested_at IS NOT NULL
   ) THEN
     RAISE EXCEPTION '第二项领取故障' USING ERRCODE='P0001';
   END IF;
   RETURN NEW;
 END $$`)
		mustExec(t, f.application, `CREATE TRIGGER fail_second_correction_claim BEFORE UPDATE ON curation_correction_scopes
 FOR EACH ROW EXECUTE FUNCTION fail_second_correction_claim()`)
		items, err := f.writer.ClaimCorrections(t.Context(), uuid.New(), []curation.CorrectionClaim{b, a})
		var pgErr *pgconn.PgError
		if len(items) != 0 || !errors.As(err, &pgErr) || pgErr.Code != "P0001" || pgErr.Message != "第二项领取故障" {
			t.Fatalf("应返回注入的第二项错误且没有领取结果，实际 %+v，%v", items, err)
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
	projectCorrections(t, f.application, a, b)
	claims, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(claims) != 2 || len(claims[0].Releases) != 1 || len(claims[1].Releases) != 1 || claims[0].Key >= claims[1].Key {
		t.Fatalf("应有按范围键排序的两个单发行范围，实际 %+v", claims)
	}
	return f, claims[0], claims[1]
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
