package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLPruneSweptOperationsMigration(t *testing.T) {
	const version = 156
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		swept     bool
		remaining string
	}{
		{"已有清扫截止时间", true, "after,after_undo"},
		{"没有清扫截止时间", false, "after,after_undo,at,at_undo,before,before_undo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openMigrationTestDatabase(t)
			rollbackApply(t, db, migrationPrefix(available, version-1))
			actor := uuid.New()
			rollbackExec(t, db, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'prune_migration','synthetic','admin')`, actor)
			rollbackExec(t, db, `WITH original AS (
				INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
					expected_revision,result_revision,before_state,after_state,response,request_id,created_at)
				SELECT gen_random_uuid(),$1,'release_correction','release',gen_random_uuid(),gen_random_uuid(),label,
					1,2,'{}','{}','{}','fixture',stamp::timestamptz
				FROM (VALUES ('before','2026-01-01T00:00:00Z'),('at','2026-01-02T00:00:00Z'),
					('after','2026-01-03T00:00:00Z')) AS fixture(label,stamp)
				RETURNING id,actor_id,target_id,fingerprint
			)
			INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
				expected_revision,result_revision,before_state,after_state,response,request_id,created_at,reverts_operation_id)
			SELECT gen_random_uuid(),actor_id,'revert','release',target_id,gen_random_uuid(),fingerprint||'_undo',
				2,3,'{}','{}','{}','fixture','2026-01-04T00:00:00Z',id FROM original`, actor)
			if tc.swept {
				rollbackExec(t, db, `INSERT INTO curation_redo_runs(id,mode,state,stage,requested_by,request_key,reset)
					SELECT gen_random_uuid(),'redo_settled','succeeded','done',$1,gen_random_uuid(),
						jsonb_build_object('swept_through',stamp)
					FROM (VALUES ('2026-01-01T00:00:00Z'),('2026-01-02T00:00:00Z')) AS sweeps(stamp)`, actor)
			}

			rollbackApply(t, db, migrationPrefix(available, version))
			var remaining string
			err := db.QueryRowContext(t.Context(), `SELECT coalesce(string_agg(fingerprint,',' ORDER BY fingerprint),'') FROM operations`).Scan(&remaining)
			if err != nil || remaining != tc.remaining {
				t.Fatalf("迁移 0156 后保留的操作为 %q，期望 %q，查询错误 %v", remaining, tc.remaining, err)
			}
		})
	}
}
