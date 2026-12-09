package httpapi

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/ptp"
)

const (
	diagnosticsPath       = "/api/v1/admin/diagnostics"
	diagnosticsTestOrigin = "http://roomusic.test"
	diagnosticsRequestID  = "diagnostics-test-request"
	adminSession          = "synthetic-admin-session"
	memberSession         = "synthetic-member-session"
	memberID              = "10000000-0000-4000-8000-000000000002"
)

func TestAdminDiagnosticsAuthorization(t *testing.T) {
	fixture := newDiagnosticsFixture(t)
	for _, tc := range []struct {
		name, session string
		status        int
		code          string
	}{
		{"anonymous", "", http.StatusUnauthorized, "unauthorized"},
		{"member", memberSession, http.StatusForbidden, "forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := fixture.serve(diagnosticsRequest(t, http.MethodGet, diagnosticsPath, tc.session, ""))
			requireDiagnosticsError(t, response, tc.status, tc.code)
		})
	}
}

func TestAdminDiagnosticsPTP(t *testing.T) {
	local := ptp.Status{ClockID: 17, Reason: "permission_denied"}
	fixture := newDiagnosticsFixtureWithClock(t, &diagnosticsPTPClock{local: local})
	for _, tc := range []struct {
		name, session, query string
		status               int
		code                 string
		want                 ptp.Status
	}{
		{name: "本机", session: adminSession, status: http.StatusOK, want: local},
		{name: "局域网对端", session: adminSession, query: "?peer=192.168.44.2", status: http.StatusOK},
		{name: "未登录", status: http.StatusUnauthorized, code: "unauthorized"},
		{name: "普通成员", session: memberSession, status: http.StatusForbidden, code: "forbidden"},
		{name: "空对端", session: adminSession, query: "?peer=", status: http.StatusBadRequest, code: "invalid_peer"},
		{name: "公网", session: adminSession, query: "?peer=8.8.8.8", status: http.StatusBadRequest, code: "invalid_peer"},
		{name: "IPv6", session: adminSession, query: "?peer=fd00::2", status: http.StatusBadRequest, code: "invalid_peer"},
		{name: "乱码", session: adminSession, query: "?peer=%E4%B9%B1%21%3F", status: http.StatusBadRequest, code: "invalid_peer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := fixture.serve(diagnosticsRequest(t, http.MethodGet, diagnosticsPath+"/ptp"+tc.query, tc.session, ""))
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q，期望 no-store", got)
			}
			if tc.code != "" {
				requireDiagnosticsError(t, response, tc.status, tc.code)
				return
			}
			if response.Code != tc.status || response.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("PTP 诊断返回 HTTP %d，响应头 %v，正文 %s", response.Code, response.Header(), response.Body)
			}
			var got ptp.Status
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got != tc.want {
				t.Fatalf("时钟快照 = %+v，解码错误 = %v，期望 %+v", got, err, tc.want)
			}
		})
	}
}

type diagnosticsPTPClock struct {
	ptp.Clock
	local ptp.Status
}

func (clock *diagnosticsPTPClock) Status() ptp.Status { return clock.local }

