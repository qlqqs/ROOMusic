package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLModelLimitsMigration(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	const user = "01100000-0000-4000-8000-000000000001"
	const newUser = "01100000-0000-4000-8000-000000000002"
	for _, tc := range []struct {
		name                string
		oldBudget, upgraded int
	}{
		{"旧默认", 128000, 272000},
		{"用户自定", 96000, 96000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openMigrationTestDatabase(t)
			old, next := migrationPrefix(available, 109), migrationPrefix(available, 110)
			rollbackApply(t, db, old)
			checkBudget := func(want int) {
				t.Helper()
				var got int
				if err := db.QueryRowContext(t.Context(), `SELECT max_request_tokens FROM curation_settings WHERE id=1`).Scan(&got); err != nil || got != want {
					t.Fatalf("实例输入预算=%d，期望 %d，错误=%v", got, want, err)
				}
			}
			checkBudget(128000)
			rollbackExec(t, db, `UPDATE curation_settings SET max_request_tokens=$1 WHERE id=1`, tc.oldBudget)
			rollbackExec(t, db, `INSERT INTO users(id,username,password_hash) VALUES($1,'synthetic-model-user','synthetic'),($2,'synthetic-new-model-user','synthetic')`, user, newUser)
			rollbackExec(t, db, `INSERT INTO steward_user_settings(user_id,model) VALUES($1,'synthetic-model')`, user)
			rollbackApply(t, db, next)
			checkBudget(tc.upgraded)
			checkEffort := func(id, want string) {
				t.Helper()
				var got string
				if err := db.QueryRowContext(t.Context(), `SELECT reasoning_effort FROM steward_user_settings WHERE user_id=$1`, id).Scan(&got); err != nil || got != want {
					t.Fatalf("用户强度=%q，期望 %q，错误=%v", got, want, err)
				}
			}
			checkEffort(user, "medium")
			rollbackExec(t, db, `INSERT INTO steward_user_settings(user_id) VALUES($1)`, newUser)
			checkEffort(newUser, "medium")
			for _, effort := range []string{"low", "medium", "high"} {
				rollbackExec(t, db, `UPDATE steward_user_settings SET reasoning_effort=$1 WHERE user_id=$2`, effort, user)
				checkEffort(user, effort)
			}
			for _, invalid := range []struct {
				value any
				code  string
			}{{"maximum", "23514"}, {"", "23514"}, {nil, "23502"}} {
				_, err := db.ExecContext(t.Context(), `UPDATE steward_user_settings SET reasoning_effort=$1 WHERE user_id=$2`, invalid.value, user)
				var sqlError *pgconn.PgError
				if !errors.As(err, &sqlError) || sqlError.SQLState() != invalid.code {
					t.Fatalf("写入 %v 应触发约束 %s，错误=%v", invalid.value, invalid.code, err)
				}
			}
			rollbackExec(t, db, `UPDATE curation_settings SET max_request_tokens=DEFAULT WHERE id=1`)
			checkBudget(272000)
			rollbackExec(t, db, `UPDATE curation_settings SET max_request_tokens=$1 WHERE id=1`, tc.upgraded)
			rollbackApply(t, db, old)
			checkBudget(tc.oldBudget)
			var hasEffort bool
			if err := db.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='steward_user_settings' AND column_name='reasoning_effort')`).Scan(&hasEffort); err != nil || hasEffort {
				t.Fatalf("回退后的强度列存在=%t，错误=%v", hasEffort, err)
			}
			var model string
			if err := db.QueryRowContext(t.Context(), `SELECT model FROM steward_user_settings WHERE user_id=$1`, user).Scan(&model); err != nil || model != "synthetic-model" {
				t.Fatalf("回退后模型=%q，错误=%v", model, err)
			}
			rollbackExec(t, db, `UPDATE curation_settings SET max_request_tokens=DEFAULT WHERE id=1`)
			checkBudget(128000)
		})
	}
}
