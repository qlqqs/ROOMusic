package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/embedded"
)

func runMigrateLegacy(ctx context.Context, args []string, env resetPasswordEnv) int {
	flags := flag.NewFlagSet("migrate-legacy-db", flag.ContinueOnError)
	flags.SetOutput(env.stderr)
	from := flags.String("from", "", "旧数据根目录")
	prefix := flags.String("music-prefix", "", "/music=<共享目录>")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	share, ok := strings.CutPrefix(*prefix, "/music=")
	if flags.NArg() != 0 || !filepath.IsAbs(*from) || !ok || !filepath.IsAbs(share) || filepath.Clean(share) == "/" {
		fmt.Fprintln(env.stderr, commandUsage)
		return 2
	}
	if !config.UseEmbeddedPostgres() {
		fmt.Fprintln(env.stderr, "迁移旧数据库只能使用内置数据库")
		return 1
	}
	logger := slog.New(slog.NewJSONHandler(env.stderr, nil))
	var archive *os.File
	var settings config.Backup
	dump := func(ctx context.Context, address string) error {
		var err error
		settings, err = config.LoadBackup()
		if err != nil {
			return err
		}
		legacy := settings
		legacy.DatabaseURL = address
		archive, err = backup.NewService(legacy, logger).DumpLegacy(ctx)
		return err
	}
	restore := func(ctx context.Context, address string) error {
		if err := backup.NewService(settings, logger).RestoreLegacy(ctx, archive); err != nil {
			return fmt.Errorf("导入旧数据库失败：%w", err)
		}
		database, err := postgres.Connect(ctx, address)
		if err != nil {
			return err
		}
		defer database.Close()
		if err := library.MigrateLegacyPaths(ctx, database, filepath.Clean(share)); err != nil {
			return fmt.Errorf("改写旧音乐目录失败：%w", err)
		}
		return nil
	}
	err := embedded.MigrateLegacy(ctx, logger, *from, dump, restore)
	if archive != nil {
		archive.Close()
	}
	if err != nil {
		fmt.Fprintln(env.stderr, err)
		if ctx.Err() != nil {
			return 130
		}
		return 1
	}
	return 0
}