func TestAdminDiagnosticsExport(t *testing.T) {
	fixture := newDiagnosticsFixture(t)
	fixture.service.DataDirectory = t.TempDir()
	fixture.service.BackupDirectory = t.TempDir()
	logger := slog.New(diagnostics.NewHandler(slog.NewJSONHandler(io.Discard, nil), fixture.service.Logs))
	logger.Warn("synthetic diagnostic warning", "count", 1)
	logger.Error("synthetic diagnostic error", "count", 2)
	for i := range 205 {
		logger.Info("synthetic diagnostic log", "count", i)
	}

	response := fixture.serve(diagnosticsRequest(t, http.MethodGet, diagnosticsPath, adminSession, ""))
	body := readDiagnosticsExport(t, response)
	if len(body.Disks) != 2 {
		t.Fatalf("disks 有 %d 项，期望数据和备份目录", len(body.Disks))
	}
	directories := map[string]string{"data": fixture.service.DataDirectory, "backup": fixture.service.BackupDirectory}
	for _, disk := range body.Disks {
		directory, ok := directories[disk.Kind]
		if !ok || disk.Name != filepath.Base(directory) || disk.TotalBytes == nil || disk.AvailableBytes == nil || disk.ErrorCode != "" {
			t.Errorf("磁盘信息不符：%+v", disk)
		}
		delete(directories, disk.Kind)
	}
	if len(body.Logs) != 100 {
		t.Fatalf("logs 有 %d 条，期望 100 条", len(body.Logs))
	}
	for i, record := range body.Logs {
		if want := float64(204 - i); record.Fields["count"] != want || record.Time.IsZero() || record.Level != "INFO" {
			t.Fatalf("logs[%d] = %+v，期望 count=%v、时间和 INFO 级别", i, record, want)
		}
	}
	if len(body.ProblemLogs) != 2 {
		t.Fatalf("problem_logs 有 %d 条，期望保留较早的 WARN 和 ERROR", len(body.ProblemLogs))
	}
	for i, want := range []string{"ERROR", "WARN"} {
		if record := body.ProblemLogs[i]; record.Level != want || record.Fields["count"] != float64(2-i) {
			t.Errorf("problem_logs[%d] = %+v，期望级别 %s、count=%d", i, record, want, 2-i)
		}
	}
}

func TestAdminDiagnosticsFeatureUnavailable(t *testing.T) {
	fixture := newDiagnosticsFixture(t)
	fixture.service.Features = func(context.Context) (any, error) {
		return map[string]any{"proxy": nil, "insights": map[string]bool{"enabled": true}},
			diagnostics.FeatureErrors{"features_proxy_unavailable"}
	}

	response := fixture.serve(diagnosticsRequest(t, http.MethodGet, diagnosticsPath, adminSession, ""))
	body := readDiagnosticsExport(t, response)
	if got := string(body.Features["proxy"]); got != "null" {
		t.Errorf("features.proxy = %q，期望显式 null", got)
	}
	if got := string(body.Features["insights"]); got != `{"enabled":true}` {
		t.Errorf("features.insights = %q，期望保留可用的设置", got)
	}
	if want := []string{"database_unavailable", "features_proxy_unavailable"}; !slices.Equal(body.Status.Errors, want) {
		t.Errorf("status.errors = %v，期望 %v", body.Status.Errors, want)
	}
}

func TestReleaseGroupDiagnosticsRoute(t *testing.T) {
	fixture := newDiagnosticsFixture(t)
	const groupID = "10000000-0000-4000-8000-000000000005"
	for _, tc := range []struct {
		name, session, code string
		status              int
		reportErr           error
	}{
		{"anonymous", "", "unauthorized", http.StatusUnauthorized, nil},
		{"member", memberSession, "forbidden", http.StatusForbidden, nil},
		{"not found", adminSession, "not_found", http.StatusNotFound, diagnostics.ErrNotFound},
		{"invalid", adminSession, "invalid_id", http.StatusBadRequest, diagnostics.ErrInvalid},
		{"success", adminSession, "", http.StatusOK, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture.service.ReleaseGroupReport = func(_ context.Context, id string) (any, error) {
				if tc.session != adminSession {
					t.Fatal("鉴权拒绝后仍读取了专辑报告")
				}
				if id != groupID {
					t.Errorf("报告收到组 ID %q，期望 %q", id, groupID)
				}
				if tc.reportErr != nil {
					return nil, fmt.Errorf("synthetic report error: %w", tc.reportErr)
				}
				return map[string]string{"group_id": id}, nil
			}
			response := fixture.serve(diagnosticsRequest(t, http.MethodGet, diagnosticsPath+"/release-groups/"+groupID, tc.session, ""))
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q，期望 no-store", got)
			}
			if tc.code != "" {
				requireDiagnosticsError(t, response, tc.status, tc.code)
				return
			}
			if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("专辑报告返回 HTTP %d，响应头 %v，正文 %s", response.Code, response.Header(), response.Body)
			}
			var report map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &report); err != nil || report["group_id"] != groupID {
				t.Fatalf("专辑报告 = %v，解码错误 = %v", report, err)
			}
		})
	}
}

