package stewardtools

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
	_ "golang.org/x/image/webp"
	"golang.org/x/sys/unix"
)

const maxFileText = 64 << 10

func fileError(message string) error {
	return &tool.Error{Code: tool.CodeInvalidInput, Message: message}
}

func protectedPath(area, path string) bool {
	if area == "data" {
		return path == "steward/instance.key"
	}
	first, _, _ := strings.Cut(path, "/")
	switch first {
	case "secrets", "postgres", "data", "backups":
		return true
	}
	return false
}

func descriptorPath(file *os.File) (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10))
}

func openInstancePath(s *diagnostics.Service, p instanceInput, directory bool) (*os.File, error) {
	base := s.DataDirectory
	if p.Area == "deploy" {
		base = s.DeployDirectory
		if base == "" {
			return nil, fileError("未挂载部署目录")
		}
	}
	path := p.Path
	if directory && path == "" {
		path = "."
	}
	if !fs.ValidPath(path) || strings.IndexByte(path, 0) >= 0 {
		return nil, fileError("path 必须是区域内的相对路径")
	}
	if protectedPath(p.Area, path) {
		return nil, fileError("禁止读取该路径")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		if p.Area == "deploy" && (os.IsNotExist(err) || errors.Is(err, unix.ENOTDIR)) {
			return nil, fileError("未挂载部署目录")
		}
		return nil, fileError("无法打开诊断目录")
	}
	defer root.Close()
	flags := os.O_RDONLY | unix.O_NONBLOCK
	if directory {
		flags |= unix.O_DIRECTORY
	}
	f, err := root.OpenFile(path, flags, 0)
	if err != nil {
		return nil, fileError("无法打开区域内的指定路径")
	}
	// 检查已打开的对象，防止区域内的别名绕过拒读目录或密钥。
	rootFile, err := root.Open(".")
	if err != nil {
		f.Close()
		return nil, fileError("无法核对诊断目录")
	}
	defer rootFile.Close()
	basePath, baseErr := descriptorPath(rootFile)
	actual, actualErr := descriptorPath(f)
	rel, err := filepath.Rel(basePath, actual)
	if baseErr != nil || actualErr != nil || err != nil || !filepath.IsLocal(rel) || protectedPath(p.Area, rel) {
		f.Close()
		return nil, fileError("禁止读取该路径")
	}
	if !directory {
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			f.Close()
			return nil, fileError("目标必须是普通文件")
		}
		if p.Area == "data" {
			key, err := root.Stat("steward/instance.key")
			if err == nil && os.SameFile(info, key) {
				f.Close()
				return nil, fileError("禁止读取实例密钥")
			}
			if err != nil && !os.IsNotExist(err) {
				f.Close()
				return nil, fileError("无法核对实例密钥")
			}
		} else if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
			f.Close()
			return nil, fileError("无法确定部署文件的唯一位置")
		}
	}
	return f, nil
}

type fileEntry struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified_at"`
}

func entryMetadata(info fs.FileInfo) fileEntry {
	kind := "other"
	switch {
	case info.IsDir():
		kind = "directory"
	case info.Mode().IsRegular():
		kind = "file"
	case info.Mode()&os.ModeSymlink != 0:
		kind = "symlink"
	}
	return fileEntry{Name: info.Name(), Type: kind, Size: info.Size(), Modified: info.ModTime().UTC()}
}

func instanceDirectory(ctx context.Context, s *diagnostics.Service, p instanceInput) (any, error) {
	dir, err := openInstancePath(s, p, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, fileError("无法列出指定目录")
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	if p.Page == 0 {
		p.Page = 1
	}
	if p.PageSize == 0 {
		p.PageSize = 50
	}
	start := int(min(int64(len(entries)), int64(p.Page-1)*int64(p.PageSize)))
	items := []fileEntry{}
	for _, entry := range entries[start:min(len(entries), start+p.PageSize)] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fileError("无法读取目录项")
		}
		items = append(items, entryMetadata(info))
	}
	return map[string]any{"path": p.Path, "items": items, "pagination": map[string]int{"page": p.Page, "page_size": p.PageSize, "total": len(entries)}}, nil
}

func instanceFile(ctx context.Context, s *diagnostics.Service, p instanceInput) (any, error) {
	f, err := openInstancePath(s, p, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fileError("无法读取文件信息")
	}
	out := map[string]any{"path": p.Path, "size": info.Size(), "modified_at": info.ModTime().UTC(), "type": "binary"}
	actual, err := descriptorPath(f)
	if err != nil {
		return nil, fileError("无法核对文件位置")
	}
	if s.BackupDirectory != "" {
		backup, err := filepath.EvalSymlinks(s.BackupDirectory)
		if err == nil {
			backup, err = filepath.Abs(backup)
			if err != nil {
				return nil, fileError("无法核对备份目录")
			}
			rel, err := filepath.Rel(backup, actual)
			if err == nil && filepath.IsLocal(rel) {
				return out, nil
			}
		}
	}
	buf, err := io.ReadAll(io.LimitReader(f, maxFileText+utf8.UTFMax))
	if err != nil {
		return nil, fileError("无法读取文件")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	prefix := utf8Prefix(buf, 8<<10)
	if bytes.IndexByte(prefix, 0) >= 0 || !utf8.Valid(prefix) || bytes.HasPrefix(buf, []byte("PGDMP")) {
		if config, format, err := image.DecodeConfig(bytes.NewReader(buf)); err == nil {
			out["type"], out["format"], out["width"], out["height"] = "image", format, config.Width, config.Height
		}
		return out, nil
	}
	out["type"] = "text"
	content := string(utf8Prefix(buf, maxFileText))
	name := filepath.Base(actual)
	if p.Area == "deploy" || name == ".env" || strings.HasPrefix(name, ".env.") || (strings.Contains(name, "compose") && (strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml"))) {
		content = redactDeployment(content)
	}
	out["truncated"] = len(buf) > maxFileText || len(content) > maxFileText
	out["content"] = string(utf8Prefix([]byte(content), maxFileText))
	return out, nil
}

// 切在 UTF-8 字符边界，避免将跨越探测长度的汉字误判成二进制。
func utf8Prefix(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	start := n
	for start > 0 && n-start < utf8.UTFMax && !utf8.RuneStart(b[start]) {
		start--
	}
	if start < n {
		_, size := utf8.DecodeRune(b[start:])
		if start+size > n {
			return b[:start]
		}
	}
	return b[:n]
}
