package tagwriteback

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
	"golang.org/x/sys/unix"
)

func descriptorPath(file *os.File) string { return fmt.Sprintf("/proc/self/fd/%d", file.Fd()) }
func digest(data []byte) string           { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func sameSnapshot(info fs.FileInfo, size int64, modified time.Time) bool {
	return info.Size() == size && info.ModTime().Truncate(time.Microsecond).Equal(modified)
}

func openSource(base, relative string) (*openedFile, error) {
	if !fs.ValidPath(relative) || relative == "." {
		return nil, fs.ErrInvalid
	}
	dir, err := library.OpenMusicDirectory(base, filepath.Dir(relative))
	if err != nil {
		return nil, err
	}
	file, err := regularAt(dir, filepath.Base(relative), unix.O_RDONLY)
	if err != nil {
		dir.Close()
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		dir.Close()
		return nil, err
	}
	return &openedFile{dir: dir, file: file, info: info}, nil
}

func regularAt(dir *os.File, name string, flags int) (*os.File, error) {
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

func hasLyricsFile(dir *os.File, name string) (bool, error) {
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	for _, ext := range []string{".lrc", ".LRC", ".Lrc", ".lRc", ".lrC", ".LRc", ".lRC", ".LrC"} {
		var stat unix.Stat_t
		err := unix.Fstatat(int(dir.Fd()), stem+ext, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, unix.ENOENT) {
			return false, err
		}
	}
	return false, nil
}

func copyAudio(ctx context.Context, dest, src *os.File, size int64) error {
	if unix.IoctlFileClone(int(dest.Fd()), int(src.Fd())) == nil {
		return nil
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		count, err := unix.CopyFileRange(int(src.Fd()), nil, int(dest.Fd()), nil, int(min(size, 16<<20)), 0)
		if err != nil || count == 0 {
			_, err = io.CopyN(struct{ io.Writer }{dest}, struct{ io.Reader }{src}, size)
			return err
		}
		size -= int64(count)
	}
	return nil
}

func preserveMode(file *os.File, info fs.FileInfo) error {
	stat := info.Sys().(*syscall.Stat_t)
	var target unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &target); err != nil {
		return err
	}
	if stat.Uid != target.Uid || stat.Gid != target.Gid {
		if err := file.Chown(int(stat.Uid), int(stat.Gid)); err != nil {
			return err
		}
	}
	return file.Chmod(info.Mode())
}

type picture struct {
	Index  int
	Desc   taglib.ImageDesc
	Digest string
	data   []byte
}

func readFront(path string, props taglib.Properties) (picture, error) {
	if index := library.FrontCoverIndex(props); index < len(props.Images) {
		data, err := taglib.ReadImageOptions(path, index)
		if err != nil {
			return picture{}, err
		}
		if len(data) > 0 {
			return picture{index, props.Images[index], digest(data), data}, nil
		}
	}
	return picture{Index: len(props.Images)}, nil
}

func (service *Service) storeBlob(data []byte) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	key := digest(data)
	directory := filepath.Join(service.dataDirectory, library.WritebackCovers)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	dir, err := library.OpenMusicDirectory(directory, "")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	file, err := regularAt(dir, key, unix.O_WRONLY|unix.O_EXCL|unix.O_CREAT)
	if errors.Is(err, fs.ErrExist) {
		_, err = library.ReadWritebackCover(service.dataDirectory, key)
		return key, err
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if err == nil {
		err = dir.Sync()
	}
	if err != nil {
		unix.Unlinkat(int(dir.Fd()), key, 0)
		return "", err
	}
	return key, nil
}
