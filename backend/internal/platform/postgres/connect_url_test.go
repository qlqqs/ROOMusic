package postgres

import (
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestParseConfigKeepsURLParameterValues(t *testing.T) {
	const base = "postgres://roomusic:secret@db.example:5433/library?sslmode=disable"
	for _, tc := range []struct {
		name, address, parameter, want string
		mode                           pgx.QueryExecMode
	}{
		{
			name:      "options with spaces",
			address:   base + "&options=-c%20statement_timeout%3D60000",
			parameter: "options", want: "-c statement_timeout=60000",
			mode: pgx.QueryExecModeDescribeExec,
		},
		{
			name:      "options with spaces and explicit exec mode",
			address:   base + "&options=-c%20statement_timeout%3D60000&default_query_exec_mode=cache_statement",
			parameter: "options", want: "-c statement_timeout=60000",
			mode: pgx.QueryExecModeCacheStatement,
		},
		{
			name:      "literal plus",
			address:   base + "&application_name=a%2Bb",
			parameter: "application_name", want: "a+b",
			mode: pgx.QueryExecModeDescribeExec,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings, err := parseConfig(tc.address)
			if err != nil {
				t.Fatal(err)
			}
			if got := settings.RuntimeParams[tc.parameter]; got != tc.want {
				t.Errorf("参数 %s = %q，期望 %q", tc.parameter, got, tc.want)
			}
			if settings.DefaultQueryExecMode != tc.mode {
				t.Errorf("执行模式 = %s，期望 %s", settings.DefaultQueryExecMode, tc.mode)
			}
		})
	}
}

func TestParseConfigAcceptsUnescapedAtInPassword(t *testing.T) {
	settings, err := parseConfig("postgres://roomusic:p@ss@db.example:5433/library?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if settings.Host != "db.example" || settings.Password != "p@ss" || settings.Database != "library" {
		t.Errorf("主机名、密码、库名 = %q、%q、%q，期望 db.example、p@ss、library", settings.Host, settings.Password, settings.Database)
	}
}

func TestPostgreSQLConnectPassesURLOptions(t *testing.T) {
	address, err := url.Parse(postgrestest.BaseURL(t))
	if err != nil {
		t.Fatal("无效的集成测试连接 URL")
	}
	// url.Values.Encode 会把空格写成 +，这里直接拼 %20。
	address.RawQuery += "&options=-c%20statement_timeout%3D60000"
	database, err := Connect(t.Context(), address.String())
	if err != nil {
		t.Fatalf("带 options 的地址连接失败：%v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	var timeout string
	if err := database.QueryRowContext(t.Context(), "SHOW statement_timeout").Scan(&timeout); err != nil {
		t.Fatal(err)
	}
	if timeout != "1min" {
		t.Errorf("SHOW statement_timeout=%s，期望 1min", timeout)
	}
}
