package app

import (
	"database/sql"
	"io/fs"
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLScrobblingUpgradeDeliveryLedger(t *testing.T) {
	upgrades, err := fs.Glob(migrations.Files, "*_scrobble_personal.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(upgrades) != 1 {
		t.Fatalf("期望唯一的个人同步迁移，实际为 %v", upgrades)
	}
	upgrade := upgrades[0]
	base := strings.TrimSuffix(upgrade, ".sql")
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	previous := fstest.MapFS{}
	for _, name := range names {
		if name >= base {
			break
		}
		content, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		previous[name] = &fstest.MapFile{Data: content}
	}
	address := postgrestest.NewSchema(t, "roomusic_scrobble_migration_")
	open := func(source fs.FS) *sql.DB {
		t.Helper()
		db, err := postgres.Open(t.Context(), address, postgres.WithMigrationFS(source))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	app := &integrationTestApplication{database: open(previous), allowedRoot: t.TempDir()}
	user := app.createUser(t, "user")
	library := createPlaybackLibrary(t, app)
	// 旧库只需要播放历史引用的曲目，无需刷新当前版本的字段层。
	group, release, medium, track := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mustExec(t, app, `INSERT INTO release_groups(id) VALUES($1)`, group)
	mustExec(t, app, `INSERT INTO releases(id,group_id,title,artist) VALUES($1,$2,'专辑','艺人')`, release, group)
	mustExec(t, app, `INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, medium, release)
	mustExec(t, app, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
		VALUES($1,$2,1,'曲目','艺人',$3,'migration.flac','present',now())`, track, medium, library.rootID)
	historical, delivered, pending := uuid.New(), uuid.New(), uuid.New()
	mustExec(t, app, `INSERT INTO play_history(id,user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
		VALUES($1,$2,$3,gen_random_uuid(),60,now()-interval '3 hours',now()-interval '3 hours 1 minute')`, historical, user.id, track)
	mustExec(t, app, `INSERT INTO scrobble_accounts(user_id,service,credential,remote_username,connected_at)
		VALUES($1,'listenbrainz','fixture','mock-listener',now()-interval '2 hours')`, user.id)
	// 已发这条跨越连接时间，迁移按计次时间识别，而排队的旧实时项保留。
	mustExec(t, app, `INSERT INTO play_history(id,user_id,track_id,idempotency_key,played_seconds,played_at,started_at) VALUES
		($1,$3,$4,gen_random_uuid(),120,now()-interval '1 hour 59 minutes',now()-interval '2 hours 1 minute'),
		($2,$3,$4,gen_random_uuid(),60,now()-interval '1 hour',now()-interval '1 hour 1 minute')`, delivered, pending, user.id, track)
	mustExec(t, app, `DELETE FROM scrobble_queue WHERE play_id=$1`, delivered)
	if n := countRows(t, app, `SELECT count(*) FROM scrobble_queue WHERE play_id=$1`, pending); n != 1 {
		t.Fatalf("升级前实时队列缺少播放 %s", pending)
	}

	app.database = open(migrations.Files)
	var migrated string
	if err := app.database.QueryRowContext(t.Context(), `SELECT name FROM schema_migrations WHERE name=$1`, upgrade).Scan(&migrated); err != nil {
		t.Fatalf("未执行迁移 %s：%v", upgrade, err)
	}
	if n := countRows(t, app, `SELECT count(*) FROM scrobble_delivered WHERE user_id=$1 AND service='listenbrainz' AND remote_username='mock-listener'`, user.id); n != 1 {
		t.Fatalf("升级推断 %d 条已发记录，期望 1 条", n)
	}
	if n := countRows(t, app, `SELECT count(*) FROM scrobble_delivered WHERE play_id=$1`, delivered); n != 1 {
		t.Fatalf("升级未将已发播放 %s 写入账本", delivered)
	}
	rows, err := app.database.QueryContext(t.Context(), `SELECT play_id,history FROM scrobble_queue`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var play string
		var history bool
		if err := rows.Scan(&play, &history); err != nil {
			t.Fatal(err)
		}
		got[play] = history
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{historical: true, pending: false}; !maps.Equal(got, want) {
		t.Fatalf("升级后队列 %v，期望 %v", got, want)
	}
}
