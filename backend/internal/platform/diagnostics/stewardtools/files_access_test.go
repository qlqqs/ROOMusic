package stewardtools

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestStewardFilePaginationAndRanges(t *testing.T) {
	data := t.TempDir()
	path := filepath.Join(data, "b.txt")
	for name, content := range map[string]string{
		"a.txt": "首项",
		"b.txt": "AB曲库CD\n",
		"c.txt": strings.Repeat("sample line\n", 24000),
	} {
		writeInstanceFixture(t, filepath.Join(data, name), content)
	}
	registry := newInstanceTestRegistry(t, &diagnostics.Service{DataDirectory: data})

	raw, err := invokeInstanceTestTool(t, registry, "list_files", map[string]any{"path": data, "page": 2, "page_size": 1})
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Items      []diagnostics.FileEntry
		Pagination map[string]int
	}
	decodeInstanceTestJSON(t, raw, &listed)
	if len(listed.Items) != 1 || listed.Items[0].Name != "b.txt" || listed.Items[0].Type != "file" ||
		listed.Pagination["page"] != 2 || listed.Pagination["page_size"] != 1 || listed.Pagination["total"] != 3 {
		t.Errorf("目录分页结果为 %s", raw)
	}

	for _, tc := range []struct {
		name, want                   string
		offset, length, start, bytes int
		tail                         bool
	}{
		{"任意偏移", "CD", 8, 2, 8, 2, false},
		{"起点落在字符内", "库", 3, 5, 5, 3, false},
		{"终点落在字符内", "B", 1, 3, 1, 1, false},
		{"末尾起点落在字符内", "CD\n", 0, 4, 8, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := invokeInstanceTestTool(t, registry, "read_file", map[string]any{
				"path": path, "offset": tc.offset, "length": tc.length, "tail": tc.tail,
			})
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Type, Content        string
				Offset, Length, Size int
				Truncated            bool
			}
			decodeInstanceTestJSON(t, raw, &got)
			if got.Type != "text" || got.Content != tc.want || !utf8.ValidString(got.Content) ||
				got.Offset != tc.start || got.Length != tc.bytes || got.Size != len("AB曲库CD\n") || !got.Truncated {
				t.Errorf("读取窗口为 %+v，期望偏移 %d、长度 %d、内容 %q", got, tc.start, tc.bytes, tc.want)
			}
		})
	}

	const maxLength = 256 << 10
	longPath := filepath.Join(data, "c.txt")
	raw, err = invokeInstanceTestTool(t, registry, "read_file", map[string]any{"path": longPath, "offset": 2, "length": maxLength})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Content        string
		Offset, Length int
		Truncated      bool
	}
	decodeInstanceTestJSON(t, raw, &got)
	if got.Offset != 2 || got.Length != maxLength || len(got.Content) != maxLength || !got.Truncated {
		t.Errorf("256 KiB 窗口返回偏移 %d、长度 %d、正文 %d 字节、截断 %t",
			got.Offset, got.Length, len(got.Content), got.Truncated)
	}
	for _, input := range []map[string]any{
		{"path": path, "length": maxLength + 1},
		{"path": path, "offset": -1},
	} {
		_, err := invokeInstanceTestTool(t, registry, "read_file", input)
		checkInstanceError(t, err, tool.CodeInvalidInput, "")
	}
}

