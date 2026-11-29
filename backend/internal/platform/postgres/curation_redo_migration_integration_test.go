package postgres

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

const (
	curationRedoFixtureActor        = "f1130000-0000-4000-8000-000000000001"
	curationRedoFixtureRelease      = "e1130000-0000-4000-8000-000000000002"
	curationRedoFixtureOtherRelease = "d1320000-0000-4000-8000-000000000020"
)

const curationRedoRollbackBaseline = `
INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence,resolution,resolved_at)
VALUES('d1320000-0000-4000-8000-000000000001','release','` + curationRedoFixtureRelease + `','verify_name','resolved',
 1,'redo-rollback','{"field":"title"}','undetermined',now());
INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
VALUES('release','` + curationRedoFixtureRelease + `',1,'redo-rollback','matched');
INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,finished_at,result,run_id,claimed_at)
VALUES
 ('重做范围',ARRAY['` + curationRedoFixtureRelease + `'::uuid],'redo-rollback','done',now(),'[{"accepted":true}]',NULL,NULL),
 ('首次修正范围',ARRAY['` + curationRedoFixtureRelease + `'::uuid],'first-correction','in_progress',NULL,'[]',gen_random_uuid(),now());`

const curationRedoRollbackFixture = `
UPDATE curation_pending_items SET resolution='kept' WHERE id='d1320000-0000-4000-8000-000000000001';
INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,resolved_at)
SELECT 'release','` + curationRedoFixtureRelease + `','rejudge',status,1,'redo-rollback',
 '{"of":"d1320000-0000-4000-8000-000000000001","of_kind":"verify_name"}',
 CASE WHEN status='resolved' THEN now() END
FROM (VALUES ('waiting_model'),('resolved')) AS fixture(status);
UPDATE curation_work_states SET redo_requested_at=now() WHERE subject='release' AND target_id='` + curationRedoFixtureRelease + `';
UPDATE curation_correction_scopes SET redo_requested_at=now(), run_id=gen_random_uuid(), claimed_at=now()
WHERE directory_key='重做范围';
INSERT INTO curation_redo_runs(id,mode,state,stage,requested_by,request_key)
VALUES(gen_random_uuid(),'redo_settled','running','corrections','` + curationRedoFixtureActor + `',gen_random_uuid());`

