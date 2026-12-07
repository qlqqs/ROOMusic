package stewardtools

import (
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

func TestStewardDeploymentRedaction(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		hidden      []string
		retained    []string
	}{
		{
			name: "dotenv",
			input: `ROOMUSIC_PASSWORD=synthetic-plain
export ROOMUSIC_SECRET='synthetic-export'
ROOMUSIC_API_KEY="synthetic-quoted\"value"
ROOMUSIC_TOKEN="synthetic-double-start
synthetic-double-body
synthetic-double-end"
ROOMUSIC_CREDENTIAL='synthetic-single-start
synthetic-single-end'
ROOMUSIC_DATABASE_URL=postgres://synthetic-user:synthetic-url-password@db/demo
ROOMUSIC_PORT=8080
ROOMUSIC_MUSIC_DIR='/music/My Albums'
`,
			hidden: []string{"synthetic-plain", "synthetic-export", "synthetic-quoted", "synthetic-double-start",
				"synthetic-double-body", "synthetic-double-end", "synthetic-single-start", "synthetic-single-end",
				"synthetic-url-password", "synthetic-user"},
			retained: []string{"ROOMUSIC_PASSWORD=[redacted]", "export ROOMUSIC_SECRET=[redacted]",
				"ROOMUSIC_API_KEY=[redacted]", "ROOMUSIC_TOKEN=[redacted]", "ROOMUSIC_CREDENTIAL=[redacted]",
				"ROOMUSIC_DATABASE_URL=[redacted]", "ROOMUSIC_PORT=8080", "ROOMUSIC_MUSIC_DIR='/music/My Albums'"},
		},
		{
			name: "compose",
			input: `services:
  app:
    environment:
      ROOMUSIC_PASSWORD: synthetic-mapping
      ROOMUSIC_LABEL: "Music Room"
  worker:
    environment:
      - ROOMUSIC_API_KEY=synthetic-list
      - "ROOMUSIC_TOKEN=synthetic-quoted-list"
      - ROOMUSIC_PORT=8080
      - ROOMUSIC_HTTP_URL=https://example.invalid/catalog
secrets:
  app_credentials:
    file: ./synthetic-secret-file
  external_config:
    name: synthetic-secret-block-name
networks:
  local:
    driver: bridge
`,
			hidden: []string{"synthetic-mapping", "synthetic-list", "synthetic-quoted-list",
				"./synthetic-secret-file", "synthetic-secret-block-name"},
			retained: []string{"ROOMUSIC_PASSWORD: [redacted]", "ROOMUSIC_LABEL: \"Music Room\"",
				"- ROOMUSIC_API_KEY=[redacted]", "- ROOMUSIC_PORT=8080", "- ROOMUSIC_HTTP_URL=https://example.invalid/catalog",
				"driver: bridge"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := redactDeployment(tc.input)
			for i, hidden := range tc.hidden {
				if strings.Contains(got, hidden) {
					t.Errorf("第 %d 个合成凭据未脱敏", i+1)
				}
			}
			lines := strings.Split(got, "\n")
			for _, line := range tc.retained {
				if !slices.ContainsFunc(lines, func(output string) bool { return strings.TrimLeft(output, " \t") == line }) {
					t.Errorf("缺少预期内容 %q", line)
				}
			}
		})
	}
}

func TestStewardMountInfo(t *testing.T) {
	sample := `39 25 0:37 /shares/Music\040Files /music\040library ro,nosuid shared:4 - nfs server:/My\040Share rw,vers=4
40 25 8:1 / /deploy rw,relatime - ext4 /dev/vda1 ro,errors=remount-ro
41 25 0:40 / /run rw,nosuid - tmpfs tmpfs rw,size=4096k
malformed line`
	want := []mount{
		{Point: "/music library", Root: "/shares/Music Files", Type: "nfs", Source: "server:/My Share", ReadOnly: true},
		{Point: "/deploy", Root: "/", Type: "ext4", Source: "/dev/vda1", ReadOnly: true},
		{Point: "/run", Root: "/", Type: "tmpfs", Source: "tmpfs"},
	}
	if got := parseMountInfo(sample); !reflect.DeepEqual(got, want) {
		t.Errorf("挂载解析得到 %+v，期望 %+v", got, want)
	}
}

