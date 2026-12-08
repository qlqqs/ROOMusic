package token

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLTokenMigration52ConstraintsAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "token_migration_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migrationSQL := func(name string) string {
		t.Helper()
		data, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// 0163 的视图和 0169 的批次外键都依赖令牌表，按迁移顺序升降级。
	down := migrationSQL("0169_token_upload.down.sql") + migrationSQL("0163_steward_masked_views.down.sql") + migrationSQL("0052_steward_access_tokens.down.sql")
	up := migrationSQL("0052_steward_access_tokens.sql") + migrationSQL("0163_steward_masked_views.sql") + migrationSQL("0169_token_upload.sql")
	initial, err := postgrestest.Snapshot(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	if _, err := db.Exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'synthetic-migration','synthetic-only','user')`, user); err != nil {
		t.Fatal(err)
	}
	plaintext := Generate()
	id := uuid.New()
	insert := `INSERT INTO steward_access_tokens(id,user_id,name,scope,token_hash,token_tail) VALUES($1,$2,$3,$4,$5,$6)`
	if _, err := db.Exec(insert, id, user, "合成", "read", Hash(plaintext), plaintext[len(plaintext)-4:]); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                         string
		user, nameValue, scope, tail string
		hash                         []byte
	}{
		{"empty-name", user, "", "read", "1234", Hash("empty")},
		{"bad-scope", user, "合成", "write", "1234", Hash("scope")},
		{"bad-hash", user, "合成", "read", "1234", []byte{1}},
		{"bad-tail", user, "合成", "read", "123", Hash("tail")},
		{"duplicate-hash", user, "合成", "read", "1234", Hash(plaintext)},
		{"missing-user", uuid.New(), "合成", "read", "1234", Hash("missing-user")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec(insert, uuid.New(), tc.user, tc.nameValue, tc.scope, tc.hash, tc.tail); err == nil {
				t.Fatal("迁移约束未拒绝输入")
			}
		})
	}
	// 使用独立的批次创建者，避免 created_by 外键阻止删除令牌所有者。
	creator, batch := uuid.New(), uuid.New()
	if _, err := db.Exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'synthetic-creator','synthetic-only','admin')`, creator); err != nil {
		t.Fatal(err)
	}
	insertBatch := `INSERT INTO upload_batches(id,created_by,root_path,token_id,token_name) VALUES($1,$2,'/synthetic',$3,$4)`
	if _, err := db.Exec(insertBatch, batch, creator, id, nil); err != nil {
		var check *pgconn.PgError
		if !errors.As(err, &check) || check.Code != "23514" || check.ConstraintName != "upload_batches_token_source_check" {
			t.Fatalf("缺少令牌名称应触发批次来源 CHECK，得到 %v", err)
		}
	} else {
		t.Fatal("有令牌标识的上传批次必须记录名称")
	}
	if _, err := db.Exec(insertBatch, batch, creator, id, "合成"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM users WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM steward_access_tokens`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("级联删除：count=%d err=%v", count, err)
	}
	var keptSnapshot bool
	if err := db.QueryRow(`SELECT token_id IS NULL AND token_name IS NOT DISTINCT FROM '合成' FROM upload_batches WHERE id=$1`, batch).Scan(&keptSnapshot); err != nil || !keptSnapshot {
		t.Fatalf("级联删除令牌后应清空标识并保留批次名称：keptSnapshot=%v err=%v", keptSnapshot, err)
	}
	if _, err := db.Exec(`DELETE FROM upload_batches WHERE id=$1`, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM users WHERE id=$1`, creator); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(down); err != nil {
		t.Fatal(err)
	}
	var removed bool
	if err := db.QueryRow(`SELECT to_regclass('steward_access_tokens') IS NULL`).Scan(&removed); err != nil || !removed {
		t.Fatalf("down 未删除表：%v", err)
	}
	if _, err := db.Exec(up); err != nil {
		t.Fatal(err)
	}
	after, err := postgrestest.Snapshot(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if diff := postgrestest.Diff(initial, after); len(diff) != 0 {
		t.Fatalf("0052 升降级结构或旧数据变化：%v", diff)
	}
}
