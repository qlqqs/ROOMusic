package httpapi

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

// scanCountDriver 只回答在场曲目数的两条查询，计数等到 release 关闭才返回。
type scanCountDriver struct{ release chan struct{} }

func (d scanCountDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d scanCountDriver) Driver() driver.Driver                        { return nil }
func (d scanCountDriver) Close() error                                 { return nil }
func (d scanCountDriver) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (d scanCountDriver) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }
func (d scanCountDriver) QueryContext(ctx context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "FROM tracks WHERE source_status='present'"):
		select {
		case <-d.release:
			return &scanCountRows{int64(7), int64(3)}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	case strings.Contains(query, "SELECT catalog FROM catalog_read_versions"):
		return &scanCountRows{int64(7)}, nil
	}
	return nil, fmt.Errorf("未期望的夹具查询：%s", query)
}

type scanCountRows []driver.Value

func (r *scanCountRows) Columns() []string { return make([]string, len(*r)) }
func (r *scanCountRows) Close() error      { return nil }
func (r *scanCountRows) Next(dest []driver.Value) error {
	if *r == nil {
		return io.EOF
	}
	copy(dest, *r)
	*r = nil
	return nil
}

// 扫描期间的曲目数由同时轮询的请求共用：发起计数的请求离开后，其余请求仍得到结果。
func TestScanStatusCountOutlivesTheInitiatingRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := scanCountDriver{release: make(chan struct{})}
		db := sql.OpenDB(source)
		defer db.Close()
		h := &Handlers{browse: Browse{Catalog: catalog.NewStore(db)}}
		read := func(ctx context.Context, done chan<- protocol.Response) {
			done <- h.scanStatus(httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getScanStatus", nil), true, nil)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first, second := make(chan protocol.Response, 1), make(chan protocol.Response, 1)
		go read(ctx, first)
		synctest.Wait()
		go read(t.Context(), second)
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(source.release)
		if got := <-second; got.ScanStatus == nil || *got.ScanStatus != (protocol.ScanStatus{Scanning: true, Count: 3}) {
			t.Errorf("发起者离开后，另一个轮询得到 %+v，期望扫描中、3 首", got)
		}
		<-first
	})
}