func TestAdminDiagnosticsDiskListUnavailable(t *testing.T) {
	fixture := newDiagnosticsFixture(t)
	const privateError = "synthetic disk error /private/music"
	fixture.service.MusicDirectories = func(context.Context) ([]diagnostics.Directory, error) {
		return nil, errors.New(privateError)
	}

	response := fixture.serve(diagnosticsRequest(t, http.MethodGet, diagnosticsPath, adminSession, ""))
	body := readDiagnosticsExport(t, response)
	if body.Disks == nil || len(body.Disks) != 0 || body.Logs == nil || len(body.Logs) != 0 {
		t.Fatalf("期望 disks 和 logs 都是空数组，得到 disks=%#v logs=%#v", body.Disks, body.Logs)
	}
	if !slices.Contains(body.Status.Errors, "disk_unavailable") || !slices.Contains(body.Status.Errors, "database_unavailable") {
		t.Errorf("status.errors = %v，期望保留数据库错误并追加磁盘错误", body.Status.Errors)
	}
	if strings.Contains(response.Body.String(), privateError) {
		t.Error("诊断导出泄露磁盘错误原文")
	}
}

func TestAdminDiagnosticsCanceledSystemStatus(t *testing.T) {
	fixture := newDiagnosticsFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fixture.service.Database = openDiagnosticsTestDB(t, diagnosticsTestDB{ping: func(pingCtx context.Context) error {
		// 会话校验完成、系统状态开始探测数据库时取消请求。
		cancel()
		return pingCtx.Err()
	}})

	request := diagnosticsRequest(t, http.MethodGet, diagnosticsPath, adminSession, "").WithContext(ctx)
	response := fixture.serve(request)
	detail := requireDiagnosticsError(t, response, http.StatusServiceUnavailable, "diagnostics_unavailable")
	if detail.Message != "暂时无法加载诊断信息。" {
		t.Errorf("诊断不可用错误消息 = %q", detail.Message)
	}
}

type diagnosticsExport struct {
	GeneratedAt string                     `json:"generated_at"`
	Status      *diagnostics.Status        `json:"status"`
	Disks       []diagnostics.DiskUsage    `json:"disks"`
	Features    map[string]json.RawMessage `json:"features"`
	ProblemLogs []diagnostics.LogRecord    `json:"problem_logs"`
	Logs        []diagnostics.LogRecord    `json:"logs"`
}

func readDiagnosticsExport(t *testing.T, response *httptest.ResponseRecorder) diagnosticsExport {
	t.Helper()
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("诊断导出返回 HTTP %d，响应头 %v，正文 %s", response.Code, response.Header(), response.Body)
	}
	var body diagnosticsExport
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339, body.GeneratedAt); err != nil || !strings.HasSuffix(body.GeneratedAt, "Z") {
		t.Errorf("generated_at = %q，期望 RFC 3339 UTC", body.GeneratedAt)
	}
	if body.Status == nil || body.Status.Build["version"] == "" || body.Status.StartedAt.IsZero() || body.Status.Errors == nil {
		t.Fatalf("status 缺少系统状态字段：%+v", body.Status)
	}
	return body
}

func requireDiagnosticsError(t *testing.T, response *httptest.ResponseRecorder, status int, code string) httpserver.APIErrorDetail {
	t.Helper()
	if response.Code != status || response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("期望 HTTP %d JSON，得到 HTTP %d，响应头 %v，正文 %s", status, response.Code, response.Header(), response.Body)
	}
	var body httpserver.APIError
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != code || body.Error.Message == "" || body.RequestID != diagnosticsRequestID || response.Header().Get("X-Request-ID") != body.RequestID {
		t.Errorf("错误信封为 %+v，期望错误码 %q、错误消息和请求 ID %q", body, code, diagnosticsRequestID)
	}
	return body.Error
}

type diagnosticsFixture struct {
	handler http.Handler
	service *diagnostics.Service
}

