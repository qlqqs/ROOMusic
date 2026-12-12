package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
)

const commandUsage = `用法：
  roomusic reset-password <用户名>
  roomusic backup
  roomusic restore <备份文件>
  roomusic migrate-legacy-db --from <旧数据根> --music-prefix /music=<共享目录>
  roomusic --version`

func runCommand(args []string, env resetPasswordEnv) int {
	if len(args) == 0 {
		fmt.Fprintln(env.stderr, commandUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var run func(context.Context) int
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprintln(env.stdout, commandUsage)
		return 0
	case "version", "--version":
		if len(args) != 1 {
			fmt.Fprintln(env.stderr, commandUsage)
			return 2
		}
		info := buildinfo.Current()
		version := info.Version
		if version == "" {
			version = "开发版"
		}
		if info.Commit != "" {
			fmt.Fprintf(env.stdout, "roomusic %s (%s)\n", version, info.Commit[:12])
		} else {
			fmt.Fprintf(env.stdout, "roomusic %s\n", version)
		}
		return 0
	case "curation":
		const usage = "用法：roomusic curation fill-trial [--limit 50] [--batch 8] [--out 文件] [--probe-hints]"
		if len(args) == 2 && (args[1] == "--help" || args[1] == "-h" || args[1] == "help") {
			fmt.Fprintln(env.stdout, usage)
			return 0
		}
		if len(args) < 2 || args[1] != "fill-trial" {
			fmt.Fprintln(env.stderr, usage)
			return 2
		}
		return runFillTrial(ctx, args[2:], env.stdout, env.stderr)
	case "reset-password":
		if len(args) != 2 {
			fmt.Fprintln(env.stderr, resetPasswordUsage)
			return 2
		}
		run = func(ctx context.Context) int { return runResetPassword(ctx, args[1:], env) }
	case "backup":
		if len(args) != 1 {
			fmt.Fprintln(env.stderr, "用法：roomusic backup")
			return 2
		}
		run = func(ctx context.Context) int { return runBackup(ctx, defaultBackupCommandEnv(env)) }
	case "restore":
		if len(args) != 2 {
			fmt.Fprintln(env.stderr, "用法：roomusic restore <备份文件>")
			return 2
		}
		run = func(ctx context.Context) int { return runRestore(ctx, args[1], defaultBackupCommandEnv(env)) }
	case "migrate-legacy-db":
		return runMigrateLegacy(ctx, args[1:], env)
	default:
		fmt.Fprintf(env.stderr, "未知命令：%s\n%s\n", args[0], commandUsage)
		return 2
	}
	return withDatabase(ctx, slog.New(slog.NewJSONHandler(env.stderr, nil)), run)
}
