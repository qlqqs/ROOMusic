package stewardtools

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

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
