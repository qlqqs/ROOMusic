package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLUnmatchedDismissalMigrationRoundTrip(t *testing.T) {
	const version = 138
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, upgraded := migrationPrefix(available, version-1), migrationPrefix(available, version)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, old)
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, matchDismissalRollbackBaseline)
	rollbackExec(t, db, matchDismissalRollbackFixture)

	const withoutSnapshot = "e1380000-0000-4000-8000-000000000001"
	const withSnapshot = "e1380000-0000-4000-8000-000000000002"
	const insertDismissal = `INSERT INTO curation_match_dismissals(release_id,source,file_digest,snapshot_id,reason,operation_id)
 SELECT m.release_id,m.source,curation_release_file_digest(m.release_id),m.snapshot_id,'合成未匹配确认',o.id
 FROM curation_release_match_results m JOIN operations o ON o.target_id=m.release_id
 WHERE m.release_id=$1`
	rollbackExec(t, db, `INSERT INTO releases(id,group_id,title,artist)
 SELECT id,'e1130000-0000-4000-8000-000000000001','合成未匹配发行','合成艺人'
 FROM unnest(ARRAY[$1,$2]::uuid[]) AS ids(id)`, withoutSnapshot, withSnapshot)
	rollbackExec(t, db, `INSERT INTO curation_release_match_results(release_id,source,status,snapshot_id)
 VALUES ($1,'musicbrainz','unmatched',NULL),($2,'musicbrainz','unmatched','e1380000-0000-4000-8000-000000000003')`, withoutSnapshot, withSnapshot)
	rollbackExec(t, db, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 SELECT gen_random_uuid(),'f1130000-0000-4000-8000-000000000001','curation_match_dismissal','release',
 id,gen_random_uuid(),'unmatched-migration-fixture',1,2,'{}','{}','{}','fixture'
 FROM unnest(ARRAY[$1,$2]::uuid[]) AS ids(id)`, withoutSnapshot, withSnapshot)
	rollbackExec(t, db, insertDismissal, withSnapshot)

	require := func(query string, args ...any) {
		t.Helper()
		var got bool
		if err := db.QueryRowContext(t.Context(), query, args...).Scan(&got); err != nil || !got {
			t.Fatalf("查询 %s 应为真，实际 %t，错误 %v", query, got, err)
		}
	}
	oldView := func() {
		t.Helper()
		require(`SELECT count(*)=1 AND bool_and(reason='合成不对应理由'
			AND snapshot_id='e1260000-0000-4000-8000-000000000001'
			AND operation_id='d1260000-0000-4000-8000-000000000002')
			FROM curation_active_match_dismissals`)
	}
	oldView()
	assertCorrectionMigrationConstraint(t, db, insertDismissal, "23502", withoutSnapshot)
	before := rollbackSnapshot(t, db)

	rollbackApply(t, db, upgraded)
	up := rollbackSnapshot(t, db)
	rollbackExec(t, db, insertDismissal, withoutSnapshot)
	require(`SELECT count(*)=3 AND count(*) FILTER (WHERE snapshot_id IS NULL AND release_id=$1)=1
		AND count(*) FILTER (WHERE snapshot_id IS NOT NULL AND release_id=$2)=1
		FROM curation_active_match_dismissals`, withoutSnapshot, withSnapshot)
	rollbackExec(t, db, `UPDATE curation_match_dismissals SET file_digest=repeat('a',64) WHERE release_id=$1`, withoutSnapshot)
	require(`SELECT NOT EXISTS(SELECT FROM curation_active_match_dismissals WHERE release_id=$1)`, withoutSnapshot)

	rollbackApply(t, db, old)
	oldView()
	assertCorrectionMigrationConstraint(t, db, insertDismissal, "23502", withoutSnapshot)
	require(`SELECT count(*)=2 AND count(*) FILTER(WHERE release_id=$2 AND snapshot_id IS NOT NULL)=1
		AND count(*) FILTER(WHERE release_id=$1)=0 FROM curation_match_dismissals`, withoutSnapshot, withSnapshot)
	require(`SELECT count(*)=2 FROM operations o JOIN curation_release_match_results m ON m.release_id=o.target_id
		WHERE o.fingerprint='unmatched-migration-fixture' AND m.status='unmatched'`)
	if diff := postgrestest.Diff(before, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("回退到 0137 后结构不一致：%v", diff)
	}

	rollbackApply(t, db, upgraded)
	require(`SELECT count(*)=2 AND count(*) FILTER(WHERE release_id=$2)=1 AND count(*) FILTER(WHERE release_id=$1)=0
		FROM curation_active_match_dismissals`, withoutSnapshot, withSnapshot)
	if diff := postgrestest.Diff(up, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("再次升级到 0138 后结构不一致：%v", diff)
	}
	rollbackExec(t, db, insertDismissal, withoutSnapshot)
	require(`SELECT count(*)=3 FROM curation_active_match_dismissals`)
}