func newDiagnosticsFixture(t *testing.T) diagnosticsFixture {
	t.Helper()
	return newDiagnosticsFixtureWithClock(t, nil)
}

func newDiagnosticsFixtureWithClock(t *testing.T, clock ptpSource) diagnosticsFixture {
	t.Helper()
	member := identity.User{ID: memberID, Username: "member", Role: "user"}
	sessions := map[string]identity.User{
		adminSession:  {ID: "10000000-0000-4000-8000-000000000001", Username: "admin", Role: "admin"},
		memberSession: member,
	}
	hashedSessions := make(map[string]identity.User, len(sessions))
	for token, user := range sessions {
		hashedSessions[string(identity.HashSessionToken(token))] = user
	}
	db := openDiagnosticsTestDB(t, diagnosticsTestDB{sessions: hashedSessions})
	discard := slog.New(slog.NewJSONHandler(io.Discard, nil))
	guard := identity.NewGuardWithSameHost(db).WithLogger(discard)
	service := &diagnostics.Service{
		Features:  func(context.Context) (any, error) { return nil, nil },
		StartedAt: time.Now(),
		Logs:      diagnostics.NewLogRing(),
		MusicDirectories: func(context.Context) ([]diagnostics.Directory, error) {
			return nil, nil
		},
	}
	mux := http.NewServeMux()
	Register(mux, guard, service, nil, nil, clock)
	return diagnosticsFixture{handler: httpserver.Middleware(discard, mux), service: service}
}

func (f diagnosticsFixture) serve(request *http.Request) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	return response
}

func diagnosticsRequest(t *testing.T, method, path, session, body string) *http.Request {
	request := httptest.NewRequestWithContext(t.Context(), method, diagnosticsTestOrigin+path, strings.NewReader(body))
	request.Header.Set("X-Request-ID", diagnosticsRequestID)
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", diagnosticsTestOrigin)
	}
	if session != "" {
		request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: session})
	}
	return request
}

// diagnosticsTestDB 在不连接外部数据库的情况下提供会话查询和状态探测替身。
type diagnosticsTestDB struct {
	sessions map[string]identity.User
	ping     func(context.Context) error
}

func openDiagnosticsTestDB(t *testing.T, connector diagnosticsTestDB) *sql.DB {
	t.Helper()
	db := sql.OpenDB(connector)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func (db diagnosticsTestDB) Connect(context.Context) (driver.Conn, error) {
	return diagnosticsTestConn{db}, nil
}

func (db diagnosticsTestDB) Driver() driver.Driver { return db }

func (db diagnosticsTestDB) Open(string) (driver.Conn, error) {
	return db.Connect(context.Background())
}

type diagnosticsTestConn struct{ diagnosticsTestDB }

func (diagnosticsTestConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (diagnosticsTestConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }
func (diagnosticsTestConn) Close() error                        { return nil }

func (c diagnosticsTestConn) Ping(ctx context.Context) error {
	if c.ping != nil {
		return c.ping(ctx)
	}
	return nil
}

func (c diagnosticsTestConn) QueryContext(_ context.Context, _ string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) != 1 {
		return nil, errors.New("会话查询需要一个令牌哈希参数")
	}
	hash, ok := args[0].Value.([]byte)
	if !ok {
		return nil, errors.New("会话令牌哈希必须为字节切片")
	}
	rows := &diagnosticsSessionRows{}
	if user, ok := c.sessions[string(hash)]; ok {
		rows.values = []driver.Value{user.ID, user.Username, user.Role, nil}
	}
	return rows, nil
}

type diagnosticsSessionRows struct{ values []driver.Value }

func (*diagnosticsSessionRows) Columns() []string {
	return []string{"id", "username", "role", "locale"}
}
func (*diagnosticsSessionRows) Close() error { return nil }

func (r *diagnosticsSessionRows) Next(dest []driver.Value) error {
	if len(r.values) == 0 {
		return io.EOF
	}
	copy(dest, r.values)
	r.values = nil
	return nil
}
