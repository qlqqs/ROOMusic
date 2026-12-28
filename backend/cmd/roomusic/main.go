// 命令 roomusic 是进程入口：加载配置、连接数据库、装配应用并管理 HTTP 生命周期。
// 业务策略不在这里；路由与服务的装配见 internal/app。
package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/app"
	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/embedded"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/ptp"
)

// frontendAssets 包含 web 下的说明文件与生产构建写入 web/dist 的前端产物。
// 本地开发使用 Vite 开发服务器。
//
//go:embed web
var frontendAssets embed.FS

func main() {
	if len(os.Args) > 1 {
		os.Exit(runCLICommand(os.Args[1:]))
	}
	os.Exit(runServer())
}

func withDatabase(ctx context.Context, logger *slog.Logger, run func(context.Context) int) int {
	if !config.UseEmbeddedPostgres() {
		return run(ctx)
	}
	code, err := embedded.Run(ctx, logger, run)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return 130
		}
		logger.Error("内置数据库运行失败", "event", "platform.embedded_db.failed", "module", "postgres", "error", err)
		return 1
	}
	return code
}

// processLogger 建应用日志器并设为进程默认：用 slog 默认日志器和标准库 log 的代码（含 http.Server 的错误日志）也要进系统日志。
func processLogger(ring *diagnostics.LogRing, out io.Writer) *slog.Logger {
	logger := slog.New(diagnostics.NewHandler(slog.NewJSONHandler(ring.Output(out), nil), ring))
	slog.SetDefault(logger)
	return logger
}

func runServer() int {
	startedAt := time.Now()
	diagnosticLogs := diagnostics.NewLogRing()
	logger := processLogger(diagnosticLogs, os.Stdout)
	configureMemoryLimit(logger)
	build := buildinfo.Current()
	version := build.Version
	if version == "" {
		version = "dev"
	}
	logger.Info("roomusic build", "event", "platform.build.info", "module", "platform", "version", version, "commit", build.Commit)
	applicationContext, stopApplication := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopApplication()
	// 先监听再启动数据库与迁移：大库升级期间端口能响应，存活检查与说明页由 startupHandler 提供。
	address := config.HTTPAddress()
	listener, err := listenHTTP(address)
	if err != nil {
		logger.Error("无法监听 HTTP 地址", "event", "platform.server.listen_failed", "module", "platform", "address", address, "error", err)
		return 1
	}
	startup := newStartupHandler()
	server := &http.Server{
		Handler:           startup,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	logger.Info("HTTP 地址已监听，开始启动", "event", "platform.server.listening", "module", "platform", "address", address)
	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- server.Serve(listener)
	}()
	var restart atomic.Bool
	code := withDatabase(applicationContext, logger, func(ctx context.Context) int {
		return serve(ctx, stopApplication, logger, diagnosticLogs, startedAt, version, build.Commit, server, startup, serveErrors, &restart)
	})
	if code == 0 && restart.Load() {
		path, err := os.Executable()
		if err == nil {
			_ = syscall.Exec(path, os.Args, os.Environ())
		}
		logger.Error("无法重新启动应用", "event", "platform.server.restart_failed")
		return 1
	}
	return code
}

