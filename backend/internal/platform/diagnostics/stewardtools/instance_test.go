package stewardtools

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func newInstanceTestRegistry(t *testing.T, service *diagnostics.Service) *tool.Registry {
	t.Helper()
	registry := tool.NewRegistry()
	for _, definition := range StewardTools(service) {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

func invokeInstanceTestTool(t *testing.T, registry *tool.Registry, name string, input any) (json.RawMessage, error) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	result, err := registry.Invoke(t.Context(), caller, name, raw)
	return result.Output, err
}

func decodeInstanceTestJSON(t *testing.T, raw json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("解析工具输出：%v", err)
	}
}

func checkInstanceError(t *testing.T, err error, code tool.ErrorCode, message string) {
	t.Helper()
	var toolErr *tool.Error
	if !errors.As(err, &toolErr) || toolErr.Code != code || !strings.Contains(toolErr.Message, message) {
		t.Errorf("收到 %v，期望工具错误码 %s、消息包含 %q", err, code, message)
	}
}

func writeInstanceFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestStewardInstanceDataFiles(t *testing.T) {
	tmp := t.TempDir()
	data := filepath.Join(tmp, "data")
	outside := filepath.Join(tmp, "outside.txt")
	key := filepath.Join(data, "steward", "instance.key")
	const keyContent = "synthetic-instance-key"
	const binary = "synthetic\x00binary"
	longText := strings.Repeat("曲", (64<<10)/len("曲")+5)
	writeInstanceFixture(t, outside, "synthetic outside")
	writeInstanceFixture(t, key, keyContent)
	writeInstanceFixture(t, filepath.Join(data, "binary.bin"), binary)
	writeInstanceFixture(t, filepath.Join(data, "long.txt"), longText)
	backup := filepath.Join(data, "backups")
	writeInstanceFixture(t, filepath.Join(backup, "fixture.dump"), "PGDMP\x00synthetic")
	for _, link := range []struct {
		name, target string
		create       func(string, string) error
	}{
		{"outside-link.txt", "../outside.txt", os.Symlink},
		{"key-link.txt", "steward/instance.key", os.Symlink},
		{"key-hard-link.txt", key, os.Link},
		{"broken-link.txt", "missing.txt", os.Symlink},
	} {
		if err := link.create(link.target, filepath.Join(data, link.name)); err != nil {
			t.Fatal(err)
		}
	}
	registry := newInstanceTestRegistry(t, &diagnostics.Service{DataDirectory: data, BackupDirectory: backup, InstanceKeyPath: key})
	for _, tc := range []struct{ name, path string }{
		{"上级路径", "../outside.txt"},
		{"绝对路径", outside},
		{"外部软链接", "outside-link.txt"},
		{"密钥软链接", "key-link.txt"},
		{"密钥硬链接", "key-hard-link.txt"},
		{"无效软链接", "broken-link.txt"},
		{"密钥原路径", "steward/instance.key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if !filepath.IsAbs(path) {
				path = filepath.Join(data, path)
			}
			raw, err := invokeInstanceTestTool(t, registry, "read_file", map[string]string{"path": path})
			checkInstanceError(t, err, tool.CodeInvalidInput, "")
			if len(raw) != 0 {
				t.Error("受保护文件返回了输出")
			}
		})
	}
	t.Run("密钥目录项可见", func(t *testing.T) {
		raw, err := invokeInstanceTestTool(t, registry, "list_files", map[string]string{"path": filepath.Join(data, "steward")})
		if err != nil {
			t.Fatal(err)
		}
		var listing struct {
			Items []diagnostics.FileEntry `json:"items"`
		}
		decodeInstanceTestJSON(t, raw, &listing)
		if len(listing.Items) != 1 || listing.Items[0].Name != "instance.key" ||
			listing.Items[0].Size != int64(len(keyContent)) || listing.Items[0].Type != "file" {
			t.Errorf("实例密钥目录项：%+v", listing.Items)
		}
		if strings.Contains(string(raw), keyContent) {
			t.Error("目录项含实例密钥正文")
		}
	})
	for _, tc := range []struct {
		path string
		size int
	}{
		{"binary.bin", len(binary)},
		{"backups/fixture.dump", len("PGDMP\x00synthetic")},
	} {
		t.Run(tc.path, func(t *testing.T) {
			raw, err := invokeInstanceTestTool(t, registry, "read_file", map[string]string{"path": filepath.Join(data, tc.path)})
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			decodeInstanceTestJSON(t, raw, &fields)
			var size int
			decodeInstanceTestJSON(t, fields["size"], &size)
			if len(fields) != 4 || fields["content"] != nil || string(fields["type"]) != `"binary"` ||
				string(fields["path"]) != "\""+filepath.Join(data, tc.path)+"\"" || fields["modified_at"] == nil || size != tc.size {
				t.Fatalf("非文本文件应只返回路径、大小、时间、类型，得到 %v", fields)
			}
		})
	}
	t.Run("长文本", func(t *testing.T) {
		raw, err := invokeInstanceTestTool(t, registry, "read_file", map[string]string{"path": filepath.Join(data, "long.txt")})
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Type      string `json:"type"`
			Content   string `json:"content"`
			Size      int    `json:"size"`
			Truncated bool   `json:"truncated"`
		}
		decodeInstanceTestJSON(t, raw, &result)
		const limit = 64 << 10
		expectedBytes := limit / len("曲") * len("曲")
		if result.Type != "text" || result.Size != len(longText) || !result.Truncated ||
			!utf8.ValidString(result.Content) || result.Content != longText[:expectedBytes] {
			t.Errorf("长文本返回 type=%q、size=%d、truncated=%t、正文字节数=%d",
				result.Type, result.Size, result.Truncated, len(result.Content))
		}
	})
}

