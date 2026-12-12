package embedded

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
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
	if err := checkStartupUser(settings.DataRoot); err != nil {
		return 1, err
	}
	directory, fresh, err := prepareDataDirectory(settings.DataRoot, settings.PasswordFile)
	if err != nil {
		return 1, err
	}
	server, err := newServer(settings, logger)
	if err != nil {
		return 1, err
	}
	if fresh {
		if err := server.create(ctx, directory, nil); err != nil {
			return 1, err
		}
	}
	code := 1
	err = server.run(ctx, directory, false, func(lifetime context.Context, _ string) error {
		code = run(lifetime)
		return nil
	})
	if err != nil {
		return 1, err
	}
	return code, nil
}

type server struct {
	settings   config.EmbeddedPostgres
	credential *syscall.Credential
	output     *processLog
	address    string
	connection *pgx.ConnConfig
}

func newServer(settings config.EmbeddedPostgres, logger *slog.Logger) (*server, error) {
	address, err := settings.DatabaseURL()
	if err != nil {
		return nil, err
	}
	connection, err := pgx.ParseConfig(address)
	if err != nil {
		return nil, errors.New("无法读取内置数据库连接配置")
	}
	credential, err := databaseUser()
	if err != nil {
		return nil, err
	}
	if err := privateDirectory(settings.SocketDirectory, credential); err != nil {
		return nil, fmt.Errorf("无法创建数据库套接字目录：%w", err)
	}
	output := &processLog{logger: logger.With("module", "postgres"), password: connection.Password}
	return &server{settings: settings, credential: credential, output: output, address: address, connection: connection}, nil
}

func (server *server) create(ctx context.Context, directory string, restore func(context.Context, string) error) (err error) {
	staging := directory + ".init"
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("无法清理数据库初始化目录：%w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(staging))
		}
	}()
	if err := initialize(ctx, server.settings, staging, server.credential, server.output); err != nil {
		return errors.Join(ctx.Err(), err)
	}
	if restore != nil {
		if err := server.run(ctx, staging, false, restore); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(staging, directory); err != nil {
		return fmt.Errorf("无法将初始化完成的数据库移入正式目录：%w", err)
	}
	return nil
}

func (server *server) run(ctx context.Context, directory string, readOnly bool, run func(context.Context, string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	command := postgresCommand(server.settings, directory, server.credential, server.output)
	connection := server.connection.Copy()
	if readOnly {
		command.Args = append(command.Args, "-c", "default_transaction_read_only=on", "-c", "autovacuum=off")
	} else {
		connection.Database = "postgres"
	}
	// Linux 的 Pdeathsig 绑定创建子进程的线程，启动期间固定线程，避免线程切换误杀数据库。
	runtime.LockOSThread()
	err := command.Start()
	runtime.UnlockOSThread()
	if err != nil {
		return fmt.Errorf("无法启动内置数据库：%w", err)
	}
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	exit := make(chan error, 1)
	go func() {
		err := command.Wait()
		server.output.flush()
		exit <- err
		cancel()
	}()
	logger := server.output.logger
	err = waitReady(lifetime, connection, logger)
	if err == nil {
		logger.Info("内置数据库已就绪", "event", "platform.embedded_db.ready")
		err = run(lifetime, server.address)
	}
	if signalErr := command.Process.Signal(syscall.SIGINT); signalErr != nil {
		if errors.Is(signalErr, os.ErrProcessDone) {
			return errors.Join(errors.New("内置数据库意外退出"), <-exit)
		}
		return fmt.Errorf("无法停止内置数据库：%w", signalErr)
	}
	if waitErr := <-exit; waitErr != nil {
		return fmt.Errorf("内置数据库退出失败：%w", waitErr)
	}
	return err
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
			if settings.Database == "postgres" {
				return ensureDatabase(ctx, connection)
			}
			return nil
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
