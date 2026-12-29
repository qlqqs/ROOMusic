package app

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	catalogapi "github.com/qlqq/roomusic/backend/internal/catalog/httpapi"
	"github.com/qlqq/roomusic/backend/internal/curation"
	curationapi "github.com/qlqq/roomusic/backend/internal/curation/httpapi"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

// gatedDriver 按查询内容返回固定的一行，含 gate 的查询等到 release 关闭才返回，与 pgx 一样在上下文取消时立即失败。
type gatedDriver struct {
	gate    string
	answers map[string][]driver.Value // 值为空时返回零行
	gated   atomic.Int32
	release chan struct{}
}

func (d *gatedDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *gatedDriver) Driver() driver.Driver                        { return nil }
func (d *gatedDriver) Close() error                                 { return nil }
func (d *gatedDriver) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (d *gatedDriver) Begin() (driver.Tx, error)                    { return d, nil }
func (d *gatedDriver) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return d, nil
}
func (d *gatedDriver) Commit() error                            { return nil }
func (d *gatedDriver) Rollback() error                          { return nil }
func (d *gatedDriver) CheckNamedValue(*driver.NamedValue) error { return nil }

func (d *gatedDriver) QueryContext(ctx context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.Contains(query, d.gate) {
		d.gated.Add(1)
		select {
		case <-d.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &gatedRows{row: d.answers[d.gate]}, nil
	}
	for part, row := range d.answers {
		if strings.Contains(query, part) {
			return &gatedRows{row: row}, nil
		}
	}
	return nil, fmt.Errorf("未期望的夹具查询：%s", query)
}

type gatedRows struct{ row []driver.Value }

func (r *gatedRows) Columns() []string { return make([]string, len(r.row)) }
func (r *gatedRows) Close() error      { return nil }
func (r *gatedRows) Next(dest []driver.Value) error {
	if r.row == nil {
		return io.EOF
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}

// 同一个键的读取由同时到达的请求共用：发起读取的请求中途离开，其余请求仍得到结果，读取也只执行一次。
func TestSharedReadsOutliveTheInitiatingRequest(t *testing.T) {
	admin := identity.User{ID: "synthetic-admin", Role: "admin"}
	get := func(mux *http.ServeMux, path, want string) func(context.Context) error {
		return func(ctx context.Context) error {
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequestWithContext(identity.WithInternalUser(ctx, admin), http.MethodGet, path, nil))
			if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), want) {
				return fmt.Errorf("%s 返回 HTTP %d %s，期望包含 %s", path, recorder.Code, recorder.Body, want)
			}
			return nil
		}
	}
	for _, tc := range []struct {
		name, gate string
		answers    map[string][]driver.Value
		reader     func(*sql.DB) func(context.Context) error
	}{
		{"艺人候选计数", "SELECT count(*) FROM pairs", map[string][]driver.Value{
			"manifest_sealed":                 {true},
			"concat_ws('/',catalog":           {"7/"},
			"SELECT count(*) FROM pairs":      {int64(1)},
			"SELECT count(*) FROM candidates": {int64(2)},
			"SELECT count(*) FROM grouped":    {int64(3)},
			"picked AS MATERIALIZED":          nil,
		}, func(db *sql.DB) func(context.Context) error {
			store := governance.NewStore(db)
			return func(ctx context.Context) error {
				page, err := store.ReadArtistCandidateQueue(ctx, "identity", false, 1, 50)
				if want := (governance.ArtistCandidateCounts{SameExternal: 1, Identity: 2, Name: 3}); err == nil && page.Summary != want {
					return fmt.Errorf("计数 %+v，期望 %+v", page.Summary, want)
				}
				return err
			}
		}},
		{"操作记录总数", "SELECT COUNT(*) FROM operations o", map[string][]driver.Value{
			"SELECT indexes::text":              {"7"},
			"SELECT COUNT(*) FROM operations o": {int64(3)},
			"ORDER BY o.created_at DESC":        nil,
		}, func(db *sql.DB) func(context.Context) error {
			records := operations.NewReader(db)
			return func(ctx context.Context) error {
				page, err := records.List(ctx, operations.ListParams{Page: 1, PageSize: 20})
				if err == nil && page.Total != 3 {
					return fmt.Errorf("总数 %d，期望 3", page.Total)
				}
				return err
			}
		}},
		{"曲库统计", "WHERE attention", map[string][]driver.Value{
			"WHERE attention": {int64(5), int64(4)},
		}, func(db *sql.DB) func(context.Context) error {
			mux := http.NewServeMux()
			catalogapi.New(db, identity.NewGuardWithSameHost(db), t.TempDir(), nil).Register(mux)
			return get(mux, "/api/v1/catalog/totals", `"total":5`)
		}},
		{"整理分类统计", "queue_class AS class", map[string][]driver.Value{
			"queue_class AS class": {int64(4), int64(1), int64(1), int64(1), int64(1), []byte(`[]`)},
			"SELECT catalog+indexes+merge_inputs FROM catalog_read_versions WHERE id": {int64(7)},
		}, func(db *sql.DB) func(context.Context) error {
			mux := http.NewServeMux()
			writer := curation.NewWriter(db, t.TempDir(), nil)
			curationapi.New(writer, nil, nil, nil, nil, nil, nil, curation.RuleVersions{}, identity.NewGuardWithSameHost(db), slog.New(slog.DiscardHandler)).Register(mux)
			return get(mux, curationBase+"/classifications", `"total":4`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := &gatedDriver{gate: tc.gate, answers: tc.answers, release: make(chan struct{})}
				db := sql.OpenDB(source)
				defer db.Close()
				read := tc.reader(db)

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				first, second := make(chan error, 1), make(chan error, 1)
				go func() { first <- read(ctx) }()
				synctest.Wait()
				if got := source.gated.Load(); got != 1 {
					t.Fatalf("第一个请求应停在共用读取里，实际执行 %d 次", got)
				}
				go func() { second <- read(t.Context()) }()
				synctest.Wait()
				cancel()
				synctest.Wait()
				close(source.release)
				if err := <-second; err != nil {
					t.Errorf("发起者离开后，等待同一结果的请求失败：%v", err)
				}
				<-first
				if got := source.gated.Load(); got != 1 {
					t.Errorf("共用读取执行了 %d 次，期望 1 次", got)
				}
			})
		})
	}
}
