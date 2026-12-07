package diagnostics

import (
	"bufio"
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
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
)

const (
	MaxDirectoryPage         = 2147483647
	MaxDirectoryPageSize     = 200
	defaultDirectoryPageSize = 50
	defaultFileLength        = 64 << 10
	MaxFileBytes             = 256 << 10
	maxFileLine              = maxLogFileSize
	fileHeaderLength         = 8 << 10
)

var errBinaryContent = errors.New("文件包含二进制内容")

type FileEntry struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified_at"`
	Mode     string    `json:"permissions"`
	UID      uint32    `json:"uid"`
	GID      uint32    `json:"gid"`
	Link     string    `json:"link_target,omitempty"`
}

func entryMetadata(info fs.FileInfo) FileEntry {
	kind := "other"
	switch {
	case info.IsDir():
		kind = "directory"
	case info.Mode().IsRegular():
		kind = "file"
	case info.Mode()&os.ModeSymlink != 0:
		kind = "symlink"
	}
	entry := FileEntry{Name: RedactCredentials(info.Name()), Type: kind, Size: info.Size(), Modified: info.ModTime().UTC(), Mode: info.Mode().String()}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		entry.UID, entry.GID = stat.Uid, stat.Gid
	}
	return entry
}

func (s *Service) ListFiles(ctx context.Context, path string, page, pageSize int) (any, error) {
	dir, err := s.fileAccess().open(path)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if !dir.info.IsDir() {
		return nil, errors.New("目标必须是目录")
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, errors.New("无法列出指定目录")
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	if page < 0 || page > MaxDirectoryPage || pageSize < 0 || pageSize > MaxDirectoryPageSize {
		return nil, errors.New("目录分页范围无效")
	}
	if page == 0 {
		page = 1
	}
	if pageSize == 0 {
		pageSize = defaultDirectoryPageSize
	}
	start := int(min(int64(len(entries)), int64(page-1)*int64(pageSize)))
	items := []FileEntry{}
	for _, entry := range entries[start:min(start+pageSize, len(entries))] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, errors.New("无法读取目录项")
		}
		item := entryMetadata(info)
		if item.Type == "symlink" {
			link, _ := os.Readlink(filepath.Join(path, entry.Name()))
			item.Link = RedactCredentials(link)
		}
		items = append(items, item)
	}
	return map[string]any{"path": RedactCredentials(path), "items": items, "pagination": map[string]int{"page": page, "page_size": pageSize, "total": len(entries)}}, nil
}

func utf8Range(data []byte, start, end int) (int, int) {
	for start < len(data) && !utf8.RuneStart(data[start]) {
		start++
	}
	for end > start && end < len(data) && !utf8.RuneStart(data[end]) {
		end--
	}
	return start, max(start, end)
}

func binaryHeader(data []byte) bool {
	_, end := utf8Range(data, 0, min(fileHeaderLength, len(data)))
	return bytes.IndexByte(data[:end], 0) >= 0 || !utf8.Valid(data[:end]) || bytes.HasPrefix(data, []byte("PGDMP"))
}

// walkLines 始终从行首屏蔽，原始偏移在凭据值或多行私钥中间时仍使用完整的屏蔽状态。
func walkLines(ctx context.Context, source io.Reader, visit func(int64, []byte, string) bool) error {
	reader := bufio.NewReaderSize(source, 32<<10)
	var redactor credentialLines
	var offset int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			full := bytes.Clone(line)
			for errors.Is(err, bufio.ErrBufferFull) {
				line, err = reader.ReadSlice('\n')
				if len(full)+len(line) > maxFileLine {
					return errors.New("单行超过诊断读取上限")
				}
				full = append(full, line...)
			}
			line = full
		}
		if err != nil && err != io.EOF {
			return errors.New("无法读取文件")
		}
		if len(line) > 0 {
			if bytes.IndexByte(line, 0) >= 0 || !utf8.Valid(line) {
				return errBinaryContent
			}
			text := redactor.line(string(bytes.TrimSuffix(line, []byte{'\n'})), true)
			if line[len(line)-1] == '\n' {
				text += "\n"
			}
			if !visit(offset, line, text) {
				return nil
			}
			offset += int64(len(line))
		}
		if err == io.EOF {
			return nil
		}
	}
}

