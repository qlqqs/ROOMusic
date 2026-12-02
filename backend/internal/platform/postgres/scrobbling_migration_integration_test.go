package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLScrobblingMigrationRoundTrip(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, next := migrationPrefix(available, 143), migrationPrefix(available, 144)
	rollbackApply(t, db, old)
	rollbackExec(t, db, `INSERT INTO users(id,username,password_hash,role) VALUES('14400000-0000-4000-8000-000000000001','scrobble-fixture','test-only','user');
		INSERT INTO library_roots(id,path,status,revision) VALUES('14400000-0000-4000-8000-000000000002','/synthetic/scrobble','active',1);
		INSERT INTO release_groups(id) VALUES('14400000-0000-4000-8000-000000000003');
		INSERT INTO releases(id,group_id,title,artist) VALUES('14400000-0000-4000-8000-000000000004','14400000-0000-4000-8000-000000000003','Fixture album','Fixture artist');
		INSERT INTO media(id,release_id,position) VALUES('14400000-0000-4000-8000-000000000005','14400000-0000-4000-8000-000000000004',1);
		INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,duration_seconds)
			VALUES('14400000-0000-4000-8000-000000000006','14400000-0000-4000-8000-000000000005',1,'Fixture song','Fixture artist',
			'14400000-0000-4000-8000-000000000002','fixture.flac',now(),60);
		INSERT INTO play_history(user_id,track_id,idempotency_key,played_at,played_seconds)
			VALUES('14400000-0000-4000-8000-000000000001','14400000-0000-4000-8000-000000000006',
			'14400000-0000-4000-8000-000000000007','2026-01-01 00:01:00+00',30.5)`)
	initial := rollbackSnapshot(t, db)
	rollbackApply(t, db, next)
	upgraded := rollbackSnapshot(t, db)
	// 保留新增历史是回退合同，历史数据用下面的精确字段断言验证。
	delete(initial.Data, "play_history")
	delete(upgraded.Data, "play_history")
	assertBackfill := func() {
		t.Helper()
		var good bool
		err := db.QueryRowContext(t.Context(), `SELECT started_at=TIMESTAMPTZ '2026-01-01 00:00:29.5+00'
			AND played_at=TIMESTAMPTZ '2026-01-01 00:01:00+00' AND played_seconds=30.5 FROM play_history
			WHERE idempotency_key='14400000-0000-4000-8000-000000000007'`).Scan(&good)
		if err != nil || !good {
			t.Fatalf("历史回填未保留原值或开始时刻错误：%v / %v", good, err)
		}
	}
	assertBackfill()
	rollbackExec(t, db, `INSERT INTO scrobble_accounts(user_id,service,credential,remote_username)
		VALUES('14400000-0000-4000-8000-000000000001','listenbrainz','fixture-ciphertext','fixture');
		INSERT INTO scrobble_receipts(user_id,request_key,signature,response_status,response_body)
			SELECT user_id,'fixture-key','fixture-signature',200,'{"fixture":true}'::json FROM scrobble_accounts;
		UPDATE scrobble_lastfm_settings SET custom_key='fixture-key',custom_secret='fixture-secret';
		INSERT INTO play_history(user_id,track_id,idempotency_key,played_at,played_seconds,started_at)
		SELECT user_id,track_id,'14400000-0000-4000-8000-000000000008','2026-01-02 00:01:00+00',30,now()-interval '30 seconds'
		FROM play_history`)
	var queued int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM scrobble_queue").Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("回退前应有新版队列数据，实际 %d / %v", queued, err)
	}
	rollbackApply(t, db, old, WithMigrationBackups(&rollbackBackups{}))
	downgraded := rollbackSnapshot(t, db)
	delete(downgraded.Data, "play_history")
	if diff := postgrestest.Diff(initial, downgraded); len(diff) != 0 {
		t.Fatalf("回退未还原 0143 结构：%v", diff)
	}
	var history int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM play_history
		WHERE (idempotency_key, played_at, played_seconds) IN (
			('14400000-0000-4000-8000-000000000007'::uuid,TIMESTAMPTZ '2026-01-01 00:01:00+00',30.5),
			('14400000-0000-4000-8000-000000000008'::uuid,TIMESTAMPTZ '2026-01-02 00:01:00+00',30))`).Scan(&history); err != nil || history != 2 {
		t.Fatalf("回退应保留升级前后两条历史，实际 %d / %v", history, err)
	}
	rollbackApply(t, db, next)
	reupgraded := rollbackSnapshot(t, db)
	delete(reupgraded.Data, "play_history")
	if diff := postgrestest.Diff(upgraded, reupgraded); len(diff) != 0 {
		t.Fatalf("再次升级未还原 0144 结构：%v", diff)
	}
	assertBackfill()
	var clean bool
	err = db.QueryRowContext(t.Context(), `SELECT
		NOT EXISTS(SELECT 1 FROM scrobble_accounts) AND NOT EXISTS(SELECT 1 FROM scrobble_queue) AND
		NOT EXISTS(SELECT 1 FROM scrobble_receipts) AND
		(SELECT count(*)=1 AND bool_and(custom_key IS NULL AND custom_secret IS NULL) FROM scrobble_lastfm_settings)`).Scan(&clean)
	if err != nil || !clean {
		t.Fatalf("重新升级残留已移除的同步数据：%v / %v", clean, err)
	}
}
