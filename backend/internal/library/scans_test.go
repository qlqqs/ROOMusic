package library

import (
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func Test扫描诊断按请求语言显示(t *testing.T) {
	for _, tc := range []struct {
		kind, zh, en string
	}{
		{"root_empty", "目录是空的，可能还没挂载", "The directory is empty. It may not be mounted."},
		{"unsupported_cue", "CUE 文件无法安全处理", "The CUE file could not be processed safely."},
		{"incomplete_file", "文件不完整，可能还在下载", "The file is incomplete. It may still be downloading."},
		{"unknown", "扫描发现需要检查的问题", "The scan found an issue that needs review."},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			for locale, want := range map[i18n.Locale]string{i18n.ZhCN: tc.zh, i18n.En: tc.en} {
				if got := safeDiagnosticMessage(tc.kind, "合成扫描错误", locale); got != want {
					t.Errorf("%s 诊断 = %q，期望 %q", locale, got, want)
				}
			}
		})
	}
}

func TestScanDiagnosticProjectionDoesNotEchoStoredHostPaths(t *testing.T) {
	message := safeDiagnosticMessage("unsupported_cue", "open /srv/private/album.cue: permission denied", i18n.ZhCN)
	if strings.Contains(message, "/srv/private") {
		t.Fatalf("safe diagnostic message leaked a host path: %q", message)
	}
	if safeDiagnosticKind("../../private") != "unknown" {
		t.Fatal("unsafe diagnostic kind was exposed")
	}
}