func TestStewardInstanceDeployFiles(t *testing.T) {
	deploy := t.TempDir()
	const compose = `services:
  roomusic:
    environment:
      ROOMUSIC_PORT: "8080"
      ROOMUSIC_DB_PASSWORD: synthetic-compose-password
`
	writeInstanceFixture(t, filepath.Join(deploy, "compose.yaml"), compose)
	for _, dir := range []string{"secrets", "postgres", "data", "backups"} {
		writeInstanceFixture(t, filepath.Join(deploy, dir, "nested", "fixture.txt"), "synthetic reserved content")
	}
	registry := newInstanceTestRegistry(t, &diagnostics.Service{DeployDirectory: deploy})

	for _, dir := range []string{"secrets", "postgres", "data", "backups"} {
		t.Run(dir, func(t *testing.T) {
			for _, path := range []string{dir, dir + "/nested"} {
				_, err := invokeInstanceTestTool(t, registry, "list_files", map[string]string{"path": filepath.Join(deploy, path)})
				checkInstanceError(t, err, tool.CodeInvalidInput, "禁止")
			}
			_, err := invokeInstanceTestTool(t, registry, "read_file", map[string]string{"path": filepath.Join(deploy, dir, "nested", "fixture.txt")})
			checkInstanceError(t, err, tool.CodeInvalidInput, "禁止")
		})
	}
	t.Run("compose 可读且脱敏", func(t *testing.T) {
		raw, err := invokeInstanceTestTool(t, registry, "read_file", map[string]string{"path": filepath.Join(deploy, "compose.yaml")})
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Content   string `json:"content"`
			Type      string `json:"type"`
			Truncated bool   `json:"truncated"`
		}
		decodeInstanceTestJSON(t, raw, &result)
		if result.Type != "text" || result.Truncated ||
			!strings.Contains(result.Content, `ROOMUSIC_PORT: "8080"`) ||
			!strings.Contains(result.Content, "ROOMUSIC_DB_PASSWORD: [redacted]") ||
			strings.Contains(result.Content, "synthetic-compose-password") {
			t.Error("compose.yaml 应保留普通配置并屏蔽密码")
		}
	})
	t.Run("未配置部署目录", func(t *testing.T) {
		registry := newInstanceTestRegistry(t, &diagnostics.Service{})
		for _, name := range []string{"list_files", "read_file"} {
			_, err := invokeInstanceTestTool(t, registry, name, map[string]string{"path": filepath.Join(deploy, "compose.yaml")})
			checkInstanceError(t, err, tool.CodeInvalidInput, "禁止")
		}
	})
}
