package postgres

import (
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/migrations"
)

const sonosRollbackSeed = `
INSERT INTO users(id,username,password_hash,role) VALUES
 ('f1700000-0000-4000-8000-000000000001','sonos-upnp','synthetic','user'),
 ('f1700000-0000-4000-8000-000000000002','sonos-airplay','synthetic','user');
INSERT INTO upnp_device_grants(udn,user_id) VALUES
 ('uuid:RINCON_TEST_MR','f1700000-0000-4000-8000-000000000001'),
 ('airplay:02:00:00:00:00:01','f1700000-0000-4000-8000-000000000002');
INSERT INTO playback_devices(id,user_id,kind,name,external_id,max_sample_rate) VALUES
 ('d1700000-0000-4000-8000-000000000001','f1700000-0000-4000-8000-000000000001','upnp','音箱 UPnP','uuid:RINCON_TEST_MR',48000),
 ('d1700000-0000-4000-8000-000000000002','f1700000-0000-4000-8000-000000000001','airplay','音箱 AirPlay','airplay:02:00:00:00:00:01',44100),
 ('d1700000-0000-4000-8000-000000000003','f1700000-0000-4000-8000-000000000001','airplay','编组主设备','airplay:02:00:00:00:00:03',44100);
INSERT INTO playback_zones(id,user_id,device_id,last_played_at,position_seconds)
 SELECT id,user_id,id,CASE kind WHEN 'upnp' THEN DATE '2026-01-02' ELSE DATE '2026-01-01' END,
        CASE kind WHEN 'upnp' THEN 37 ELSE 12 END
 FROM playback_devices WHERE user_id='f1700000-0000-4000-8000-000000000001';`

// 模拟发现双协议音箱时写入的别名和授权并集。其 AirPlay 端点已参加另一个区的编组。
const sonosRollbackFixture = `
INSERT INTO playback_group_members(device_id,user_id,leader_zone_id,ordinal)
 VALUES('d1700000-0000-4000-8000-000000000002','f1700000-0000-4000-8000-000000000001','d1700000-0000-4000-8000-000000000003',1);
INSERT INTO sonos_device_aliases(sonos_key,upnp_key,airplay_key,device_info,household,hidden,airplay_info)
 VALUES('sonos:RINCON_TEST','uuid:RINCON_TEST_MR','airplay:02:00:00:00:00:01','{}','合成家庭',false,'{"airplay_address":"127.0.0.1:7000"}');
INSERT INTO upnp_device_grants(udn,user_id)
 SELECT DISTINCT 'sonos:RINCON_TEST',user_id FROM upnp_device_grants WHERE udn IN ('uuid:RINCON_TEST_MR','airplay:02:00:00:00:00:01');`

func mergeSonosRollbackFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const physical, upnp = "sonos:RINCON_TEST", "uuid:RINCON_TEST_MR"
	if err := zones.MergeSonosZones(t.Context(), tx, physical, upnp, []string{upnp, "uuid:RINCON_TEST", "airplay:02:00:00:00:00:01", physical}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var kept, archived, grants int
	err = db.QueryRow(`SELECT
 count(*) FILTER (WHERE d.external_id='sonos:RINCON_TEST' AND d.kind='sonos' AND NOT z.archived AND z.position_seconds=37),
 count(*) FILTER (WHERE d.external_id='airplay:02:00:00:00:00:01' AND z.archived AND z.position_seconds=12),
 (SELECT count(*) FROM upnp_device_grants WHERE udn='sonos:RINCON_TEST')
 FROM playback_devices d JOIN playback_zones z ON z.device_id=d.id`).Scan(&kept, &archived, &grants)
	if err != nil || kept != 1 || archived != 1 || grants != 2 {
		t.Fatalf("0170 合并后保留区=%d，归档区=%d，获得授权的账号=%d，错误=%v", kept, archived, grants, err)
	}
	checkSonosRollbackGroup(t, db)
}

func checkSonosRollbackGroup(t *testing.T, db *sql.DB) {
	t.Helper()
	var device string
	err := db.QueryRow(`SELECT device_id::text FROM playback_group_members
 WHERE leader_zone_id='d1700000-0000-4000-8000-000000000003' AND ordinal=1`).Scan(&device)
	if err != nil || device != "d1700000-0000-4000-8000-000000000001" {
		t.Fatalf("0170 编组成员应指向保留设备，实际设备=%q，错误=%v", device, err)
	}
}

func TestPostgreSQLSonos0170MigrationRoundTrip(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, 169), migrationPrefix(available, 170)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	old := rollbackSnapshot(t, db)
	rollbackApply(t, db, after)
	upgraded := rollbackSnapshot(t, db)
	rollbackApply(t, db, before)
	if diff := postgrestest.Diff(old, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("降级后 0169 模式差异 %v", diff)
	}
	rollbackApply(t, db, after)
	if diff := postgrestest.Diff(upgraded, rollbackSnapshot(t, db)); len(diff) != 0 {
		t.Fatalf("再升级后 0170 模式差异 %v", diff)
	}
}
