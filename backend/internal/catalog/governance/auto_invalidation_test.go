package governance

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"maps"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/operations"
)

func TestIsInvalidationChecksAllFields(t *testing.T) {
	fields := map[string]autoFieldState{
		"label":        {InvalidatingScan: json.RawMessage(`"扫描厂牌"`)},
		"release_date": {},
		"barcode":      {},
		"edition":      {},
	}
	for i := range 128 {
		if !isInvalidation(fields) {
			t.Fatalf("第 %d 次判定把含扫描值的记录当成补全", i+1)
		}
	}
}

func TestMarkInvalidationWritesNullScanValue(t *testing.T) {
	fields := map[string]autoFieldState{"title": {}, "artist": {}}
	scan := map[string]json.RawMessage{"title": json.RawMessage(`"扫描标题"`)}
	for _, tc := range []struct {
		name     string
		snapshot any
	}{
		{"发行", autoRecordState{Fields: maps.Clone(fields)}},
		{"曲目", trackAutoRecord{Fields: maps.Clone(fields)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markInvalidation(tc.snapshot, scan)
			raw, err := json.Marshal(tc.snapshot)
			if err != nil {
				t.Fatal(err)
			}
			var stored struct {
				Fields map[string]struct {
					Scan json.RawMessage `json:"scan_value"`
				}
			}
			if err := json.Unmarshal(raw, &stored); err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string]string{"title": `"扫描标题"`, "artist": "null"} {
				if got := string(stored.Fields[name].Scan); got != want {
					t.Errorf("%s.scan_value = %q，期望 %s", name, got, want)
				}
			}
		})
	}
}

func TestDescribeAutoHistoryScanValues(t *testing.T) {
	db := sql.OpenDB(autoHistoryConnector{})
	t.Cleanup(func() { _ = db.Close() })
	for _, tc := range []struct {
		name, before, after, kind string
		scan                      map[string]string
	}{
		{
			name: "旧作废",
			before: `{"fields":{
				"label":{"auto":{"mode":"set","value":"自动厂牌","operation_id":"owner"},"effective":"扫描厂牌","scan_value":"扫描厂牌"},
				"release_date":{"auto":{"mode":"set","value":"2012-03-04","operation_id":"owner"},"effective":"2012-03-04"}
			}}`,
			after: `{"fields":{
				"label":{"auto":null,"effective":"扫描厂牌","scan_value":"扫描厂牌"},
				"release_date":{"auto":null,"effective":null}
			}}`,
			kind: TypeReleaseAutoInvalidation,
			scan: map[string]string{"label": `"扫描厂牌"`, "release_date": "null"},
		},
		{
			name:   "普通补全",
			before: `{"fields":{"label":{"auto":null,"effective":null}}}`,
			after:  `{"fields":{"label":{"auto":{"mode":"set","value":"自动厂牌","operation_id":"补全","writer_level":4,"scan_basis":null},"effective":"自动厂牌"}}}`,
			kind:   operations.TypeReleaseAutoCorrection,
			scan:   map[string]string{"label": ""},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := operations.Record{
				ID: "补全", TargetID: "发行", Type: operations.TypeReleaseAutoCorrection, RevertedByID: "已撤销",
				Before: json.RawMessage(tc.before), After: json.RawMessage(tc.after),
			}
			descriptions, err := (autoCorrectionKind{}).Describe(t.Context(), db, []operations.Record{record})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(descriptions[record.ID].Changes)
			if err != nil {
				t.Fatal(err)
			}
			var changes struct {
				Kind   string
				Fields []struct {
					Field         string
					Before, After struct {
						Scan json.RawMessage `json:"scan_value"`
					}
				}
			}
			if err := json.Unmarshal(raw, &changes); err != nil {
				t.Fatal(err)
			}
			if changes.Kind != tc.kind || len(changes.Fields) != len(tc.scan) {
				t.Fatalf("改动为 %s，期望 kind=%s，且有 %d 个字段", raw, tc.kind, len(tc.scan))
			}
			wantScans := maps.Clone(tc.scan)
			for _, field := range changes.Fields {
				want, ok := wantScans[field.Field]
				if !ok || string(field.Before.Scan) != want || string(field.After.Scan) != want {
					t.Errorf("%s 前后态的 scan_value 为 %q 和 %q，期望均为 %q", field.Field, field.Before.Scan, field.After.Scan, want)
				}
				delete(wantScans, field.Field)
			}
		})
	}
}

// 历史记录的目标与归属查询返回空结果，描述只使用记录里的前后态。
type autoHistoryConnector struct{}

func (autoHistoryConnector) Connect(context.Context) (driver.Conn, error) {
	return autoHistoryConn{}, nil
}

func (autoHistoryConnector) Driver() driver.Driver { return nil }

type autoHistoryConn struct{}

func (autoHistoryConn) Close() error                             { return nil }
func (autoHistoryConn) Begin() (driver.Tx, error)                { return nil, driver.ErrSkip }
func (autoHistoryConn) Prepare(string) (driver.Stmt, error)      { return nil, driver.ErrSkip }
func (autoHistoryConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (autoHistoryConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return autoHistoryRows{}, nil
}

type autoHistoryRows struct{}

func (autoHistoryRows) Columns() []string         { return nil }
func (autoHistoryRows) Close() error              { return nil }
func (autoHistoryRows) Next([]driver.Value) error { return io.EOF }
