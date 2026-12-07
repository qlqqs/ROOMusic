package diagnostics

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"time"
)

const (
	MaxDiagnosticOutputBytes = 256 << 10
	// 列名和结果行之外还要容纳 JSON 对象的字段名、计数、耗时与截断标志。
	queryEnvelopeBytes = 128
	DefaultQueryLimit  = 100
)

type QueryResult struct {
	Columns   []string          `json:"columns"`
	ElapsedMS int64             `json:"elapsed_ms"`
	RowCount  int               `json:"row_count"`
	Rows      []json.RawMessage `json:"rows"`
	Truncated bool              `json:"truncated"`
}

func (s *Service) QueryDatabase(ctx context.Context, statement string, limit int) (QueryResult, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var result QueryResult
	tx, err := s.ReadOnlyDatabase.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// 固定事务快照，使后续 SQL 无法切换事务读写属性。
	if _, err := tx.ExecContext(ctx, "SELECT 1"); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, statement)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	if limit == 0 {
		limit = DefaultQueryLimit
	}
	result, err = scanQueryRows(rows, limit)
	if result.Truncated {
		cancel()
	}
	result.ElapsedMS = time.Since(start).Milliseconds()
	return result, err
}

func scanQueryRows(rows *sql.Rows, limit int) (QueryResult, error) {
	result := QueryResult{Rows: []json.RawMessage{}}
	columns, err := rows.Columns()
	if err != nil {
		return result, err
	}
	result.Columns = columns
	types, err := rows.ColumnTypes()
	if err != nil {
		return result, err
	}
	header, err := json.Marshal(columns)
	if err != nil {
		return result, err
	}
	remaining := MaxDiagnosticOutputBytes - len(header) - queryEnvelopeBytes
	for rows.Next() {
		if len(result.Rows) == limit {
			result.Truncated = true
			break
		}
		row, err := scanQueryRow(rows, types)
		if err != nil {
			return result, err
		}
		if len(row)+1 > remaining {
			result.Truncated = true
			break
		}
		remaining -= len(row) + 1
		result.Rows = append(result.Rows, row)
	}
	result.RowCount = len(result.Rows)
	return result, rows.Err()
}

func scanQueryRow(rows *sql.Rows, types []*sql.ColumnType) (json.RawMessage, error) {
	values := make([]any, len(types))
	dest := make([]any, len(types))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		return nil, err
	}
	for i, value := range values {
		values[i] = queryCell(value, types[i].DatabaseTypeName())
	}
	return json.Marshal(values)
}

func queryCell(value any, dataType string) any {
	switch v := value.(type) {
	case []byte:
		if dataType == "BYTEA" {
			return map[string]any{"length": len(v), "hex_prefix": hex.EncodeToString(v[:min(len(v), 32)])}
		}
		return queryText(string(v))
	case string:
		return queryText(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return strconv.FormatFloat(v, 'g', -1, 64)
		}
	case time.Time:
		return v.Format(time.RFC3339Nano)
	}
	return value
}

func queryText(s string) string {
	count := 0
	for i := range s {
		if count == 2000 {
			return s[:i] + "… [truncated]"
		}
		count++
	}
	return s
}
