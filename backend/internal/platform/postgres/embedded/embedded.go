package embedded

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

func Run(ctx context.Context, logger *slog.Logger, run func(context.Context) int) (int, error) {
	settings, err := config.LoadEmbeddedPostgres()
	if err != nil {
		return 1, err
	}
	lock, err := lockDataRoot(settings.DataRoot)
	if err != nil {
		if errors.Is(err, errDatabaseInUse) && localDatabaseAvailable(ctx) {
			return run(ctx), nil
		}
		return 1, err
	}
	defer lock.Close()
	directory, fresh, err := prepareDataDirectory(settings.DataRoot, settings.PasswordFile)
	if err != nil {
		return 1, err
	}
	address, err := config.DatabaseURL()
	if err != nil {
		return 1, err
	}
	connection, err := pgx.ParseConfig(address)
	if err != nil {
		return 1, errors.New("无法读取内置数据库连接配置")
	}
	connection.Database = "postgres"
	credential, err := databaseUser()
	if err != nil {
		return 1, err
	}
	if err := privateDirectory(config.EmbeddedSocketDirectory, credential); err != nil {
		return 1, fmt.Errorf("无法创建数据库套接字目录：%w", err)
	}
	logger = logger.With("module", "postgres")
	output := &processLog{logger: logger, password: connection.Password}
	if fresh {
		staging := directory + ".init"
		if err := os.RemoveAll(staging); err != nil {
			return 1, fmt.Errorf("无法清理数据库初始化目录：%w", err)
		}
		if err := initialize(ctx, settings, staging, credential, output); err != nil {
			if ctx.Err() != nil {
				return 1, ctx.Err()
			}
			return 1, err
		}
		if err := os.Rename(staging, directory); err != nil {
			return 1, fmt.Errorf("无法将初始化完成的数据库移入正式目录：%w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return 1, err
	}
	command := postgresCommand(settings, directory, credential, output)
	if err := command.Start(); err != nil {
		return 1, fmt.Errorf("无法启动内置数据库：%w", err)
	}
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	exit := make(chan error, 1)
	go func() {
		err := command.Wait()
		output.flush()
		exit <- err
		cancel()
	}()
	code := 1
	err = waitReady(lifetime, connection, logger)
	if err == nil {
		logger.Info("内置数据库已就绪", "event", "platform.embedded_db.ready")
		code = run(lifetime)
	}
	if signalErr := command.Process.Signal(syscall.SIGINT); signalErr != nil {
		if errors.Is(signalErr, os.ErrProcessDone) {
			return 1, errors.Join(errors.New("内置数据库意外退出"), <-exit)
		}
		return 1, fmt.Errorf("无法停止内置数据库：%w", signalErr)
	}
	if waitErr := <-exit; waitErr != nil {
		return 1, fmt.Errorf("内置数据库退出失败：%w", waitErr)
	}
	return code, err
}

func localDatabaseAvailable(ctx context.Context) bool {
	address, err := config.DatabaseURL()
	if err != nil {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	connection, err := pgx.Connect(probe, address)
	if err != nil {
		return false
	}
	connection.Close(probe)
	return true
}

func waitReady(ctx context.Context, settings *pgx.ConnConfig, logger *slog.Logger) error {
	started := time.Now()
	nextLog := started.Add(30 * time.Second)
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		connection, err := pgx.ConnectConfig(probe, settings)
		cancel()
		if err == nil {
			defer connection.Close(ctx)
			return ensureDatabase(ctx, connection)
		}
		var serverErr *pgconn.PgError
		if errors.As(err, &serverErr) && serverErr.Code != "57P03" {
			return fmt.Errorf("内置数据库拒绝连接（%s）", serverErr.Code)
		}
		if now := time.Now(); !now.Before(nextLog) {
			logger.Info("等待内置数据库接受连接", "event", "platform.embedded_db.waiting", "waited_seconds", int(now.Sub(started).Seconds()))
			nextLog = nextLog.Add(30 * time.Second)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

func ensureDatabase(ctx context.Context, connection *pgx.Conn) error {
	var exists bool
	if err := connection.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = 'roomusic')").Scan(&exists); err != nil {
		return errors.New("无法检查 roomusic 数据库")
	}
	if !exists {
		if _, err := connection.Exec(ctx, "CREATE DATABASE roomusic"); err != nil {
			return errors.New("无法创建 roomusic 数据库")
		}
	}
	return nil
}
