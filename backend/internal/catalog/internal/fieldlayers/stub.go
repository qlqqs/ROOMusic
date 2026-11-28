package fieldlayers

import (
	"context"
	"database/sql"
)

// 合并迁移 0123 时以取值表的事务内重算实现替换。
func RefreshRelease(context.Context, *sql.Tx, string) error    { return nil }
func RefreshReleases(context.Context, *sql.Tx, []string) error { return nil }
func RefreshTracks(context.Context, *sql.Tx, []string) error   { return nil }
