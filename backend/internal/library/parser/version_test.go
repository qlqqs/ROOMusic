package parser

import (
	"fmt"
	"strings"
	"testing"
)

func TestCacheVersionKnownExtensions(t *testing.T) {
	for _, extension := range []string{".flac", ".mp3", ".ogg", ".opus", ".wav", ".m4a", ".ape", ".wv", ".aif", ".aiff"} {
		t.Run(extension, func(t *testing.T) {
			version, ok := formatVersions[extension]
			if !ok || version < 1 {
				t.Fatalf("已支持格式 %s 没有有效的独立版本号", extension)
			}
			want := fmt.Sprintf("c%d.f%d", CommonVersion, version)
			if got := CacheVersion(extension); got != want {
				t.Fatalf("CacheVersion(%q) = %q，期望 %q", extension, got, want)
			}
		})
	}
}

func TestM4ACacheVersion(t *testing.T) {
	if got, want := CacheVersion(".m4a"), fmt.Sprintf("c%d.f2", CommonVersion); got != want {
		t.Errorf("CacheVersion(.m4a) = %q，期望 %q", got, want)
	}
}

func TestCacheVersionUnknownExtensions(t *testing.T) {
	for _, extension := range []string{"", ".unknown", ".aac", ".cue", "flac"} {
		t.Run(extension, func(t *testing.T) {
			if got := CacheVersion(extension); got != "" {
				t.Fatalf("CacheVersion(%q) = %q，未知格式不应进入缓存", extension, got)
			}
		})
	}
}

func TestCacheVersionCaseInsensitive(t *testing.T) {
	for _, extension := range []string{".flac", ".mp3", ".ogg", ".opus", ".wav", ".m4a", ".ape", ".wv", ".aif", ".aiff"} {
		for _, variant := range []string{strings.ToUpper(extension), strings.ToUpper(extension[:2]) + extension[2:]} {
			t.Run(variant, func(t *testing.T) {
				if got, want := CacheVersion(variant), CacheVersion(extension); got == "" || got != want {
					t.Fatalf("CacheVersion(%q) = %q，期望与小写扩展名相同的版本 %q", variant, got, want)
				}
			})
		}
	}
}

func TestCreditRoleCommonVersion(t *testing.T) {
	if CommonVersion < 2 {
		t.Fatalf("署名读取规则变更后 CommonVersion = %d，期望至少为 2 以失效旧解析缓存", CommonVersion)
	}
}

func TestIdentifiersCommonVersion(t *testing.T) {
	if CommonVersion < 4 {
		t.Fatalf("CommonVersion = %d，期望至少为扫描标识版本 4", CommonVersion)
	}
}