func TestStewardFileSearchUsesRedactedTextAndContext(t *testing.T) {
	deploy := t.TempDir()
	path := filepath.Join(deploy, ".env")
	const secret = "synthetic-credential-value"
	writeInstanceFixture(t, path, "first\nsecond\nROOMUSIC_DB_PASSWORD="+secret+"\nNEEDLE=first\ncontext-a\ncontext-b\ncontext-c\nNEEDLE=second\n")
	writeInstanceFixture(t, filepath.Join(deploy, "other.txt"), "NEEDLE=other\n")
	registry := newInstanceTestRegistry(t, &diagnostics.Service{DeployDirectory: deploy})

	raw, err := invokeInstanceTestTool(t, registry, "read_file", map[string]string{"path": path})
	if err != nil || strings.Contains(string(raw), secret) || !strings.Contains(string(raw), "ROOMUSIC_DB_PASSWORD=[redacted]") {
		t.Fatalf("读取 .env 未屏蔽凭据，响应 %s，错误 %v", raw, err)
	}
	raw, err = invokeInstanceTestTool(t, registry, "search_files", map[string]any{
		"path": deploy, "pattern": "^NEEDLE=", "glob": ".env", "max_matches": 1, "context": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Matches []struct {
			Path, Text    string
			Line          int
			Before, After []string
		}
		Truncated bool
		Limit     string
	}
	decodeInstanceTestJSON(t, raw, &result)
	if len(result.Matches) != 1 || !result.Truncated || result.Limit != "matches" {
		t.Fatalf("搜索应在一个匹配后截断，得到 %s", raw)
	}
	match := result.Matches[0]
	if match.Path != path || match.Line != 4 || match.Text != "NEEDLE=first" ||
		!slices.Equal(match.Before, []string{"first", "second", "ROOMUSIC_DB_PASSWORD=[redacted]"}) ||
		!slices.Equal(match.After, []string{"context-a", "context-b", "context-c"}) {
		t.Errorf("搜索命中及上下文为 %+v", match)
	}
	raw, err = invokeInstanceTestTool(t, registry, "search_files", map[string]string{"path": path, "pattern": secret})
	if err != nil {
		t.Fatal(err)
	}
	decodeInstanceTestJSON(t, raw, &result)
	if len(result.Matches) != 0 || result.Truncated {
		t.Errorf("原始凭据不应参与匹配，得到 %s", raw)
	}
}

func TestStewardFileSearchValidatesMatchAndContextLimits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "many.txt")
	writeInstanceFixture(t, path, strings.Repeat("hit\n", 501))
	registry := newInstanceTestRegistry(t, &diagnostics.Service{DataDirectory: dir})
	raw, err := invokeInstanceTestTool(t, registry, "search_files", map[string]any{
		"path": path, "pattern": "^hit$", "max_matches": 500,
	})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Matches   []struct{ Line int }
		Truncated bool
		Limit     string
	}
	decodeInstanceTestJSON(t, raw, &result)
	if !result.Truncated || result.Limit != "matches" || len(result.Matches) != 500 ||
		result.Matches[0].Line != 1 || result.Matches[499].Line != 500 {
		t.Fatalf("搜索 501 行后的截断=%t、原因=%q、匹配数=%d", result.Truncated, result.Limit, len(result.Matches))
	}
	for key, value := range map[string]int{"max_matches": 501, "context": 4} {
		_, err := invokeInstanceTestTool(t, registry, "search_files", map[string]any{"path": path, "pattern": "^hit$", key: value})
		checkInstanceError(t, err, tool.CodeInvalidInput, key)
	}
}

func TestStewardFileSearchHonorsFileAccess(t *testing.T) {
	tmp := t.TempDir()
	data, deploy, outside := filepath.Join(tmp, "instance"), filepath.Join(tmp, "deploy"), filepath.Join(tmp, "outside")
	instanceKey := filepath.Join(data, "steward", "instance.key")
	protected := []string{outside, instanceKey}
	for _, dir := range []string{"secrets", "postgres", "data", "backups"} {
		protected = append(protected, filepath.Join(deploy, dir))
	}
	for i, path := range protected {
		if path != instanceKey {
			path = filepath.Join(path, "private.txt")
		}
		writeInstanceFixture(t, path, fmt.Sprintf("private-fixture-%d\n", i))
	}
	writeInstanceFixture(t, filepath.Join(data, "visible.txt"), "public fixture\n")
	writeInstanceFixture(t, filepath.Join(data, "binary.bin"), "private-fixture-binary\x00")
	link := filepath.Join(data, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	registry := newInstanceTestRegistry(t, &diagnostics.Service{DataDirectory: data, DeployDirectory: deploy, InstanceKeyPath: instanceKey})
	for _, path := range append(protected, link) {
		raw, err := invokeInstanceTestTool(t, registry, "search_files", map[string]string{"path": path, "pattern": "private-fixture"})
		checkInstanceError(t, err, tool.CodeInvalidInput, "")
		if len(raw) != 0 {
			t.Errorf("搜索受保护路径 %q 返回了输出", path)
		}
	}
	for _, path := range []string{outside, link} {
		_, err := invokeInstanceTestTool(t, registry, "list_files", map[string]string{"path": path})
		checkInstanceError(t, err, tool.CodeInvalidInput, "")
	}
	for _, path := range []string{data, deploy} {
		raw, err := invokeInstanceTestTool(t, registry, "search_files", map[string]string{"path": path, "pattern": "private-fixture"})
		if err != nil {
			t.Fatal(err)
		}
		var result struct{ Matches []any }
		decodeInstanceTestJSON(t, raw, &result)
		if result.Matches == nil || len(result.Matches) != 0 {
			t.Errorf("递归搜索 %q 返回受保护内容：%s", path, raw)
		}
	}
	raw, err := invokeInstanceTestTool(t, registry, "read_file", map[string]any{
		"path": filepath.Join(data, "binary.bin"), "offset": 2, "length": 6,
	})
	if err != nil {
		t.Fatal(err)
	}
	var metadata map[string]any
	decodeInstanceTestJSON(t, raw, &metadata)
	if len(metadata) != 4 || metadata["type"] != "binary" || metadata["size"] != float64(len("private-fixture-binary\x00")) {
		t.Errorf("二进制读取应只返回元数据，得到 %s", raw)
	}
}
