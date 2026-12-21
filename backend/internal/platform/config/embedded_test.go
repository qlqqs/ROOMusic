package config

import (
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
