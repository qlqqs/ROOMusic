package personal

import (
	"context"
	"testing"
)

func TestPostgreSQLServiceReadTransactionJITLifecycle(t *testing.T) {
	f := newPersonalFixture(t)
	f.database.SetMaxOpenConns(1)
	f.database.SetMaxIdleConns(1)
	ctx := context.Background()
	var baseline string
	var pid int
	if err := f.database.QueryRowContext(ctx, `SELECT current_setting('jit'),pg_backend_pid()`).Scan(&baseline, &pid); err != nil {
		t.Fatal(err)
	}
	for _, commit := range []bool{true, false} {
		tx, err := f.service.readTx(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var inside, readOnly, isolation string
		if err := tx.QueryRowContext(ctx, `SELECT current_setting('jit'),current_setting('transaction_read_only'),current_setting('transaction_isolation')`).Scan(&inside, &readOnly, &isolation); err != nil || inside != "off" || readOnly != "on" || isolation != "repeatable read" {
			t.Fatalf("read transaction settings jit=%q read_only=%q isolation=%q err=%v", inside, readOnly, isolation, err)
		}
		if commit {
			err = tx.Commit()
		} else {
			err = tx.Rollback()
		}
		if err != nil {
			t.Fatal(err)
		}
		var after string
		var afterPID int
		if err := f.database.QueryRowContext(ctx, `SELECT current_setting('jit'),pg_backend_pid()`).Scan(&after, &afterPID); err != nil || after != baseline || afterPID != pid {
			t.Fatalf("connection default changed after commit=%v: value=%q baseline=%q pid=%d initial=%d err=%v", commit, after, baseline, afterPID, pid, err)
		}
	}
}