func (s *Service) ReadFile(ctx context.Context, path string, offset int64, length int, tail bool) (any, error) {
	file, err := s.fileAccess().open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info := file.info
	if !info.Mode().IsRegular() {
		return nil, errors.New("目标必须是普通文件")
	}
	if length == 0 {
		length = defaultFileLength
	}
	if offset < 0 || length < 1 || length > MaxFileBytes {
		return nil, errors.New("文件读取范围无效")
	}
	out := map[string]any{"path": RedactCredentials(path), "type": "binary", "size": info.Size(), "modified_at": info.ModTime().UTC()}
	if file.metadataOnly {
		return out, nil
	}
	header := make([]byte, fileHeaderLength+utf8.UTFMax)
	n, err := file.ReadAt(header, 0)
	if err != nil && err != io.EOF {
		return nil, errors.New("无法读取文件")
	}

	if binaryHeader(header[:n]) {
		if config, format, err := image.DecodeConfig(io.LimitReader(file, defaultFileLength)); err == nil {
			out["type"], out["format"], out["width"], out["height"] = "image", format, config.Width, config.Height
		}
		return out, nil
	}
	if tail {
		offset = max(0, info.Size()-int64(length))
	}
	start := min(offset, info.Size())
	end := start + min(info.Size()-start, int64(length))
	content, start, end, err := readTextRange(ctx, file, start, end, length)
	if errors.Is(err, errBinaryContent) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out["type"], out["content"], out["offset"], out["length"], out["truncated"] = "text", content, start, end-start, start > 0 || end < info.Size()

	return out, nil
}

func readTextRange(ctx context.Context, file io.Reader, start, end int64, length int) (string, int64, int64, error) {
	var content strings.Builder
	if start < end {
		err := walkLines(ctx, file, func(pos int64, raw []byte, safe string) bool {
			next := pos + int64(len(raw))
			if start < next && end > pos {
				first, last := utf8Range(raw, int(max(start-pos, 0)), int(min(end-pos, int64(len(raw)))))
				if start >= pos {
					start = pos + int64(first)
				}
				if end <= next {
					end = pos + int64(last)
				}
				if first < last {
					content.WriteString(redactedRange(string(raw), safe, first, last))
				}
			}
			return next < end
		})
		if err != nil {
			return "", 0, 0, err
		}
	}
	safe := []byte(content.String())
	_, n := utf8Range(safe, 0, min(len(safe), length))
	return string(safe[:n]), start, end, nil
}

// 以原文件字节计数。部分读取跨过被替换的字节时，仍可看到前后落在窗口内的明文。
func redactedRange(raw, safe string, start, end int) string {
	if raw == safe {
		return safe[start:end]
	}
	if start == 0 && end == len(raw) {
		return safe
	}
	prefix := 0
	for prefix < min(len(raw), len(safe)) && raw[prefix] == safe[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < min(len(raw), len(safe))-prefix && raw[len(raw)-1-suffix] == safe[len(safe)-1-suffix] {
		suffix++
	}
	if end <= prefix {
		return safe[start:end]
	}
	if start >= len(raw)-suffix {
		return safe[len(safe)-len(raw)+start : len(safe)-len(raw)+end]
	}
	var out strings.Builder
	if start < prefix {
		out.WriteString(safe[start:prefix])
	}
	if start <= prefix && end >= len(raw)-suffix {
		out.WriteString(safe[prefix : len(safe)-suffix])
	} else {
		out.WriteString("[redacted]")
	}
	if end > len(raw)-suffix {
		out.WriteString(safe[len(safe)-suffix : len(safe)-len(raw)+end])
	}
	return out.String()
}