// 0132 升级前的核对记录与操作共享模型会话。名字、艺人对应及并入操作可在同一批次写入。
const curationRedoLegacyDecisions = `
INSERT INTO releases(id,group_id,title,artist)
SELECT '` + curationRedoFixtureOtherRelease + `',group_id,'另一合成发行',artist
FROM releases WHERE id='` + curationRedoFixtureRelease + `';

INSERT INTO steward_conversations(id,user_id,title,kind,mode,model)
SELECT gen_random_uuid(),'` + curationRedoFixtureActor + `',fixture,'curation','steward','synthetic'
FROM unnest(ARRAY['batch','reverted','confirmed','ambiguous','unmatched']) AS fixture;

INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,conversation_id,resolution,resolved_at)
SELECT 'release','` + curationRedoFixtureRelease + `',fixture.kind,'resolved',1,fixture.name,fixture.evidence::jsonb,c.id,
 CASE WHEN fixture.kind='release_merge' THEN 'model_merged' ELSE 'model_verified' END,now()
FROM (VALUES
 ('album','batch','verify_name','{"field":"album_artist"}'),
 ('track','batch','verify_name','{"field":"title","track_id":"d1320000-0000-4000-8000-000000000010"}'),
 ('credit','batch','verify_artist_credit','{}'),
 ('artist_a_kept','batch','verify_artist_merge',
  '{"artist_a":"d1320000-0000-4000-8000-000000000011","artist_b":"d1320000-0000-4000-8000-000000000012"}'),
 ('artist_b_kept','batch','verify_artist_merge',
  '{"artist_a":"d1320000-0000-4000-8000-000000000013","artist_b":"d1320000-0000-4000-8000-000000000011"}'),
 ('release_merge','batch','release_merge','{}'),
 ('reverted','reverted','verify_name','{"field":"title"}'),
 ('confirmed','confirmed','verify_artist_credit','{}'),
 ('ambiguous','ambiguous','verify_name','{"field":"title"}'),
 ('unmatched','unmatched','verify_name','{"field":"album_artist"}')
) AS fixture(name,conversation,kind,evidence)
JOIN steward_conversations c ON c.title=fixture.conversation;

INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id,origin)
SELECT gen_random_uuid(),c.user_id,fixture.kind,fixture.target_type,COALESCE(fixture.target_id,'` + curationRedoFixtureRelease + `')::uuid,
 gen_random_uuid(),fixture.name,1,2,'{}',fixture.after_state::jsonb,fixture.response::jsonb,'fixture',
 jsonb_build_object('source','curation','provider_kind','model','conversation_id',c.id)
 || CASE WHEN fixture.name='confirmed' THEN jsonb_build_object('confirmed_by',c.user_id) ELSE '{}'::jsonb END
FROM (VALUES
 ('album','batch','release_auto_correction','release',NULL,'{"fields":{"album_artist":{"effective":"修正艺人"}}}','{}'),
 ('track','batch','track_auto_correction','release',NULL,
  '{"track_id":"d1320000-0000-4000-8000-000000000010","fields":{"title":{"effective":"修正曲名"}}}','{}'),
 ('other_track','batch','track_auto_correction','release',NULL,'{"track_id":"d1320000-0000-4000-8000-000000000019"}','{}'),
 ('credit','batch','external_link','release',NULL,'{}','{}'),
 ('artist_a_kept','batch','artist_merge','artist','d1320000-0000-4000-8000-000000000011','{}',
  '{"source":{"id":"d1320000-0000-4000-8000-000000000012"}}'),
 ('artist_b_kept','batch','artist_merge','artist','d1320000-0000-4000-8000-000000000011','{}',
  '{"source":{"id":"d1320000-0000-4000-8000-000000000013"}}'),
 ('release_merge','batch','release_auto_merge','release',NULL,'{}','{}'),
 ('reverted','reverted','release_auto_correction','release',NULL,'{}','{}'),
 ('confirmed','confirmed','external_link','release',NULL,'{}','{}'),
 ('ambiguous_first','ambiguous','release_auto_correction','release',NULL,'{}','{}'),
 ('ambiguous_second','ambiguous','release_auto_correction','release',NULL,'{}','{}'),
 ('other_release','unmatched','release_auto_correction','release','` + curationRedoFixtureOtherRelease + `','{}','{}')
) AS fixture(name,conversation,kind,target_type,target_id,after_state,response)
JOIN steward_conversations c ON c.title=fixture.conversation;

INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
SELECT gen_random_uuid(),actor_id,'revert',target_type,target_id,gen_random_uuid(),'revert-fixture',
 result_revision,result_revision+1,'{}','{}','{}','fixture',id
FROM operations WHERE fingerprint='reverted';`

