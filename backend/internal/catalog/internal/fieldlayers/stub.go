package fieldlayers

import (
	"context"
	"database/sql"
)

// RefreshRelease 的正式实现由取值表工作流合入。
func RefreshRelease(context.Context, *sql.Tx, string) error { return nil }
