package backup

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitConnectionsReportsConnectionsAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// 真实拨号自己拿期限与当前时间比较，到期时 ctx.Err() 可能还没有置位。
		check := func(ctx context.Context) error {
			if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
				return &RestoreError{Reason: "connect"}
			}
			return &RestoreError{Reason: "connections", Connections: 2}
		}
		// 同一时刻到期的计时器谁先被处理是随机的，单次通过说明不了问题。
		for range 200 {
			start := time.Now()
			err := waitConnections(t.Context(), true, check)
			requireRestoreReason(t, err, "connections")
			var restoreErr *RestoreError
			errors.As(err, &restoreErr)
			if restoreErr.Connections != 2 {
				t.Fatalf("连接数 = %d，期望 2", restoreErr.Connections)
			}
			if elapsed := time.Since(start); elapsed < 30*time.Second {
				t.Fatalf("只等待了 %s，期望不短于 30 秒", elapsed)
			}
		}
	})
}

func TestWaitConnectionsReturnsOnceOthersDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const disconnectAfter = 7 * time.Second
		start := time.Now()
		err := waitConnections(t.Context(), true, func(context.Context) error {
			if time.Since(start) < disconnectAfter {
				return &RestoreError{Reason: "connections", Connections: 1}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("其他连接断开后返回 %v，期望成功", err)
		}
		if elapsed := time.Since(start); elapsed != disconnectAfter {
			t.Fatalf("等待了 %s，期望 %s", elapsed, disconnectAfter)
		}
	})
}

func TestWaitConnectionsBoundsUnresponsiveDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		err := waitConnections(t.Context(), true, func(ctx context.Context) error {
			<-ctx.Done()
			return &RestoreError{Reason: "connect"}
		})
		requireRestoreReason(t, err, "connect")
		if elapsed := time.Since(start); elapsed > 40*time.Second {
			t.Fatalf("等待了 %s，期望不超过 40 秒", elapsed)
		}
	})
}
