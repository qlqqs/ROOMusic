package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/hap"
	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"github.com/qlqq/roomusic/backend/internal/devices/mdns"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLSonosMergeAndMigration(t *testing.T) {
	f := newUPnPFixture(t, false)
	room := sonosRoom(1)
	r := sonosRenderer(t, &fakerenderer.Household{ID: "house"}, room)
	native, air := "uuid:"+room.UUID+"_MR", "airplay:02:00:00:00:00:01"
	tracks := f.tracks(t, 1, 1)
	type row struct {
		device, zone, entry, track string
		index                      int
	}
	type account struct {
		user             string
		keep, old, extra row
	}
	var members []account
	var loaded integrationTestUser
	var capacityOrder []string
	exec := func(q string, args ...any) { t.Helper(); mustExec(t, f.integrationTestApplication, q, args...) }
	for i := 0; i < 5; i++ {
		actor := f.createUser(t, "user")
		if i == 0 {
			loaded = actor
		}
		user := actor.id
		var rows []row
		ds := []string{uuid.New(), uuid.New(), uuid.New()}
		slices.Sort(ds)
		for j, key := range []string{native, air, "airplay:02:00:00:00:00:09"} {
			row := row{device: ds[j], zone: uuid.New(), entry: uuid.New(), track: tracks[j%2], index: j}
			kind := "airplay"
			if j == 0 {
				kind = "upnp"
			}
			exec("INSERT INTO playback_devices(id,user_id,kind,name,volume,max_sample_rate,external_id) VALUES ($1,$2,$3,'合成设备',$4,48000,$5)", row.device, user, kind, float64(j+1)/4, key)
			exec("INSERT INTO playback_zones(id,user_id,device_id,current_entry_id,position_seconds,mode,crossfade,position_saved_at,last_played_at) VALUES ($1,$2,$3,$4,$5,$6,$7,'2026-01-01','2026-01-01')", row.zone, user, row.device, row.entry, 3+j, []string{"repeat_one", "shuffle", "sequential"}[j], j == 1)
			exec("INSERT INTO playback_queue_entries(zone_id,entry_id,position,track_id) VALUES ($1,$2,0,$3)", row.zone, row.entry, row.track)
			rows = append(rows, row)
		}
		win := 0
		switch i {
		case 0, 1:
			win = i
			exec("UPDATE playback_zones SET last_played_at='2026-01-02' WHERE id=$1", rows[win].zone)
		case 2:
			win = 1
			exec("UPDATE playback_zones SET last_played_at=NULL,position_saved_at='2026-02-01' WHERE id=$1", rows[0].zone)
		case 3:
			win = 1
			exec("UPDATE playback_zones SET last_played_at=NULL WHERE user_id=$1", user)
			exec("UPDATE playback_zones SET position_saved_at='2026-02-01' WHERE id=$1", rows[1].zone)
		}
		keep, old, extra := rows[win], rows[1-win], rows[2]
		exec("INSERT INTO subsonic_jukebox_settings(user_id,jukebox_zone_id) VALUES($1,$2)", user, old.zone)
		add := func(d, z string, n int) {
			exec("INSERT INTO playback_group_members(device_id,user_id,leader_zone_id,ordinal) VALUES($1,$2,$3,$4)", d, user, z, n)
		}
		switch i {
		case 0:
			add(extra.device, old.zone, 2)
			add(old.device, keep.zone, 1)
		case 1:
			add(old.device, extra.zone, 1)
			add(keep.device, extra.zone, 2)
		case 2:
			add(old.device, extra.zone, 1)
		}
		if i == 3 || i == 4 {
			// 在原生物理键建立后才发现 AirPlay 别名，两个身份已经分别参加了合法的 AirPlay 组。
			if i == 3 {
				add(extra.device, keep.zone, 1)
				outer, zone := uuid.New(), uuid.New()
				exec("INSERT INTO playback_devices(id,user_id,kind,name,external_id,max_sample_rate) VALUES($1,$2,'airplay','组主','airplay:02:00:00:00:05:01',44100)", outer, user)
				exec("INSERT INTO playback_zones(id,user_id,device_id) VALUES($1,$2,$3)", zone, user, outer)
				add(old.device, zone, 1)
			}
			if i == 4 {
				for j := 0; j < 10; j++ {
					id := uuid.New()
					key := fmt.Sprintf("airplay:02:00:00:00:01:%02X", j)
					exec("INSERT INTO playback_devices(id,user_id,kind,name,external_id,max_sample_rate) VALUES($1,$2,'airplay','成员',$3,44100)", id, user, key)
					exec("INSERT INTO playback_zones(id,user_id,device_id) VALUES($1,$2,$3)", uuid.New(), user, id)
					parent := keep.zone
					if j >= 5 {
						parent = old.zone
					}
					add(id, parent, j%5+1)
					if j < 7 {
						capacityOrder = append(capacityOrder, id)
					}
				}
			}
		}

		if i < 2 {
			exec("INSERT INTO upnp_device_grants(udn,user_id) VALUES($1,$2)", []string{native, air}[i], user)
		}
		members = append(members, account{user, keep, old, extra})
	}
	f.enable(t)
	addr := netip.MustParseAddrPort(strings.Split(strings.TrimPrefix(r.address, "http://"), "/")[0])
	advertiseAirPlayFixture(t, mdns.Entry{Service: "_airplay._tcp.local.", Instance: "Sonos One", IP: addr.Addr(), Port: 7000, TXT: map[string]string{"model": "Sonos One", "deviceid": "02:00:00:00:00:01"}})
	f.wait(t, 8*time.Second, "AirPlay 2 公告", func() bool {
		res := f.request(t, "GET", upnpAdmin+"/devices", nil, &f.admin, nil)
		return strings.Contains(res.Body.String(), air)
	})
	old, ok := deviceFor(f.snapshot(t, &loaded), air)
	if !ok || old.DeviceID != members[0].old.device {
		t.Fatalf("预加载的 AirPlay 区=%+v", old)
	}
	events := (&zonesSampleFixture{integrationTestApplication: f.integrationTestApplication, user: loaded}).events(t, "")
	events.wait(t, func(frame zonesSampleFrame) bool { return frame.Event == "snapshot" })
	f.add(t, r)
	snap := f.snapshot(t, &loaded)
	if d, ok := deviceFor(snap, r.udn); !ok || d.ZoneID != members[0].keep.zone {
		t.Fatalf("已加载账号仍显示旧区 %+v", snap.Devices)
	}
	events.wait(t, func(frame zonesSampleFrame) bool {
		return frame.Event == "device_removed" && strings.Contains(string(frame.Data), old.DeviceID)
	})
	events.close()
	check := func(want int, q string, args ...any) {
		t.Helper()
		var value int
		err := f.database.QueryRow(q, args...).Scan(&value)
		if err != nil || value != want {
			t.Fatalf("实际=%d 期望=%d 错误=%v SQL=%s", value, want, err, q)
		}
	}
	check(1, "SELECT count(*) FROM sonos_device_aliases WHERE sonos_key=$1 AND airplay_key=$2 AND upnp_key=$3", r.udn, air, native)
	if d := f.device(t, &f.admin, r); !slices.Equal(d.Capabilities.GroupProtocols, []string{"sonos", "airplay"}) {
		t.Fatalf("双协议设备的编组能力=%v", d.Capabilities.GroupProtocols)
	}
	check(2, "SELECT count(*) FROM upnp_device_grants WHERE udn=$1 AND user_id IN ($2,$3)", r.udn, members[0].user, members[1].user)
	for i, a := range members {
		for _, x := range []row{a.keep, a.old} {
			check(1, "SELECT count(*) FROM playback_zones z JOIN playback_devices d ON d.id=z.device_id JOIN playback_queue_entries q ON q.zone_id=z.id AND q.entry_id=z.current_entry_id WHERE z.id=$1 AND z.user_id=$2 AND q.track_id=$3 AND z.archived=$4 AND d.volume=$5 AND z.mode=$6 AND z.position_seconds=$7 AND z.crossfade=$8", x.zone, a.user, x.track, x == a.old, float64(x.index+1)/4, []string{"repeat_one", "shuffle"}[x.index], 3+x.index, x.index == 1)
		}
		check(1, "SELECT count(*) FROM playback_devices WHERE external_id=$1 AND id=$2 AND kind='sonos'", r.udn, a.keep.device)
		check(1, "SELECT count(*) FROM subsonic_jukebox_settings WHERE user_id=$1 AND jukebox_zone_id=$2", a.user, a.keep.zone)
		if i < 3 {
			d, z := a.keep.device, a.extra.zone
			if i == 0 {
				d, z = a.extra.device, a.keep.zone
			}
			check(1, "SELECT count(*) FROM playback_group_members WHERE user_id=$1", a.user)
			check(1, "SELECT count(*) FROM playback_group_members WHERE device_id=$1 AND leader_zone_id=$2", d, z)
		}
	}
	check(1, "SELECT count(*) FROM playback_group_members WHERE user_id=$1 AND leader_zone_id=$2 AND device_id=$3", members[3].user, members[3].keep.zone, members[3].extra.device)
	check(1, "SELECT count(*) FROM playback_group_members WHERE user_id=$1", members[3].user)
	var ids string
	if err := f.database.QueryRow("SELECT string_agg(device_id::text,',' ORDER BY ordinal) FROM playback_group_members WHERE leader_zone_id=$1", members[4].keep.zone).Scan(&ids); err != nil || ids != strings.Join(capacityOrder, ",") {
		t.Fatalf("容量或顺序=%s，期望=%v，错误=%v", ids, capacityOrder, err)
	}
	a := members[2]
	exec("INSERT INTO upnp_device_grants(udn,user_id) VALUES($1,$2)", r.udn, a.user)
	exec("DELETE FROM playback_group_members WHERE device_id=$1", a.keep.device)
	exec("INSERT INTO playback_group_members(device_id,user_id,leader_zone_id,ordinal) VALUES($1,$2,$3,1)", a.keep.device, a.user, a.extra.zone)
	f.shutdown()
	if err := f.app.WaitForZones(t.Context()); err != nil {
		t.Fatal(err)
	}
	apply := func(name string) {
		t.Helper()
		raw, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(raw))
	}
	exec("DELETE FROM upnp_device_grants WHERE udn=$1 AND user_id=$2", r.udn, members[0].user)
	apply("0170_sonos_devices.down.sql")
	check(0, "SELECT count(*) FROM upnp_device_grants WHERE user_id=$1", members[0].user)
	check(1, "SELECT count(*) FROM upnp_device_grants WHERE user_id=$1 AND udn=$2", members[1].user, air)
	for _, a := range members {
		check(1, "SELECT count(*) FROM playback_devices WHERE id=$1 AND external_id=$2 AND kind='upnp'", a.keep.device, native)
		check(1, "SELECT count(*) FROM playback_devices WHERE id=$1 AND external_id=$2 AND kind='airplay'", a.old.device, air)
	}
	check(1, "SELECT count(*) FROM upnp_device_grants WHERE user_id=$1 AND udn=$2", a.user, native)
	check(1, "SELECT count(*) FROM playback_group_members WHERE device_id=$1 AND leader_zone_id=$2", a.keep.device, a.extra.zone)
	apply("0170_sonos_devices.sql")
	check(0, "SELECT count(*) FROM sonos_device_aliases")
	for _, a := range members {
		check(3, "SELECT count(*) FROM playback_zones z JOIN playback_queue_entries q ON q.zone_id=z.id AND q.entry_id=z.current_entry_id WHERE z.user_id=$1 AND NOT archived", a.user)
	}
	t.Logf("账号 %d，降级再升级后保留队列 %d", len(members), len(members)*3)
}

