package upload

import (
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

func validRelative(name string) bool {
	if len(name) > 1024 || !utf8.ValidString(name) || !fs.ValidPath(name) || strings.Contains(name, "\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	if len(name) >= 2 && name[1] == ':' && ((name[0] >= 'A' && name[0] <= 'Z') || (name[0] >= 'a' && name[0] <= 'z')) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || len(part) > 255 {
			return false
		}
	}
	return true
}

func linkNew(oldDir int, oldName string, newDir int, newName string) error {
	if err := unix.Linkat(oldDir, oldName, newDir, newName, 0); err != nil {
		return err
	}
	return unix.Unlinkat(oldDir, oldName, 0)
}

func openDirectoryAt(parent int, name string) (int, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return -1, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return -1, errInvalid
	}
	return unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
}

func inheritOwner(parent, fd int, name string) {
	if os.Geteuid() != 0 {
		return
	}
	var st unix.Stat_t
	if unix.Fstat(parent, &st) != nil {
		return
	}
	if name == "" {
		_ = unix.Fchown(fd, int(st.Uid), int(st.Gid))
		return
	}
	_ = unix.Fchownat(fd, name, int(st.Uid), int(st.Gid), unix.AT_SYMLINK_NOFOLLOW)
}

// 逐段固定目录描述符；检查到写入之间即使目录被换成链接也不会跟随它。
func openDir(base, relative string, create bool) (*os.File, error) {
	absolute, err := filepath.Abs(base)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_CLOEXEC|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	for part := range strings.SplitSeq(strings.Trim(absolute, "/"), "/") {
		if part == "" {
			continue
		}
		next, err := openDirectoryAt(fd, part)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	if relative != "" && relative != "." {
		for part := range strings.SplitSeq(relative, "/") {
			next, openErr := openDirectoryAt(fd, part)
			if errors.Is(openErr, unix.ENOENT) && create {
				mkdirErr := unix.Mkdirat(fd, part, 0755)
				if mkdirErr == nil || errors.Is(mkdirErr, unix.EEXIST) {
					next, openErr = openDirectoryAt(fd, part)
					if openErr == nil && mkdirErr == nil {
						openErr = unix.Fchmod(next, 0755)
						if openErr != nil {
							unix.Close(next)
						} else {
							inheritOwner(fd, next, "")
						}
					}
				} else {
					openErr = mkdirErr
				}
			}
			unix.Close(fd)
			if openErr != nil {
				return nil, openErr
			}
			fd = next
		}
	}
	return os.NewFile(uintptr(fd), filepath.Join(base, relative)), nil
}

func fileAt(dir *os.File, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0644)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errInvalid
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func checkTarget(base, relative string) error {
	dir, err := openDir(base, path.Dir(relative), false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	var st unix.Stat_t
	err = unix.Fstatat(int(dir.Fd()), path.Base(relative), &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil && st.Mode&unix.S_IFMT != unix.S_IFREG {
		return errInvalid
	}
	return err
}

func digestAt(dir *os.File, name string) ([]byte, error) {
	file, err := fileAt(dir, name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err = io.Copy(sum, file); err != nil {
		return nil, err
	}
	return sum.Sum(nil), nil
}

func diskError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return errSpace
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR), errors.Is(err, errInvalid):
		return errInvalid
	default:
		return errUnavailable
	}
}
