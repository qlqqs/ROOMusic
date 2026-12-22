package library

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"
)

const (
	scanInterruptRetry   = time.Second
	scanInterruptTimeout = 2 * time.Second
)

// interruptibleScanExecutor 让整理阶段的长语句能被扫描取消和停机中断。语句仍以不可取消的上下文发给驱动，
// 驱动不会关闭持有协调锁的 holder 连接；取消时从连接池另取连接对 holder 后端发服务端取消，连接保持可用。
// 只有生产扫描固定的 holder 连接才有确定的后端 pid，所以只由 runScan 构造。
type interruptibleScanExecutor struct {
	holder     uncancelableScanExecutor
	control    *sql.DB
	logger     *slog.Logger
	scanID     string
	backendPID int32
}

func (executor interruptibleScanExecutor) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var result sql.Result
	err := executor.interruptOnCancel(ctx, func() (err error) {
		result, err = executor.holder.ExecContext(ctx, query, args...)
		return err
	})
	return result, err
}

func (executor interruptibleScanExecutor) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var rows *sql.Rows
	err := executor.interruptOnCancel(ctx, func() (err error) {
		rows, err = executor.holder.QueryContext(ctx, query, args...)
		return err
	})
	return rows, err
}

// QueryRowContext 无法替换 *sql.Row 中的错误，也无法不执行语句就返回一行；调用方按 ctx.Err() 判断是否因取消中断。
func (executor interruptibleScanExecutor) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	var row *sql.Row
	_ = executor.interruptOnCancel(ctx, func() error {
		row = executor.holder.QueryRowContext(ctx, query, args...)
		return nil
	})
	return row
}

func (executor interruptibleScanExecutor) interruptOnCancel(ctx context.Context, statement func() error) error {
	finished := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-finished:
			return
		case <-ctx.Done():
		}
		// 信号在语句开始前到达时空闲后端会忽略它，所以重发直到语句返回。
		ticker := time.NewTicker(scanInterruptRetry)
		defer ticker.Stop()
		warned := false
		for {
			if err := executor.cancelBackend(); err != nil && !warned {
				warned = true
				executor.logger.Warn("扫描整理语句中断失败", "event", "library.scan.interrupt_failed", "module", "library", "scan_run_id", executor.scanID, "error", err)
			}
			select {
			case <-finished:
				return
			case <-ticker.C:
			}
		}
	}()
	err := statement()
	close(finished)
	// 协程退出后才交回 holder，迟到的取消信号不会打断下一条语句。
	<-exited
	var failure interface{ SQLState() string }
	if ctx.Err() != nil && errors.As(err, &failure) && failure.SQLState() == "57014" {
		return ctx.Err()
	}
	return err
}

func (executor interruptibleScanExecutor) cancelBackend() error {
	ctx, cancel := context.WithTimeout(context.Background(), scanInterruptTimeout)
	defer cancel()
	var signaled bool
	if err := executor.control.QueryRowContext(ctx, `SELECT pg_cancel_backend($1)`, executor.backendPID).Scan(&signaled); err != nil {
		return err
	}
	if !signaled {
		return errors.New("scan holder backend was not signaled")
	}
	return nil
}
