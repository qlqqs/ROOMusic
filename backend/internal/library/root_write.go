package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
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

// OpenRegularAt 在已打开的目录里打开普通文件：O_NOFOLLOW 拒绝符号链接，O_NONBLOCK 防止被换成 FIFO 后卡住，
// 打开后只对句柄核对类型。扫描、写回、恢复共用这一处。
func OpenRegularAt(dir *os.File, name string, flags int) (*os.File, error) {
	if filepath.Base(name) != name || name == "." || name == ".." {
		return nil, fs.ErrInvalid
	}
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fs.ErrInvalid
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// openRegularPath 只读打开路径末级的普通文件；目录部分沿用扫描遍历的路径语义。
func openRegularPath(path string) (*os.File, error) {
	dir, err := os.OpenFile(filepath.Dir(path), os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return OpenRegularAt(dir, filepath.Base(path), unix.O_RDONLY)
}

// readRegularFile 安全打开普通文件，最多读取 limit 字节；超出上限返回错误，不返回截断内容。
func readRegularFile(path string, limit int64) ([]byte, error) {
	file, err := openRegularPath(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%s exceeds %d bytes", filepath.Base(path), limit)
	}
	return data, err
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
