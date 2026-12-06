package library

import (
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func Test扫描诊断按请求语言显示(t *testing.T) {
	tests := []struct {
		kind, zh, en   string
		rootZh, rootEn string
	}{
		{
			kind:   "permission_error",
			zh:     "扫描发现需要检查的问题",
			en:     "The scan found an issue that needs review.",
			rootZh: "以 root 运行仍读不了这个文件。音乐在网络存储上时 root 可能被降权（如开了 root_squash 的 NFS），请把 PUID、PGID 改为音乐目录的属主。",
			rootEn: "The file can't be read even as root. If the music is on network storage, root may be squashed (for example NFS with root_squash). Set PUID and PGID to the owner of the music folder.",
		},
		{
			kind:   "walk_error",
			zh:     "文件夹读不了",
			en:     "The folder could not be read.",
			rootZh: "以 root 运行仍读不了这个文件夹。音乐在网络存储上时 root 可能被降权（如开了 root_squash 的 NFS），请把 PUID、PGID 改为音乐目录的属主。",
			rootEn: "The folder can't be read even as root. If the music is on network storage, root may be squashed (for example NFS with root_squash). Set PUID and PGID to the owner of the music folder.",
		},
		{
			kind:   "root_unavailable",
			zh:     "注册目录当前不可用",
			en:     "The registered music folder is unavailable.",
			rootZh: "注册目录当前不可用。如果它在网络存储上，以 root 运行时可能被降权（如开了 root_squash 的 NFS），请把 PUID、PGID 改为音乐目录的属主。",
			rootEn: "The registered music folder is unavailable. If it's on network storage, root may be squashed (for example NFS with root_squash). Set PUID and PGID to the owner of the music folder.",
		},
		{kind: "root_empty", zh: "目录是空的，可能还没挂载", en: "The directory is empty. It may not be mounted."},
		{kind: "unsupported_cue", zh: "CUE 文件无法安全处理", en: "The CUE file could not be processed safely."},
		{kind: "incomplete_file", zh: "文件不完整，可能还在下载", en: "The file is incomplete. It may still be downloading."},
		{kind: "unknown", zh: "扫描发现需要检查的问题", en: "The scan found an issue that needs review."},
	}

	for _, process := range []struct {
		name   string
		isRoot bool
	}{
		{name: "root", isRoot: true},
		{name: "非 root", isRoot: false},
	} {
		t.Run(process.name, func(t *testing.T) {
			previous := scanProcessIsRoot
			scanProcessIsRoot = process.isRoot
			t.Cleanup(func() { scanProcessIsRoot = previous })

			for _, tc := range tests {
				t.Run(tc.kind, func(t *testing.T) {
					zh, en := tc.zh, tc.en
					if process.isRoot && tc.rootZh != "" {
						zh, en = tc.rootZh, tc.rootEn
					}
					for locale, want := range map[i18n.Locale]string{i18n.ZhCN: zh, i18n.En: en} {
						if got := safeDiagnosticMessage(tc.kind, "合成扫描错误", locale); got != want {
							t.Errorf("%s 诊断 = %q，期望 %q", locale, got, want)
						}
					}
				})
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