func TestPostgreSQLCurationRedoMigration(t *testing.T) {
	const version = 132
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, migrationPrefix(available, version-1))
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, curationRedoLegacyDecisions)
	rollbackApply(t, db, migrationPrefix(available, version))

	for _, tc := range []struct {
		name, pending, operation string
	}{
		{"专辑字段", "album", "album"},
		{"曲目字段", "track", "track"},
		{"艺人对应", "credit", "credit"},
		{"艺人合并保留甲", "artist_a_kept", "artist_a_kept"},
		{"艺人合并保留乙", "artist_b_kept", "artist_b_kept"},
		{"发行并入", "release_merge", "release_merge"},
		{"操作已撤销", "reverted", ""},
		{"操作由人工确认", "confirmed", ""},
		{"多个候选操作", "ambiguous", ""},
		{"没有匹配操作", "unmatched", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got, want sql.NullString
			err := db.QueryRowContext(t.Context(), `SELECT decision_operation_id::text,
 (SELECT id::text FROM operations WHERE fingerprint=$2)
FROM curation_pending_items WHERE input_digest=$1`, tc.pending, tc.operation).Scan(&got, &want)
			if err != nil || want.Valid != (tc.operation != "") || got != want {
				t.Fatalf("回填的操作编号 = %+v，期望操作 %q 的编号 %+v，查询错误 %v", got, tc.operation, want, err)
			}
		})
	}

	t.Run("开放待定项唯一性", func(t *testing.T) {
		const shadow = `INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,resolved_at)
SELECT target_type,$3,'rejudge',$2,rule_version,input_digest,jsonb_build_object('of',id),
 CASE WHEN $2='resolved' THEN now() END
FROM curation_pending_items WHERE input_digest=$1 AND kind='verify_name'`
		rollbackExec(t, db, shadow, "album", "waiting_model", curationRedoFixtureRelease)
		rollbackExec(t, db, shadow, "track", "waiting_model", curationRedoFixtureRelease)
		requireCurationRedoUniqueViolation(t, db, "curation_pending_items_rejudge_open_idx", shadow, "album", "shelved", curationRedoFixtureOtherRelease)
		rollbackExec(t, db, shadow, "album", "resolved", curationRedoFixtureRelease)

		const ordinary = `INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence)
VALUES('release',$1,'release_match','waiting_model',1,'ordinary','{}')`
		rollbackExec(t, db, ordinary, curationRedoFixtureRelease)
		requireCurationRedoUniqueViolation(t, db, "curation_pending_items_open_idx", ordinary, curationRedoFixtureRelease)
	})

	t.Run("重做运行与请求键唯一性", func(t *testing.T) {
		otherActor := uuid.New()
		rollbackExec(t, db, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'redo_migration_other','synthetic','admin')`, otherActor)
		const insertRun = `INSERT INTO curation_redo_runs(id,mode,state,stage,requested_by,request_key)
VALUES(gen_random_uuid(),'keep_settled',$1,$2,$3,$4)`
		key := uuid.New()
		rollbackExec(t, db, insertRun, "running", "scan", curationRedoFixtureActor, key)
		requireCurationRedoUniqueViolation(t, db, "curation_redo_runs_running_idx", insertRun, "running", "scan", otherActor, uuid.New())
		rollbackExec(t, db, `UPDATE curation_redo_runs SET state='succeeded',stage='done',finished_at=now() WHERE request_key=$1`, key)
		requireCurationRedoUniqueViolation(t, db, "curation_redo_runs_requested_by_request_key_key", insertRun, "running", "scan", curationRedoFixtureActor, key)
		rollbackExec(t, db, insertRun, "running", "scan", otherActor, key)
	})

	t.Run("已完成的修正范围可以被认领", func(t *testing.T) {
		runID := uuid.New()
		rollbackExec(t, db, `INSERT INTO curation_correction_scopes
 (directory_key,release_ids,source_digest,status,finished_at,redo_requested_at,run_id,claimed_at)
 VALUES('重做测试范围',ARRAY[$1::uuid],'redo-claim','done',now(),now(),$2,now())`, curationRedoFixtureRelease, runID)
		var kept bool
		err := db.QueryRowContext(t.Context(), `SELECT status='done' AND run_id=$1 AND claimed_at IS NOT NULL
FROM curation_correction_scopes WHERE directory_key='重做测试范围'`, runID).Scan(&kept)
		if err != nil || !kept {
			t.Fatalf("已完成范围应保留 done 状态和认领信息，结果 %v，查询错误 %v", kept, err)
		}
	})
}

func requireCurationRedoUniqueViolation(t *testing.T, db *sql.DB, constraint, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != constraint {
		t.Fatalf("期望 %s 返回唯一冲突 23505，实际错误 %v", constraint, err)
	}
}
