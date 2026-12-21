package httpapi

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
)

// logoutDriver 只回答撤销会话的那条语句：result 为 "error" 时报错，"none" 时没有行，否则返回该用户 ID。
type logoutDriver struct{ result string }

func (d logoutDriver) Open(string) (driver.Conn, error) { return logoutConn{d}, nil }

type logoutConn struct{ logoutDriver }

func (logoutConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (logoutConn) Close() error                        { return nil }
func (logoutConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }
func (c logoutConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if !strings.HasPrefix(query, "UPDATE sessions SET revoked_at=NOW()") {
		return nil, fmt.Errorf("unexpected query %q", query)
	}
	switch c.result {
	case "error":
		return nil, errors.New("synthetic database failure")
	case "none":
		return &logoutRows{}, nil
	}
	return &logoutRows{row: c.result}, nil
}

type logoutRows struct{ row string }

func (*logoutRows) Columns() []string { return []string{"user_id"} }
func (*logoutRows) Close() error      { return nil }
func (r *logoutRows) Next(dest []driver.Value) error {
	if r.row == "" {
		return io.EOF
	}
	dest[0], r.row = r.row, ""
	return nil
}

var logoutDriverID atomic.Int64

func TestLogoutDatabaseResults(t *testing.T) {
	const userID = "00000000-0000-0000-0000-000000000042"
	for _, tc := range []struct {
		result   string
		status   int
		code     string
		cleared  bool
		revoked  string
		describe string
	}{
		{"error", http.StatusServiceUnavailable, "database_unavailable", false, "", "数据库出错：会话仍有效，不清 Cookie、不调撤销回调，可重试"},
		{"none", http.StatusOK, "", true, "", "会话已失效或不存在：照常 200 并清 Cookie"},
		{userID, http.StatusOK, "", true, userID, "撤销成功：清 Cookie 并通知撤销"},
	} {
		t.Run(tc.result, func(t *testing.T) {
			name := fmt.Sprintf("identity-logout-%d", logoutDriverID.Add(1))
			sql.Register(name, logoutDriver{result: tc.result})
			db, err := sql.Open(name, "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			var revoked []string
			handlers := New(db, identity.NewGuardWithSameHost(db), nil, nil).WithSessionRevoked(func(id string) { revoked = append(revoked, id) })
			mux := http.NewServeMux()
			handlers.Register(mux)
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
			request.Host = "roomusic.test"
			request.Header.Set("Origin", "http://roomusic.test")
			request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "synthetic-session-token"})
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != tc.status {
				t.Fatalf("%s：HTTP %d，期望 %d，正文 %s", tc.describe, response.Code, tc.status, response.Body)
			}
			var body map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tc.code != "" {
				if detail, _ := body["error"].(map[string]any); detail["code"] != tc.code {
					t.Fatalf("%s：正文 %v，期望错误码 %s", tc.describe, body, tc.code)
				}
			} else if body["logged_out"] != true {
				t.Fatalf("%s：正文 %v", tc.describe, body)
			}
			cleared := false
			for _, cookie := range response.Result().Cookies() {
				if cookie.Name == identity.SessionCookieName && cookie.MaxAge < 0 {
					cleared = true
				}
			}
			if cleared != tc.cleared {
				t.Fatalf("%s：清 Cookie=%v，期望 %v", tc.describe, cleared, tc.cleared)
			}
			if got := strings.Join(revoked, ","); got != tc.revoked {
				t.Fatalf("%s：撤销回调收到 %q，期望 %q", tc.describe, got, tc.revoked)
			}
		})
	}
}
