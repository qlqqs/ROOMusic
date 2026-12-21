package httpapi

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
)

const rootOperationsAdminSession = "synthetic-admin-session"

// TestRootOperationsReportsInterruptedRows 确认读行中途断连时返回错误，不把不完整的列表当成功返回。
func TestRootOperationsReportsInterruptedRows(t *testing.T) {
	db := sql.OpenDB(rootOperationsTestDB{admin: string(identity.HashSessionToken(rootOperationsAdminSession))})
	t.Cleanup(func() { _ = db.Close() })
	discard := slog.New(slog.NewJSONHandler(io.Discard, nil))
	mux := http.NewServeMux()
	New(db, identity.NewGuardWithSameHost(db).WithLogger(discard), nil, nil, discard).Register(mux)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://roomusic.test/api/v1/library-root-operations", nil)
	request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: rootOperationsAdminSession})
	response := httptest.NewRecorder()
	httpserver.Middleware(discard, mux).ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "database_error") {
		t.Fatalf("status %d body %s", response.Code, response.Body.String())
	}
}

// rootOperationsTestDB 回答会话查询；操作历史查询读出一行后断连。
type rootOperationsTestDB struct{ admin string }

func (db rootOperationsTestDB) Connect(context.Context) (driver.Conn, error) { return db, nil }
func (db rootOperationsTestDB) Driver() driver.Driver                        { return db }
func (db rootOperationsTestDB) Open(string) (driver.Conn, error)             { return db, nil }
func (rootOperationsTestDB) Prepare(string) (driver.Stmt, error)             { return nil, driver.ErrSkip }
func (rootOperationsTestDB) Begin() (driver.Tx, error)                       { return nil, driver.ErrSkip }
func (rootOperationsTestDB) Close() error                                    { return nil }

func (db rootOperationsTestDB) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "library_root_operations") {
		return &testRows{columns: []string{"id", "root_id", "operation_type", "status", "result_revision", "error_code", "created_at", "name"},
			values: [][]driver.Value{{"10000000-0000-4000-8000-000000000010", nil, "add", "succeeded", nil, nil, time.Now(), "/music/A"}},
			err:    errors.New("connection reset")}, nil
	}
	if len(args) == 1 {
		if hash, ok := args[0].Value.([]byte); ok && string(hash) == db.admin {
			return &testRows{columns: []string{"id", "username", "role", "locale"},
				values: [][]driver.Value{{"10000000-0000-4000-8000-000000000001", "admin", "admin", nil}}, err: io.EOF}, nil
		}
	}
	return &testRows{columns: []string{"id", "username", "role", "locale"}, err: io.EOF}, nil
}

type testRows struct {
	columns []string
	values  [][]driver.Value
	err     error
}

func (rows *testRows) Columns() []string { return rows.columns }
func (*testRows) Close() error           { return nil }

func (rows *testRows) Next(dest []driver.Value) error {
	if len(rows.values) == 0 {
		return rows.err
	}
	copy(dest, rows.values[0])
	rows.values = rows.values[1:]
	return nil
}
