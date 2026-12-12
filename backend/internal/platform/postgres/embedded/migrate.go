package embedded

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

var errLegacyOwner = errors.New("旧数据库不属于当前应用用户，请先安装 v0.8.27 Docker 版启动一次，再升级到本版本")

func legacyDirectory(root string) (string, error) {
	directory := filepath.Join(root, "roomusic")
	info, err := os.Stat(directory)
	if errors.Is(err, os.ErrNotExist) {
		directory = filepath.Join(root, "docker")
		info, err = os.Stat(directory)
	}
	if errors.Is(err, os.ErrPermission) {
		return "", errLegacyOwner
	}
	if err != nil {
		return "", fmt.Errorf("无法检查旧数据库目录：%w", err)
	}
	if int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return "", errLegacyOwner
	}
	return directory, nil
}

func MigrateLegacy(ctx context.Context, logger *slog.Logger, from string, dump, restore func(context.Context, string) error) error {
	settings, err := config.LoadEmbeddedPostgres()
	if err != nil {
		return err
	}
	legacy, err := legacyDirectory(from)
	if err != nil {
		return err
	}
	oldLock, err := lockDataRoot(from)
	if err != nil {
		return err
	}
	defer oldLock.Close()
	newLock, err := lockDataRoot(settings.DataRoot)
	if err != nil {
		return err
	}
	defer newLock.Close()
	if err := checkStartupUser(settings.DataRoot); err != nil {
		return err
	}
	directory := filepath.Join(settings.DataRoot, "roomusic")
	if _, err := os.Lstat(directory); err == nil {
		return errors.New("新数据库目录已存在，不能重复迁移")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("无法检查新数据库目录：%w", err)
	}
	if err := ensurePassword(settings.PasswordFile, true); err != nil {
		return err
	}
	if err := dumpLegacy(ctx, logger, settings, legacy, dump); err != nil {
		return fmt.Errorf("导出旧数据库失败：%w", err)
	}
	target, err := newServer(settings, logger)
	if err != nil {
		return err
	}
	if err := target.create(ctx, directory, restore); err != nil {
		return fmt.Errorf("创建新数据库失败：%w", err)
	}
	var size int64
	err = filepath.WalkDir(legacy, func(_ string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err == nil {
			size += info.Sys().(*syscall.Stat_t).Blocks * 512
		}
		return err
	})
	if err == nil {
		logger = logger.With("size_bytes", size)
	}
	logger.Info("迁移完成，旧库仍占用磁盘空间。确认新库正常且不再回退后，可删除旧数据库目录", "event", "platform.embedded_db.migrated", "module", "postgres", "directory", legacy)
	return nil
}

func dumpLegacy(ctx context.Context, logger *slog.Logger, settings config.EmbeddedPostgres, directory string, dump func(context.Context, string) error) error {
	socket, err := os.MkdirTemp("/tmp", "roomusic-legacy-*")
	if err != nil {
		return fmt.Errorf("无法创建旧数据库临时套接字目录：%w", err)
	}
	defer os.RemoveAll(socket)
	settings.SocketDirectory = socket
	legacy, err := newServer(settings, logger)
	if err != nil {
		return err
	}
	return legacy.run(ctx, directory, true, dump)
}
