package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestEmbeddedPostgresSocketDirectory(t *testing.T) {
	t.Setenv("ROOMUSIC_PG_BIN_DIR", "")
	const suffix = "/.s.PGSQL.5432"
	maximum := "/" + strings.Repeat("曲", (107-1-len(suffix))/len("曲"))
	maximum += strings.Repeat("x", 107-len(maximum+suffix))

	for _, tc := range []struct {
		name, directory, want, message string
	}{
		{name: "默认目录", want: "/tmp/roomusic-postgres"},
		{name: "相对路径", directory: "run/postgres", message: "必须是绝对路径"},
		{name: "107 字节", directory: maximum, want: maximum},
		{name: "108 字节", directory: maximum + "x", message: "不能超过 107 字节"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ROOMUSIC_PG_SOCKET_DIR", tc.directory)
			settings, err := LoadEmbeddedPostgres()
			if tc.message != "" {
				if err == nil || !strings.Contains(err.Error(), "ROOMUSIC_PG_SOCKET_DIR") || !strings.Contains(err.Error(), tc.message) {
					t.Fatalf("预期套接字配置错误 %q，实际 %v", tc.message, err)
				}
				return
			}
			if err != nil || settings.SocketDirectory != tc.want {
				t.Fatalf("套接字目录 = %q，错误 = %v，预期 %q", settings.SocketDirectory, err, tc.want)
			}
		})
	}
}

func TestDatabaseURLUsesConfiguredSocketDirectory(t *testing.T) {
	const directory = "/srv/Music Share/run"
	passwordFile := filepath.Join(t.TempDir(), "postgres_password")
	if err := os.WriteFile(passwordFile, []byte("synthetic-password\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROOMUSIC_DATABASE_URL", "")
	t.Setenv("ROOMUSIC_DB_PASSWORD_FILE", passwordFile)
	t.Setenv("ROOMUSIC_PG_SOCKET_DIR", directory)

	address, err := DatabaseURL()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := pgx.ParseConfig(address)
	if err != nil {
		t.Fatal("无法解析内置库 URL")
	}
	if settings.Host != directory {
		t.Errorf("连接的 Host = %q，预期 %q", settings.Host, directory)
	}
}

func TestDefaultSharedBuffers(t *testing.T) {
	const gib = 1 << 30
	for _, tc := range []struct {
		name        string
		total       uint64
		cgroupLimit string
		want        string
	}{
		{name: "16 GB", total: 16 * gib, want: "2048MB"},
		{name: "8 GB", total: 8 * gib, want: "1024MB"},
		{name: "4 GB", total: 4 * gib, want: "512MB"},
		{name: "按 MB 向下取整", total: 4*gib + 7<<20, want: "512MB"},
		{name: "1 GB 取下限", total: gib, want: "256MB"},
		{name: "64 GB 取上限", total: 64 * gib, want: "2048MB"},
		{name: "容器上限较小", total: 64 * gib, cgroupLimit: "4294967296\n", want: "512MB"},
		{name: "读不到内存信息", want: "512MB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := defaultSharedBuffers(func(path string) ([]byte, error) {
				switch {
				case path == "/proc/meminfo" && tc.total > 0:
					return fmt.Appendf(nil, "MemTotal: %d kB\n", tc.total/1024), nil
				case path == "/sys/fs/cgroup/memory.max" && tc.cgroupLimit != "":
					return []byte(tc.cgroupLimit), nil
				}
				return nil, fs.ErrNotExist
			})
			if got != tc.want {
				t.Fatalf("shared_buffers = %q，预期 %q", got, tc.want)
			}
		})
	}
}

func TestEmbeddedPostgresMemoryAndWALSettings(t *testing.T) {
	t.Setenv("ROOMUSIC_PG_BIN_DIR", "")
	t.Setenv("ROOMUSIC_PG_SOCKET_DIR", "")
	for _, tc := range []struct {
		name, sharedBuffers, maxWALSize, wantBuffers, wantWAL string
	}{
		{name: "环境变量为空", wantBuffers: defaultSharedBuffers(os.ReadFile), wantWAL: "4GB"},
		// 两个值都与默认取值不同，只能来自环境变量。
		{name: "环境变量优先", sharedBuffers: "3GB", maxWALSize: "1GB", wantBuffers: "3GB", wantWAL: "1GB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ROOMUSIC_PG_SHARED_BUFFERS", tc.sharedBuffers)
			t.Setenv("ROOMUSIC_PG_MAX_WAL_SIZE", tc.maxWALSize)
			settings, err := LoadEmbeddedPostgres()
			if err != nil {
				t.Fatal(err)
			}
			if settings.SharedBuffers != tc.wantBuffers || settings.MaxWALSize != tc.wantWAL {
				t.Fatalf("shared_buffers = %q、max_wal_size = %q，预期 %q、%q", settings.SharedBuffers, settings.MaxWALSize, tc.wantBuffers, tc.wantWAL)
			}
		})
	}
}
