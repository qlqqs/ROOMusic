package reports

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

func TestCredentialProjections(t *testing.T) {
	const sample = `password="synthetic-start
synthetic-end"
api_key: |
  synthetic-indented
user=synthetic-user
标记 ` + "ghp_" + `synthetic0123456789abcdef
url https://demo:synthetic@host.invalid/db
` + "-----BEGIN " + `PRIVATE KEY-----
synthetic-pem
-----END PRIVATE KEY-----
文件，/srv/fixture.flac
专辑 Musical，music，music
reader@example.test`
	const ordinary = `[redacted]
[redacted]
[redacted]
[redacted]
[redacted]
标记 [redacted]
[redacted]
[redacted]
文件，/srv/fixture.flac
专辑 Musical，music，music
reader@example.test`
	const file = `password=[redacted]
[redacted]
api_key: [redacted]
[redacted]
[redacted]
标记 [redacted]
[redacted]
[redacted]
[redacted]
[redacted]
文件，/srv/fixture.flac
专辑 Musical，music，music
reader@example.test`
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(path, []byte(sample), 0600); err != nil {
		t.Fatal(err)
	}
	svc := diagnostics.Service{DataDirectory: dir}
	read, err := svc.ReadFile(t.Context(), path, 0, diagnostics.MaxFileBytes, false)
	if err != nil {
		t.Fatal(err)
	}
	ring := diagnostics.NewLogRing()
	logger := slog.New(diagnostics.NewHandler(slog.NewJSONHandler(ring.Output(io.Discard), nil), ring))
	ring.EnableFileLog(t.Context(), dir, logger)
	logger.Warn("synthetic", "context", sample)
	entries := ring.Recent(diagnostics.LogFilter{Detail: true})
	if len(entries) != 1 {
		t.Fatalf("日志数 = %d", len(entries))
	}
	disk, err := os.ReadFile(filepath.Join(dir, "logs", "roomusic.log"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct{ Context string }
	if err := json.Unmarshal(disk, &record); err != nil {
		t.Fatal(err)
	}

	clean, err := (&Service{}).redactor(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	public, err := diagnostics.PublicTextFilter([]string{"music"})
	if err != nil {
		t.Fatal(err)
	}
	published := strings.Replace(ordinary, "文件，/srv/fixture.flac\n专辑 Musical，music，music\nreader@example.test", "文件，[redacted]\n专辑 Musical，[redacted]，[redacted]\n[redacted]", 1)
	for _, tc := range []struct{ name, got, want string }{
		{"普通报告", clean(sample), ordinary},
		{"公开报告", public(sample), published},
		{"管理员详情", entries[0].Detail["context"], ordinary},
		{"持久日志", record.Context, ordinary},
		{"环境变量", diagnostics.RedactSetting("ROOMUSIC_LABEL", sample), ordinary},
		{"文件原始字节窗口", read.(map[string]any)["content"].(string), file},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("得到 %q，期望 %q", tc.got, tc.want)
			}
		})
	}
}
