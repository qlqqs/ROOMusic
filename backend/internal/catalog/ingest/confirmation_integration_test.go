package ingest

import (
	"testing"
	"time"
)

func TestPostgreSQLConfirmationClaimCanRetryAfterInterruption(t *testing.T) {
	db := feedbackDB(t)
	root := feedbackRoot(t, db)
	release, medium := scanLockMedium(t, db, root, "Interrupted")
	feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_size,observed_at)
		VALUES(gen_random_uuid(),$1,1,'Track','Artist',$2,'Album/01.flac',100,now())`, medium, root)
	feedbackExec(t, db, `UPDATE releases SET curation_confirmed=false,curation_changed_at=now()-interval '2 minutes' WHERE id=$1`, release)

	claim := func(wantCount int, wantDelay time.Duration) {
		t.Helper()
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		pending, err := DueConfirmations(t.Context(), tx)
		if err != nil || len(pending) != 1 || pending[0].ReleaseID != release {
			t.Fatalf("期待领取发行 %s，实际 %v，错误 %v", release, pending, err)
		}
		claimed, err := ClaimConfirmation(t.Context(), tx, pending[0])
		if err != nil || !claimed {
			t.Fatalf("领取确认窗口 = %t，错误 %v", claimed, err)
		}
		var count int
		var retryAt, claimedAt time.Time
		err = tx.QueryRowContext(t.Context(), `SELECT curation_confirm_failures,curation_retry_at,now() FROM releases WHERE id=$1`, release).
			Scan(&count, &retryAt, &claimedAt)
		if err != nil {
			t.Fatal(err)
		}
		if delay := retryAt.Sub(claimedAt); count != wantCount || delay != wantDelay {
			t.Fatalf("领取事务中的次数和间隔为 %d、%v，期望 %d、%v", count, delay, wantCount, wantDelay)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	// 只提交领取事务，模拟进程在启动扫描前中断。
	claim(1, 15*time.Minute)
	if due, err := HasDueConfirmation(t.Context(), db); err != nil || due {
		t.Fatalf("退避到期前可领取 = %t，错误 %v", due, err)
	}
	feedbackExec(t, db, `UPDATE releases SET curation_retry_at=now()-interval '1 minute' WHERE id=$1`, release)
	if due, err := HasDueConfirmation(t.Context(), db); err != nil || !due {
		t.Fatalf("退避到期后可领取 = %t，错误 %v", due, err)
	}
	claim(2, 30*time.Minute)

	// 成员窗口变化后，新窗口可直接领取，旧窗口未到期的退避不再约束它。
	feedbackExec(t, db, `UPDATE releases SET curation_changed_at=now()-interval '90 seconds' WHERE id=$1`, release)
	claim(1, 15*time.Minute)
}
