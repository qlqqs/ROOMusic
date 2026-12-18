package tagwriteback

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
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

const tempPrefix = ".roomusic-tagwrite-"

func (job pending) markerName() (string, error) {
	suffix, ok := strings.CutPrefix(job.Temp, tempPrefix)
	if !ok || !uuid.Valid(suffix) {
		return "", fs.ErrInvalid
	}
	return ".roomusic-tagcopy-" + suffix, nil
}

func hardLinked(info fs.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Nlink > 1
}

func (job pending) openCopy(dir *os.File, name string) (*os.File, error) {
	file, err := regularAt(dir, name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !job.matches(info) {
		err = errSourceChanged
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func removeMarker(dir *os.File, marker string) error {
	if err := unix.Unlinkat(int(dir.Fd()), marker, 0); err != nil {
		return err
	}
	return dir.Sync()
}

// 开始写回后不响应取消，写入失败由保留的完整副本重试。
func writeBlocks(dest, src *os.File, size int64) error {
	const blockSize = 1 << 20
	before := make([]byte, min(size, blockSize))
	after := make([]byte, len(before))
	for offset := int64(0); offset < size; offset += blockSize {
		chunk := after[:min(size-offset, blockSize)]
		if _, err := src.ReadAt(chunk, offset); err != nil {
			return err
		}
		n, err := dest.ReadAt(before[:len(chunk)], offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if !bytes.Equal(before[:n], chunk) {
			if _, err = dest.WriteAt(chunk, offset); err != nil {
				return err
			}
		}
	}
	if err := dest.Truncate(size); err != nil {
		return err
	}
	return dest.Sync()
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

const blobTempPrefix = ".roomusic-blob-"

// openDataDirectory 打开应用自己的数据目录。数据目录由部署配置给出，可以是相对路径或经过符号链接，不按音乐目录的规则逐级拒绝符号链接。
func openDataDirectory(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func (service *Service) removeBlobTemps() error {
	dir, err := openDataDirectory(filepath.Join(service.dataDirectory, library.WritebackCovers))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(256)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			if suffix, ok := strings.CutPrefix(name, blobTempPrefix); ok && uuid.Valid(suffix) {
				if err = unix.Unlinkat(int(dir.Fd()), name, 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
	}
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
	dir, err := openDataDirectory(directory)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if _, err = library.ReadWritebackCover(service.dataDirectory, key); err == nil {
		return key, nil
	} else if errors.Is(err, fs.ErrInvalid) {
		slog.Warn("标签原值摘要校验失败，使用完整原值重新保存", "digest", key)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	name := blobTempPrefix + uuid.New()
	file, err := regularAt(dir, name, unix.O_WRONLY|unix.O_EXCL|unix.O_CREAT)
	if err != nil {
		return "", err
	}
	defer unix.Unlinkat(int(dir.Fd()), name, 0)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err == nil {
		err = unix.Renameat(int(dir.Fd()), name, int(dir.Fd()), key)
	}
	if err == nil {
		err = dir.Sync()
	}
	if err != nil {
		return "", err
	}
	return key, nil
}