func serve(applicationContext context.Context, stopApplication context.CancelFunc, logger *slog.Logger, diagnosticLogs *diagnostics.LogRing, startedAt time.Time, version, commit string, server *http.Server, startup *startupHandler, serveErrors <-chan error, restart *atomic.Bool) int {
	if !config.UseEmbeddedPostgres() && os.Getenv("ROOMUSIC_ENV") == "production" {
		if !waitForDatabase(applicationContext, logger) {
			return 0
		}
	}
	settings, configErr := config.Load()
	if configErr != nil {
		logger.Error("roomusic configuration invalid", "event", "platform.config.invalid", "error", configErr)
		return 1
	}
	backups := backup.NewService(settings.Backup, logger)
	startup.setPhase(startupPhaseRestoring)
	if err := backups.RunPendingRestore(applicationContext); err != nil {
		logger.Error("启动前恢复未完成", "event", "backup.restore.startup_failed", "error", err)
		return 1
	}
	startup.setPhase(startupPhaseMigrating)
	database, databaseErr := openDatabase(applicationContext, settings.DatabaseURL, postgres.WithMigrationBackups(backups), postgres.WithLogger(logger))
	if databaseErr != nil {
		logger.Error("roomusic database unavailable", "event", "platform.database.unavailable", "error", databaseErr)
	}
	startup.setPhase(startupPhaseStarting)
	frontend := frontendSub()
	var application *app.App
	var analyzer *analysis.Analyzer
	if database != nil {
		appOptions := []app.Option{app.WithDiagnostics(diagnosticLogs, startedAt), app.WithPTPClock(ptp.Start(applicationContext, logger))}
		reader, readerErr := postgres.OpenStewardReadOnly(applicationContext, database, settings.DatabaseURL)
		if readerErr != nil {
			logger.Warn("管家只读数据库不可用", "event", "steward.reader.unavailable", "module", "steward", "reason", readerErr.Error())
		} else {
			defer reader.Close()
			appOptions = append(appOptions, app.WithReadOnlyDatabase(reader))
		}
		renderTool, renderErr := app.OpenRenderer(applicationContext, settings, logger)
		if renderErr != nil {
			logger.Warn("渲染器启动中止", "event", "playback.render.unavailable", "module", "playback", "reason", "startup_canceled")
		}
		if renderTool != nil {
			appOptions = append(appOptions, app.WithRenderer(renderTool))
		}
		analyzer, _ = app.OpenAnalysis(applicationContext, settings, logger)
		if analyzer != nil {
			appOptions = append(appOptions, app.WithAnalysis(analyzer))
		}
		fingerprinter, fingerprintErr := app.OpenFingerprinter(applicationContext, settings, logger)
		if fingerprintErr != nil {
			logger.Warn("声学指纹启动中止", "event", "playback.fingerprint.unavailable", "reason", "startup_canceled")
		}
		if fingerprinter != nil {
			appOptions = append(appOptions, app.WithFingerprinter(fingerprinter))
		}
		backups.Start(applicationContext, database)
		appOptions = append(appOptions, app.WithBackups(backups), app.WithBackupRestart(func() {
			restart.Store(true)
			stopApplication()
		}))
		var openErr error
		diagnosticLogs.EnableFileLog(applicationContext, settings.DataDirectory, logger)
		application, openErr = app.Open(applicationContext, settings, database, frontend, logger, appOptions...)
		if openErr != nil {
			if errors.Is(openErr, app.ErrLegacyMediaCache) {
				logger.Error("旧音频缓存清理失败", "event", "platform.config.invalid", "error", openErr)
				return 1
			}
			logger.Error("应用启动配置加载失败", "event", "platform.config.invalid")
		} else {
			if err := serveFillTrial(applicationContext, settings.DataDirectory, application); err != nil {
				logger.Warn("试填入口不可用", "error", err)
			}
		}
	}
	startup.complete(serverHandler(application, frontend, logger))
	logger.Info("roomusic server starting", "event", "platform.server.starting", "module", "platform", "address", settings.Address, "version", version, "commit", commit)
	var serveErr error
	select {
	case <-applicationContext.Done():
	case serveErr = <-serveErrors:
		stopApplication()
	}
	if application != nil {
		stewardContext, cancelSteward := context.WithTimeout(context.Background(), 10*time.Second)
		if err := application.ShutdownSteward(stewardContext); err != nil {
			logger.Error("管家运行收尾超时", "event", "steward.shutdown_timeout", "module", "steward")
		}
		cancelSteward()
	}
	shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownContext); err != nil {
		logger.Error("roomusic HTTP shutdown failed", "event", "platform.http.shutdown_failed", "error", err)
	}
	if application != nil {
		if err := application.WaitForZones(shutdownContext); err != nil {
			logger.Error("播放区退出超时", "event", "zones.shutdown_timeout", "module", "zones")
		}
		if err := application.WaitForScanScheduler(shutdownContext); err != nil {
			logger.Error("定时扫描调度器未能及时退出", "event", "library.scan.scheduler_shutdown_timeout", "module", "library")
		}
		if err := application.WaitForScans(shutdownContext); err != nil {
			logger.Error("roomusic scan shutdown timed out", "event", "library.scan.shutdown_timeout", "error", err)
		}
	}
	if application != nil {
		if err := application.WaitForAnalysis(shutdownContext); err != nil {
			logger.Error("音频分析工作者退出超时", "event", "playback.analysis.shutdown_timeout", "error", err)
		}
		if err := application.WaitForCurationProgram(shutdownContext); err != nil {
			logger.Error("自动整理工作者退出超时", "event", "curation.program.shutdown_timeout", "error", err)
		}
	}
	if application != nil {
		if err := application.WaitForCatalogMaintenance(shutdownContext); err != nil {
			logger.Error("目录后台维护退出超时", "event", "catalog_projection_shutdown_timeout", "error", err)
		}
	}
	if err := backups.Wait(shutdownContext); err != nil {
		logger.Error("等待备份退出超时", "event", "backup.shutdown_timeout", "module", "backup")
	}
	if database != nil {
		if err := database.Close(); err != nil {
			logger.Error("roomusic database close failed", "event", "platform.database.close_failed", "error", err)
		}
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		logger.Error("roomusic server stopped", "error", serveErr)
		return 1
	}
	return 0
}