func TestStewardProcessIdentity(t *testing.T) {
	got := processIdentity("Name:\troomusic\nUid:\t1002\t1002\t1002\t1002\nGid:\t1003\t1003\t1003\t1003\nGroups:\t1003 1050\nCapEff:\t0000008000000401\n")
	want := map[string]any{
		"uid":     []uint64{1002, 1002, 1002, 1002},
		"gid":     []uint64{1003, 1003, 1003, 1003},
		"groups":  []uint64{1003, 1050},
		"cap_eff": []string{"CAP_CHOWN", "CAP_NET_BIND_SERVICE", "CAP_BPF"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("进程身份得到 %v，期望 %v", got, want)
	}
}

func TestStewardRuntimeEnvironment(t *testing.T) {
	registry := newInstanceTestRegistry(t, &diagnostics.Service{})
	t.Run("环境变量脱敏", func(t *testing.T) {
		t.Setenv("ROOMUSIC_TEST_DIAGNOSTICS_SECRET", "synthetic-env-secret")
		t.Setenv("ROOMUSIC_TEST_DIAGNOSTICS_TOKEN", "synthetic-env-token")
		t.Setenv("ROOMUSIC_TEST_DIAGNOSTICS_URL", "postgres://synthetic-user:synthetic-password@db/demo")
		t.Setenv("ROOMUSIC_TEST_DIAGNOSTICS_LABEL", "music test label")
		t.Setenv("ROOMUSIC_TEST_DIAGNOSTICS_PATH", "/music/My Albums")
		t.Setenv("OTHER_TEST_DIAGNOSTICS", "ignored")
		raw, err := invokeInstanceTestTool(t, registry, "get_runtime_environment", map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Environment map[string]string `json:"environment"`
		}
		decodeInstanceTestJSON(t, raw, &result)
		for key, want := range map[string]string{
			"ROOMUSIC_TEST_DIAGNOSTICS_SECRET": "[redacted]",
			"ROOMUSIC_TEST_DIAGNOSTICS_TOKEN":  "[redacted]",
			"ROOMUSIC_TEST_DIAGNOSTICS_URL":    "[redacted]",
			"ROOMUSIC_TEST_DIAGNOSTICS_LABEL":  "music test label",
			"ROOMUSIC_TEST_DIAGNOSTICS_PATH":   "/music/My Albums",
		} {
			if result.Environment[key] != want {
				t.Errorf("环境变量 %s 未按约定返回", key)
			}
		}
		if _, found := result.Environment["OTHER_TEST_DIAGNOSTICS"]; found {
			t.Error("返回了与部署无关的环境变量")
		}
	})
	t.Run("只读目录探测", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root 可绕过目录模式位，需要以普通用户运行权限探测测试")
		}
		path := t.TempDir()
		if err := os.Chmod(path, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0700) })
		stamp := time.Unix(1_700_000_000, 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		before := instanceDirectoryState(t, path)
		raw, err := invokeInstanceTestTool(t, registry, "get_runtime_environment", map[string]any{"paths": []string{path}})
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Paths []struct {
				Path       string `json:"path"`
				Exists     bool   `json:"exists"`
				Readable   bool   `json:"readable"`
				Writable   *bool  `json:"writable"`
				Executable bool   `json:"executable"`
			} `json:"paths"`
		}
		decodeInstanceTestJSON(t, raw, &result)
		if len(result.Paths) != 1 {
			t.Fatalf("权限探测应返回一项，实际 %d", len(result.Paths))
		}
		access := result.Paths[0]
		if access.Path != path || !access.Exists || !access.Readable || access.Writable == nil || *access.Writable || !access.Executable {
			t.Error("只读目录应存在且可读、可进入、不可写")
		}
		if after := instanceDirectoryState(t, path); !before.ModTime().Equal(after.ModTime()) {
			t.Error("权限探测改动了目录的修改时间")
		}
	})
}

func instanceDirectoryState(t *testing.T, path string) fs.FileInfo {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		t.Fatalf("权限探测目录应为空，目录项数量 %d，错误 %v", len(entries), err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}
