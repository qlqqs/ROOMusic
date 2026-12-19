package library

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"golang.org/x/sys/unix"
)

// OpenMusicDirectory 检查飞牛授权范围，再逐级打开目标目录，支持上层只有穿越权限。
func OpenMusicDirectory(base, relative string) (*os.File, error) {
	if !filepath.IsAbs(base) || (relative != "" && !fs.ValidPath(relative)) {
		return nil, fs.ErrInvalid
	}
	if !browsePathAllowed(filepath.Clean(base)) {
		return nil, fs.ErrPermission
	}
	name := filepath.Join(base, relative)
	const directoryFlags = unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	remaining := strings.TrimPrefix(name, "/")
	rootAccess := unix.O_PATH
	if remaining == "" {
		rootAccess = unix.O_RDONLY
	}
	descriptor, err := unix.Open("/", rootAccess|directoryFlags, 0)
	if err != nil {
		return nil, err
	}
	for remaining != "" {
		part, rest, hasMore := strings.Cut(remaining, "/")
		access := unix.O_PATH
		if !hasMore {
			access = unix.O_RDONLY
		}
		next, err := unix.Openat(descriptor, part, access|directoryFlags, 0)
		unix.Close(descriptor)
		if err != nil {
			return nil, err
		}
		descriptor = next
		remaining = rest
	}
	return os.NewFile(uintptr(descriptor), name), nil
}

func ProbeTarget(base string) (writable bool, available int64, spaceKnown bool) {
	dir, err := OpenMusicDirectory(base, "")
	if err != nil {
		return false, 0, false
	}
	defer dir.Close()
	var stat unix.Statfs_t
	if unix.Fstatfs(int(dir.Fd()), &stat) == nil {
		available = int64(stat.Bavail) * int64(stat.Bsize)
		spaceKnown = true
	}
	name := ".roomusic-probe-" + uuid.New()
	probe, err := unix.Openat(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err == nil {
		closeErr := unix.Close(probe)
		removeErr := unix.Unlinkat(int(dir.Fd()), name, 0)
		writable = closeErr == nil && removeErr == nil
	}
	return writable, available, spaceKnown
}

func (service *Service) SaveTagWriteback(ctx context.Context, id string, enabled bool) error {
	tx, err := service.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var base, status string
	err = tx.QueryRowContext(ctx, `SELECT path,status FROM library_roots WHERE id=$1 FOR UPDATE`, id).Scan(&base, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return &RootOperationError{Code: "not_found", Message: i18n.T("目录不存在。", "Music folder not found.")}
	}
	if err != nil {
		return err
	}
	if status != "active" {
		return &RootOperationError{Code: "root_disabled", Message: i18n.T("音乐目录未启用。", "The music folder is not active.")}
	}
	if enabled {
		if ok, _, _ := ProbeTarget(base); !ok {
			return &RootOperationError{Code: "root_unwritable", Message: i18n.T("无法写入音乐目录。", "The music folder is not writable.")}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE library_roots SET tag_writeback_enabled=$2 WHERE id=$1`, id, enabled); err != nil {
		return err
	}
	return tx.Commit()
}
