package library

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

// scopeFiles 在处理一个整理范围期间复用读过的目录和文件：平铺目录里每首散曲各成一个候选，
// 不复用时每个候选都会重读同一目录。读取错误同样保留，仍由每个候选各自记诊断。
type scopeFiles struct {
	directories map[string]directoryEntries
	logs        map[string]directoryEntries
	ripLogs     map[string]ripLogCheck
	listed      map[string]attachmentDirectory
	attachments map[string]attachmentRead
}

type directoryEntries struct {
	entries []os.DirEntry
	err     error
}

type ripLogCheck struct {
	matched bool
	err     error
}

type attachmentRead struct {
	files []ingest.Attachment
	err   error
}

func newScopeFiles() *scopeFiles {
	return &scopeFiles{directories: map[string]directoryEntries{}, logs: map[string]directoryEntries{},
		ripLogs: map[string]ripLogCheck{}, listed: map[string]attachmentDirectory{}, attachments: map[string]attachmentRead{}}
}

// reuseRead 返回本范围内已有的结果；cache 为空时直接读取。
func reuseRead[T any](cache map[string]T, key string, read func() T) T {
	if value, ok := cache[key]; ok {
		return value
	}
	value := read()
	if cache != nil {
		cache[key] = value
	}
	return value
}

// scopeCache 返回当前整理范围的复用结果；不在保存范围内时各映射为空，每次都重新读取。
func (root registeredRoot) scopeCache() scopeFiles {
	if root.files == nil {
		return scopeFiles{}
	}
	return *root.files
}

func (root registeredRoot) readDirectory(path string) ([]os.DirEntry, error) {
	path = filepath.Clean(path)
	result := reuseRead(root.scopeCache().directories, path, func() directoryEntries {
		entries, err := os.ReadDir(path)
		return directoryEntries{entries, err}
	})
	return result.entries, result.err
}

// readLogEntries 按文件名字节序返回目录直属的 .log 文件，不含目录和符号链接；签名与抓轨证据共用。
func (root registeredRoot) readLogEntries(path string) ([]os.DirEntry, error) {
	result := reuseRead(root.scopeCache().logs, filepath.Clean(path), func() directoryEntries {
		entries, err := root.readDirectory(path)
		var logs []os.DirEntry
		for _, entry := range entries {
			if strings.EqualFold(filepath.Ext(entry.Name()), ".log") && !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				logs = append(logs, entry)
			}
		}
		return directoryEntries{logs, err}
	})
	return result.entries, result.err
}

func (root registeredRoot) checkRipLog(path string) (bool, error) {
	result := reuseRead(root.scopeCache().ripLogs, path, func() ripLogCheck {
		matched, err := hasExplicitRipLogSignature(path)
		return ripLogCheck{matched, err}
	})
	return result.matched, result.err
}

func (root registeredRoot) listAttachments(dir string) attachmentDirectory {
	return reuseRead(root.scopeCache().listed, dir, func() attachmentDirectory { return listAttachments(root, dir) })
}

func (root registeredRoot) readAttachments(directory attachmentDirectory) ([]ingest.Attachment, error) {
	if len(directory.files) == 0 {
		return directory.read(root)
	}
	result := reuseRead(root.scopeCache().attachments, directory.path, func() attachmentRead {
		files, err := directory.read(root)
		return attachmentRead{files, err}
	})
	return result.files, result.err
}
