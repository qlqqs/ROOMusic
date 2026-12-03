package postgres

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLStewardUsageMigrationRoundTrip(t *testing.T) {
	const version = 148
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, version-1), migrationPrefix(available, version)
	for _, name := range []string{"0148_steward_message_usage.sql", "0148_steward_message_usage.down.sql"} {
		if _, exists := after[name]; !exists {
			t.Fatalf("缺少迁移文件 %s", name)
		}
	}
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	user, conversation, message := uuid.New(), uuid.New(), uuid.New()
	rollbackExec(t, db, `INSERT INTO users(id,username,password_hash) VALUES($1,'steward-usage-synthetic','test-only')`, user)
	rollbackExec(t, db, `INSERT INTO steward_conversations(id,user_id,title,model) VALUES($1,$2,'合成会话','synthetic')`, conversation, user)
	rollbackExec(t, db, `INSERT INTO steward_messages(id,conversation_id,sequence,role,content,input_tokens,output_tokens)
		VALUES($1,$2,1,'assistant','{"role":"assistant","content":[{"type":"text","text":"合成旧回复"}]}',17,5)`, message, conversation)
	original := rollbackSnapshot(t, db)

	assertUnknownUsage := func() {
		t.Helper()
		var cached, written, reasoning sql.NullInt64
		var input, output int64
		err := db.QueryRowContext(t.Context(), `SELECT input_tokens,output_tokens,cached_input_tokens,cache_write_tokens,reasoning_tokens
			FROM steward_messages WHERE id=$1`, message).Scan(&input, &output, &cached, &written, &reasoning)
		if err != nil || input != 17 || output != 5 || cached.Valid || written.Valid || reasoning.Valid {
			t.Fatalf("旧消息用量 = %d/%d、%+v/%+v/%+v，期望原输入/输出及三个 NULL；错误 %v", input, output, cached, written, reasoning, err)
		}
	}

	rollbackApply(t, db, after)
	assertUnknownUsage()
	upgraded := rollbackSnapshot(t, db)
	for _, column := range []string{"cached_input_tokens", "cache_write_tokens", "reasoning_tokens"} {
		t.Run(column, func(t *testing.T) {
			_, err := db.ExecContext(t.Context(), "UPDATE steward_messages SET "+column+"=-1 WHERE id=$1", message)
			var check *pgconn.PgError
			if !errors.As(err, &check) || check.Code != "23514" {
				t.Errorf("%s 应拒绝负数，实际错误 %v", column, err)
			}
		})
	}
	rollbackExec(t, db, `UPDATE steward_messages SET cached_input_tokens=8,cache_write_tokens=0,reasoning_tokens=3 WHERE id=$1`, message)

	rollbackApply(t, db, before)
	if diff := postgrestest.Diff(original, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("迁移回退后 schema 或旧数据发生变化：%v", diff)
	}
	rollbackApply(t, db, after)
	assertUnknownUsage()
	if diff := postgrestest.Diff(upgraded, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("再次升级后 schema 或数据发生变化：%v", diff)
	}
}
