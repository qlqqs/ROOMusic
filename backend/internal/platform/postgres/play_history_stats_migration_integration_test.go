package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

// 升级前的播放记录由迁移回填进汇总表；回退不留下任何对象，回退期间新增的记录在再次升级时一并回填。
func TestPostgreSQLPlayHistoryTrackStatsMigrationBackfill(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, next := migrationPrefix(available, 199), migrationPrefix(available, 200)
	rollbackApply(t, db, old)
	rollbackExec(t, db, `INSERT INTO users(id,username,password_hash,role)
			SELECT ('20000000-0000-4000-8000-00000000000'||n)::uuid,'stats-fixture-'||n,'test-only','user' FROM generate_series(1,3) n;
		INSERT INTO library_roots(id,path,status,revision) VALUES('20000000-0000-4000-8000-000000000011','/synthetic/stats','active',1);
		INSERT INTO release_groups(id) VALUES('20000000-0000-4000-8000-000000000012');
		INSERT INTO releases(id,group_id,title,artist) VALUES('20000000-0000-4000-8000-000000000013','20000000-0000-4000-8000-000000000012','合成专辑','合成艺人');
		INSERT INTO media(id,release_id,position) VALUES('20000000-0000-4000-8000-000000000014','20000000-0000-4000-8000-000000000013',1);
		INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,duration_seconds)
			SELECT ('20000000-0000-4000-8000-00000000002'||n)::uuid,'20000000-0000-4000-8000-000000000014',n,'合成曲目','合成艺人',
			'20000000-0000-4000-8000-000000000011',n||'.flac',now(),60 FROM generate_series(1,4) n`)
	// 第 n 首有 n 条记录，最晚的先写入；第三个用户没有记录。
	addPlays := func(user int, start string) {
		t.Helper()
		rollbackExec(t, db, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
			SELECT ('20000000-0000-4000-8000-00000000000'||$1::integer)::uuid,t.id,gen_random_uuid(),60,$2::timestamptz-k*interval '1 hour',$2::timestamptz
			FROM tracks t CROSS JOIN LATERAL generate_series(1,t.position) k ORDER BY t.position,k`, user, start)
	}
	addPlays(1, "2026-01-02 00:00:00+00")
	addPlays(2, "2026-01-03 00:00:00+00")
	initial := rollbackSnapshot(t, db)

	assertStats := func(step string, wantGroups, wantPlays int) {
		t.Helper()
		var groups, plays, different int
		if err := db.QueryRowContext(t.Context(), `SELECT count(s.track_id),coalesce(sum(s.play_count),0),
			count(*) FILTER (WHERE (h.plays,h.last) IS DISTINCT FROM (s.play_count,s.last_played_at))
			FROM (SELECT user_id,track_id,count(*) AS plays,max(played_at) AS last FROM play_history GROUP BY user_id,track_id) h
			FULL JOIN play_history_track_stats s USING(user_id,track_id)`).Scan(&groups, &plays, &different); err != nil {
			t.Fatal(err)
		}
		if groups != wantGroups || plays != wantPlays || different != 0 {
			t.Fatalf("%s：汇总 %d 组、%d 次，与播放记录不同的有 %d 组；期望 %d 组、%d 次、全部相同", step, groups, plays, different, wantGroups, wantPlays)
		}
	}

	rollbackApply(t, db, next)
	assertStats("升级回填", 8, 20)
	upgraded := rollbackSnapshot(t, db)

	rollbackApply(t, db, old)
	if diff := postgrestest.Diff(initial, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("回退没有还原升级前的结构与数据：%v", diff)
	}
	var clean bool
	if err := db.QueryRowContext(t.Context(), `SELECT to_regclass('play_history_track_stats') IS NULL
		AND NOT EXISTS(SELECT FROM pg_proc WHERE proname='play_history_refresh_track_stats' AND pronamespace=current_schema()::regnamespace)
		AND NOT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='play_history'::regclass AND tgname LIKE 'play\_history\_stats\_%')`).Scan(&clean); err != nil || !clean {
		t.Fatalf("回退后仍有汇总表、触发器或函数：%v", err)
	}

	addPlays(1, "2026-02-01 00:00:00+00")
	rollbackApply(t, db, next)
	assertStats("再次升级回填", 8, 30)
	if diff := postgrestest.Diff(postgrestest.SchemaSnapshot{Structure: upgraded.Structure}, postgrestest.SchemaSnapshot{Structure: rollbackSnapshot(t, db).Structure}); len(diff) != 0 {
		t.Fatalf("再次升级的结构与首次不同：%v", diff)
	}
	addPlays(3, "2026-03-01 00:00:00+00")
	assertStats("再次升级后写入", 12, 40)
}