func TestPostgreSQLSonosAPISamples(t *testing.T) {
	f := newUPnPFixture(t, false)
	f.enable(t)
	h := &fakerenderer.Household{ID: "house"}
	a, b := sonosRenderer(t, h, sonosRoom(1)), sonosRenderer(t, h, sonosRoom(2))
	samples := newAPISampleRecorder(t, f.integrationTestApplication)
	samples.scope = "sonos"
	mustExec(t, f.integrationTestApplication, "UPDATE users SET username='listener' WHERE id=$1", f.admin.id)
	resp := f.add(t, a)
	addr := a.address
	if d := zonesSampleDecode[devices.AdminDevice](t, resp, 200); d.Address != addr || d.Kind != "sonos" || d.Capabilities.Sonos == nil {
		t.Fatalf("设备行 %+v", d)
	}
	raw := strings.ReplaceAll(resp.Body.String(), addr, "http://192.168.44.2:49152/description.xml")
	resp.Body.Reset()
	resp.Body.WriteString(raw)
	samples.record("sonos/admin-device", resp, 200)
	f.device(t, &f.admin, a)
	f.add(t, b)
	leader, member := f.device(t, &f.admin, a), f.device(t, &f.admin, b)
	if activated := f.activate(t, &f.admin, leader, false); activated.Code != 200 {
		t.Fatal(activated.Body)
	}
	sonosMembership(t, f, leader, member, true)
	waitSonosMember(t, f, leader, member, "active")
	snap := f.request(t, "GET", zonesSamplePrefix, nil, &f.admin, nil)
	if !strings.Contains(snap.Body.String(), `"protocol":"sonos"`) || strings.Contains(snap.Body.String(), "sync_delay_ms") {
		t.Fatal(snap.Body)
	}
	// 设备发现与播放区事件使用独立时钟，只比较各自的时间格式。
	var body map[string]json.RawMessage
	if err := json.Unmarshal(snap.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(body["devices"], &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var seen time.Time
		if err := json.Unmarshal(row["last_seen_at"], &seen); err != nil || seen.IsZero() {
			t.Fatalf("last_seen_at=%s", row["last_seen_at"])
		}
		row["last_seen_at"] = json.RawMessage(`"2020-01-01T00:00:00Z"`)
	}
	var err error
	body["devices"], err = json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	snap.Body.Reset()
	if err = json.NewEncoder(snap.Body).Encode(body); err != nil {
		t.Fatal(err)
	}
	samples.record("sonos/playback-snapshot", snap, 200, leader.DeviceID, member.DeviceID, leader.ZoneID, member.ZoneID)
	samples.finish()
}

func TestPostgreSQLSonosPairingUsesAirPlayKey(t *testing.T) {
	f := newUPnPFixture(t, false)
	f.enable(t)
	room := sonosRoom(1)
	r := sonosRenderer(t, &fakerenderer.Household{ID: "H"}, room)
	f.add(t, r)
	receiver := airPlayPINFixture(t)
	const id = "02:00:00:00:00:01"
	advertiseAirPlayFixture(t, mdns.Entry{Service: "_airplay._tcp.local.", Instance: "Sonos One", IP: receiver.Addr(), Port: receiver.Port(), TXT: map[string]string{"deviceid": id, "model": "Sonos One"}})
	f.wait(t, 8*time.Second, "发现关联端点", func() bool { return len(f.device(t, &f.admin, r).Capabilities.GroupProtocols) == 2 })
	path := upnpAdmin + "/devices/"
	resp := f.request(t, "POST", path+r.udn+"/pair/start", nil, &f.admin, nil)
	if resp.Code != 204 {
		t.Fatalf("通过 Sonos 键开始配对=%d %s", resp.Code, resp.Body)
	}
	requireAPIError(t, f.request(t, "POST", path+"airplay:"+id+"/pair/start", nil, &f.admin, nil), 409, "pairing_busy")
	store := airplay.NewCredentialStore(f.database, newInstanceSecrets(f.dataDirectory))
	if err := store.Save(t.Context(), "airplay:"+id, hap.Credentials{ControllerID: "synthetic-controller", AccessoryID: "synthetic-accessory", ControllerSeed: bytes.Repeat([]byte{0x52}, 32), AccessoryPublicKey: bytes.Repeat([]byte{0x27}, 32)}); err != nil {
		t.Fatal(err)
	}
	list := zonesSampleDecode[struct{ Items []devices.AdminDevice }](t, f.request(t, "GET", upnpAdmin+"/devices", nil, &f.admin, nil), 200)
	if len(list.Items) != 1 || list.Items[0].UDN != r.udn || list.Items[0].Capabilities.AirPlay == nil || !list.Items[0].Capabilities.AirPlay.Paired {
		t.Fatal("Sonos 设备未读到原 AirPlay 键的配对记录")
	}
}

func TestPostgreSQLSonosRAOPOnly(t *testing.T) {
	f := newUPnPFixture(t, false)
	// 关联前原 AirPlay 房间与另一接收端已有合法的编组。
	previous, previousZone, home := uuid.New(), uuid.New(), uuid.New()
	for _, row := range []struct{ id, zone, key string }{{previous, previousZone, "airplay:02:00:00:00:00:01"}, {home, uuid.New(), "airplay:02:00:00:00:00:99"}} {
		mustExec(t, f.integrationTestApplication, "INSERT INTO playback_devices(id,user_id,kind,name,max_sample_rate,external_id) VALUES($1,$2,'airplay','合成接收端',44100,$3)", row.id, f.admin.id, row.key)
		mustExec(t, f.integrationTestApplication, "INSERT INTO playback_zones(id,user_id,device_id) VALUES($1,$2,$3)", row.zone, f.admin.id, row.id)
	}
	mustExec(t, f.integrationTestApplication, "INSERT INTO playback_group_members(device_id,user_id,leader_zone_id,ordinal) VALUES($1,$2,$3,1)", home, f.admin.id, previousZone)
	f.enable(t)
	r := sonosRenderer(t, &fakerenderer.Household{ID: "H"}, sonosRoom(1))
	f.add(t, r)
	addr := netip.MustParseAddrPort(strings.Split(strings.TrimPrefix(r.address, "http://"), "/")[0])
	advertiseAirPlayFixture(t, mdns.Entry{Service: "_raop._tcp.local.", Instance: "020000000001@Test", IP: addr.Addr(), Port: 7000, TXT: map[string]string{"am": "Sonos", "et": "0"}})
	f.wait(t, 8*time.Second, "RAOP 端点关联至物理房间", func() bool {
		list := zonesSampleDecode[struct{ Items []devices.AdminDevice }](t, f.request(t, "GET", upnpAdmin+"/devices", nil, &f.admin, nil), 200)
		if len(list.Items) != 1 {
			return false
		}
		d := list.Items[0]
		return d.UDN == r.udn && d.Capabilities.AirPlay != nil && d.Capabilities.AirPlay.RAOPAddress != "" && d.Capabilities.AirPlay.AirPlayAddress == ""
	})
	if d := f.device(t, &f.admin, r); !slices.Equal(d.Capabilities.GroupProtocols, []string{"sonos"}) {
		t.Fatalf("只有 RAOP 时编组协议=%v", d.Capabilities.GroupProtocols)
	}
	var count int
	if err := f.database.QueryRow("SELECT count(*) FROM playback_group_members WHERE user_id=$1", f.admin.id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("仅 RAOP 的 Sonos 与另一 AirPlay 成员不兼容，仍有 %d 条关系：%v", count, err)
	}
}
