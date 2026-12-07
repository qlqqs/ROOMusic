package stewardtools

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func queryDatabase(ctx context.Context, pool *sql.DB, input instanceInput) (any, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, queryError(err)
	}
	defer tx.Rollback()
	// 固定事务快照，使后续 SQL 无法切换事务读写属性。
	if _, err := tx.ExecContext(ctx, "SELECT 1"); err != nil {
		return nil, queryError(err)
	}
	rows, err := tx.QueryContext(ctx, input.SQL)
	if err != nil {
		return nil, queryError(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, queryError(err)
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, queryError(err)
	}
	limit := input.Limit
	if limit == 0 {
		limit = 100
	}
	result := []json.RawMessage{}
	header, err := json.Marshal(columns)
	if err != nil {
		return nil, err
	}
	remaining := maxDiagnosticOutput - len(header) - 128
	truncated := false
	for rows.Next() {
		if len(result) == limit {
			truncated = true
			break
		}
		values := make([]any, len(columns))
		dest := make([]any, len(values))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, queryError(err)
		}
		for i, value := range values {
			values[i] = queryCell(value, types[i].DatabaseTypeName())
		}
		row, err := json.Marshal(values)
		if err != nil {
			return nil, err
		}
		if len(row)+1 > remaining {
			truncated = true
			break
		}
		result = append(result, row)
		remaining -= len(row) + 1
	}
	if err := rows.Err(); err != nil {
		return nil, queryError(err)
	}
	if truncated {
		// 停止剩余行的传输。
		cancel()
	}
	return map[string]any{"columns": columns, "rows": result, "truncated": truncated, "row_count": len(result), "elapsed_ms": time.Since(start).Milliseconds()}, nil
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

func queryError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		msg := pg.Message
		if pg.Code == "42501" {
			msg += "。屏蔽表请查询 <表>_masked 视图"
		}
		return &tool.Error{Code: tool.ErrorCode(pg.Code), Message: msg}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &tool.Error{Code: "57014", Message: "诊断查询超时"}
	}
	return &tool.Error{Code: "database_unavailable", Message: "无法执行诊断查询"}
}