// waitForDatabase 在生产库接受连接后放行，随后才读取完整配置并处理待恢复的备份。
func waitForDatabase(ctx context.Context, logger *slog.Logger) bool {
	started := time.Now()
	nextLog := started
	for ctx.Err() == nil {
		dsn, err := config.DatabaseURL()
		if err != nil {
			// 配置错误交给原有启动流程报告。
			break
		}
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		connection, err := postgres.Connect(probe, dsn)
		cancel()
		if err == nil {
			_ = connection.Close()
			break
		}
		var serverErr *pgconn.PgError
		var parseErr *pgconn.ParseConfigError
		// 数据库拒绝认证或库名时服务已接受连接，交给原有启动流程报告配置错误。
		if errors.As(err, &parseErr) || (errors.As(err, &serverErr) && serverErr.Code != "57P03") {
			break
		}
		if now := time.Now(); !now.Before(nextLog) {
			logger.Info("等待数据库接受连接", "event", "platform.database.waiting", "module", "platform", "waited_seconds", int(now.Sub(started).Seconds()))
			nextLog = nextLog.Add(30 * time.Second)
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
		}
	}
	return ctx.Err() == nil
}

// openDatabase 连接并迁移数据库，再恢复上次进程遗留的运行中扫描。
func openDatabase(ctx context.Context, databaseURL string, options ...postgres.OpenOption) (*sql.DB, error) {
	connection, err := postgres.Open(ctx, databaseURL, options...)
	if err != nil {
		return nil, err
	}
	if err := app.InitializeCatalog(ctx, connection); err != nil {
		_ = connection.Close()
		return nil, err
	}
	if err := library.RecoverInterruptedScans(ctx, connection); err != nil {
		_ = connection.Close()
		return nil, err
	}
	return connection, nil
}

// frontendSub 返回嵌入的前端产物子树。
func frontendSub() fs.FS {
	webAssets, err := fs.Sub(frontendAssets, "web/dist")
	if err != nil {
		panic(fmt.Errorf("load embedded frontend assets: %w", err))
	}
	return webAssets
}

func serverHandler(application *app.App, frontend fs.FS, logger *slog.Logger) http.Handler {
	if application != nil {
		return application.Handler()
	}
	return app.Degraded(frontend, logger)
}
