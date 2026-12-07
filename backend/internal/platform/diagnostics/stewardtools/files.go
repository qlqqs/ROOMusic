package stewardtools

import (
	"context"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type listInput struct {
	Path     string
	Page     int
	PageSize int `json:"page_size"`
}

type readInput struct {
	Path   string
	Offset int64
	Length int
	Tail   bool
}

func fileTools(s *diagnostics.Service) []tool.Definition {
	const path = objectSchema + `"path":{"type":"string","minLength":1,"maxLength":4096}`
	listSchema := fmt.Sprintf(path+`,"page":{"type":"integer","minimum":1,"maximum":%d},`+
		`"page_size":{"type":"integer","minimum":1,"maximum":%d}},"required":["path"]}`, diagnostics.MaxDirectoryPage, diagnostics.MaxDirectoryPageSize)
	list := instanceTool("list_files", "List a directory in the instance data or deployment root by absolute path, including metadata and symlink targets.",
		listSchema, func(ctx context.Context, p listInput) (any, error) {
			return diagnosticInputResult(s.ListFiles(ctx, p.Path, p.Page, p.PageSize))
		})
	readSchema := fmt.Sprintf(path+`,"offset":{"type":"integer","minimum":0},`+
		`"length":{"type":"integer","minimum":1,"maximum":%d},"tail":{"type":"boolean"}},"required":["path"]}`, diagnostics.MaxFileBytes)
	read := instanceTool("read_file", "Read a redacted UTF-8 range of an instance data or deployment file. Offsets and lengths are bytes. Binary files return metadata.",
		readSchema, func(ctx context.Context, p readInput) (any, error) {
			return diagnosticInputResult(s.ReadFile(ctx, p.Path, p.Offset, p.Length, p.Tail))
		})
	searchSchema := fmt.Sprintf(path+`,"pattern":{"type":"string","minLength":1,"maxLength":4096},"glob":{"type":"string","maxLength":512},`+
		`"max_matches":{"type":"integer","minimum":1,"maximum":%d},"context":{"type":"integer","minimum":0,"maximum":%d}},"required":["path","pattern"]}`, diagnostics.MaxSearchMatches, diagnostics.MaxSearchContext)
	search := instanceTool("search_files", "Search redacted text in an instance file or directory. Use an RE2 pattern and an optional filename glob. Line numbers start at 1.",
		searchSchema, func(ctx context.Context, p diagnostics.SearchOptions) (any, error) {
			return diagnosticInputResult(s.SearchFiles(ctx, p))
		})
	// 保留整个读取窗口或搜索结果经 JSON 字符串转义所需的空间。
	const encodedFileLimit = 6*diagnostics.MaxFileBytes + 4096
	read.MaxOutputBytes, search.MaxOutputBytes = encodedFileLimit, encodedFileLimit
	return []tool.Definition{list, read, search}
}
