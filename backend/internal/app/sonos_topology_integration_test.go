package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func sonosControl(t *testing.T, r *upnpTestRenderer) upnp.Device {
	t.Helper()
	d, err := upnp.ManualDescription(t.Context(), r.address)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPostgreSQLSonosBeforePlay(t *testing.T) {
	for _, coordinator := range []bool{false, true} {
		label := "member"
		if coordinator {
			label = "coordinator"
		}
		t.Run(label, func(t *testing.T) {
			h := &fakerenderer.Household{ID: "house"}
			a, b, c := sonosRoom(1), sonosRoom(2), sonosRoom(3)
			selected, other, last := sonosRenderer(t, h, a), sonosRenderer(t, h, b), sonosRenderer(t, h, c)
			f := newUPnPFixture(t, true)
			f.enable(t)
			for _, r := range []*upnpTestRenderer{selected, other, last} {
				f.add(t, r)
			}
			leader := b.UUID
			source := other
			if coordinator {
				leader = a.UUID
				source = selected
			}
			for _, r := range []fakerenderer.SonosRoom{a, b, c} {
				if r.UUID != leader {
					if err := h.Regroup(r.UUID, leader); err != nil {
						t.Fatal(err)
					}
				}
			}
			external := httptest.NewUnstartedServer(nil)
			external.Listener.Close()
			external.Listener = lanTestListener(t)
			audio := make([]byte, 2<<20)
			external.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.ServeContent(w, r, "source.wav", time.Time{}, bytes.NewReader(audio))
			})
			external.Start()
			defer external.Close()
			uri := external.URL + "/source.wav"
			dev := sonosControl(t, source)
			if err := dev.SetAVTransportURI(t.Context(), uri, ""); err != nil {
				t.Fatal(err)
			}
			if err := dev.Play(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.wait(t, 4*time.Second, "外部音乐播放", func() bool { return source.State().BytesRead > 0 })
			f.play(t, &f.admin, f.device(t, &f.admin, selected), f.tracks(t, 12))
			f.wait(t, 8*time.Second, "选中房间开始播放自己的曲目", func() bool {
				return selected.State().URI != uri && selected.State().BytesRead > 0 && selected.State().TransportState == "PLAYING"
			})
			action := "BecomeCoordinatorOfStandaloneGroup"
			if coordinator {
				action = "DelegateGroupCoordinationTo"
			}
			actions := selected.transportActions()
			idx := slices.Index(actions, action)
			if idx < 0 || !slices.Contains(actions[idx+1:], "SetAVTransportURI") {
				t.Fatalf("起播动作顺序=%v", actions)
			}
			state, err := dev.GetZoneGroupState(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{b.UUID, c.UUID} {
				g, ok := state.RoomGroup(id)
				if !ok || g.Coordinator != b.UUID {
					t.Fatalf("其余房间拓扑=%+v", state)
				}
			}
			if s := other.State(); s.URI != uri || s.TransportState != "PLAYING" {
				t.Fatalf("其余房间媒体被打断 %+v", s)
			}
		})
	}
}

func TestPostgreSQLSonosRestartAfterExternalMove(t *testing.T) {
	for _, op := range []string{"external", "remove-before-activate"} {
		t.Run(op, func(t *testing.T) { sonosRestartAction(t, op) })
	}
}
func sonosRestartAction(t *testing.T, op string) {
	h := &fakerenderer.Household{ID: "house"}
	a, b, c := sonosRoom(1), sonosRoom(2), sonosRoom(3)
	var mu sync.Mutex
	var actions []string
	capture := false
	hook := func(action string, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if capture {
			actions = append(actions, action)
		}
	}
	r := newTestRenderer(t, fakerenderer.Options{Household: h, Sonos: &a}, hook)
	m := newTestRenderer(t, fakerenderer.Options{Household: h, Sonos: &b}, hook)
	sonosRenderer(t, h, c)
	f := newUPnPFixture(t, false)
	f.enable(t)
	f.add(t, r)
	f.add(t, m)
	leader, member := f.device(t, &f.admin, r), f.device(t, &f.admin, m)
	if resp := f.activate(t, &f.admin, leader, false); resp.Code != 200 {
		t.Fatal(resp.Body)
	}
	sonosMembership(t, f, leader, member, true)
	waitSonosMember(t, f, leader, member, "active")
	f.shutdown()
	if err := f.app.WaitForZones(t.Context()); err != nil {
		t.Fatal(err)
	}
	if op == "external" {
		if err := h.Regroup(b.UUID, c.UUID); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	restarted := New(ctx, config.Server{DataDirectory: f.dataDirectory, LANURL: f.server.URL}, f.database, testFrontend(), slog.New(slog.NewTextHandler(io.Discard, nil)), withPausedScanTimers, func(o *options) { o.disableProgram = true; o.disableModel = true; o.pauseCatalogMaintenance = true })
	defer func() {
		cancel()
		for _, wait := range []func(context.Context) error{restarted.WaitForZones, restarted.WaitForScanScheduler, restarted.WaitForCatalogMaintenance, restarted.WaitForScans} {
			if err := wait(t.Context()); err != nil {
				t.Error(err)
			}
		}
	}()
	f.handler = restarted.Handler()
	f.wait(t, 8*time.Second, "重启后重新发现主设备", func() bool { d, ok := deviceFor(f.snapshot(t, &f.admin), r.udn); return ok && d.Online })
	if op == "remove-before-activate" {
		sonosMembership(t, f, leader, member, false)
		d := sonosControl(t, m)
		if err := d.WaitStandalone(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	mu.Lock()
	capture = true
	mu.Unlock()
	if resp := f.activate(t, &f.admin, leader, false); resp.Code != 200 {
		t.Fatal(resp.Body)
	}
	f.wait(t, 10*time.Second, "恢复时丢弃已转给其他组的成员", func() bool { return f.zone(t, &f.admin, leader).Group == nil })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(actions, "GetZoneGroupState") || slices.Contains(actions, "SetAVTransportURI") || slices.Contains(actions, "BecomeCoordinatorOfStandaloneGroup") || m.State().URI != "x-rincon:"+c.UUID {
		t.Fatalf("重启后夺回房间，动作=%v，媒体=%s", actions, m.State().URI)
	}
}

func TestPostgreSQLSonosFixedVolume(t *testing.T) {
	h := &fakerenderer.Household{ID: "house"}
	b := sonosRoom(2)
	r, m := sonosRenderer(t, h, sonosRoom(1)), sonosRenderer(t, h, b)
	m.fixedVolume.Store(true)
	f := newUPnPFixture(t, false)
	f.enable(t)
	f.add(t, r)
	f.add(t, m)
	leader, member := f.device(t, &f.admin, r), f.device(t, &f.admin, m)
	before := m.State().Volume
	if res := f.activate(t, &f.admin, leader, false); res.Code != 200 {
		t.Fatal(res.Body)
	}
	sonosMembership(t, f, leader, member, true)
	waitSonosMember(t, f, leader, member, "active")
	res := f.request(t, "PUT", zonesSamplePrefix+"/zones/"+leader.ZoneID+"/group/volume", map[string]float64{"volume": .8}, &f.admin, nil)
	if res.Code != 200 {
		t.Fatal(res.Body)
	}
	f.wait(t, 8*time.Second, "主设备音量变化", func() bool { return r.State().Volume == 80 })
	m.mu.Lock()
	defer m.mu.Unlock()
	if member.Capabilities.Volume != "fixed" || m.State().Volume != before || slices.Contains(m.actions, "SetVolume") {
		t.Fatalf("固定音量=%d 动作=%v", m.State().Volume, m.actions)
	}
}

func TestPostgreSQLSonosRemoveDuringJoin(t *testing.T) {
	h := &fakerenderer.Household{ID: "house"}
	lead, mem := sonosRoom(1), sonosRoom(2)
	r := sonosRenderer(t, h, lead)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	first := sync.OnceFunc(func() { close(entered); <-release })
	m := newTestRenderer(t, fakerenderer.Options{Household: h, Sonos: &mem}, func(action string, _ *http.Request) {
		if action == "SetAVTransportURI" {
			first()
		}
	})
	f := newUPnPFixture(t, false)
	defer unblock()
	f.enable(t)
	f.add(t, r)
	f.add(t, m)
	leader, member := f.device(t, &f.admin, r), f.device(t, &f.admin, m)
	if res := f.activate(t, &f.admin, leader, false); res.Code != 200 {
		t.Fatal(res.Body)
	}
	sonosMembership(t, f, leader, member, true)
	select {
	case <-entered:
	case <-time.After(8 * time.Second):
		t.Fatal("没有发出物理加入请求")
	}
	begun := make(chan struct{})
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		close(begun)
		result <- f.request(t, "DELETE", zonesSamplePrefix+"/zones/"+leader.ZoneID+"/group/members/"+member.DeviceID, nil, &f.admin, nil)
	}()
	<-begun
	select {
	case res := <-result:
		t.Fatalf("物理加入尚未完成，移出已结束=%d", res.Code)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	select {
	case res := <-result:
		if res.Code != 200 {
			t.Fatal(res.Body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("等待移出完成超时")
	}
	state, err := sonosControl(t, m).GetZoneGroupState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	group, ok := state.RoomGroup(mem.UUID)
	if !ok || group.Coordinator != mem.UUID || f.zone(t, &f.admin, leader).Group != nil {
		t.Fatalf("移出后拓扑=%+v", group)
	}
}

func TestPostgreSQLSonosFirstNativeJoinAfterMerge(t *testing.T) {
	f := newUPnPFixture(t, false)
	h := &fakerenderer.Household{ID: "house"}
	rooms := []fakerenderer.SonosRoom{sonosRoom(1), sonosRoom(2)}
	renderers := []*upnpTestRenderer{sonosRenderer(t, h, rooms[0]), sonosRenderer(t, h, rooms[1])}
	type oldRow struct{ device, zone, mac string }
	var rows []oldRow
	for i := range rooms {
		row := oldRow{device: uuid.New(), zone: uuid.New(), mac: fmt.Sprintf("02:00:00:00:00:%02X", i+1)}
		mustExec(t, f.integrationTestApplication, "INSERT INTO playback_devices(id,user_id,kind,name,max_sample_rate,external_id) VALUES($1,$2,'airplay',$3,44100,$4)", row.device, f.admin.id, rooms[i].Name, "airplay:"+row.mac)
		mustExec(t, f.integrationTestApplication, "INSERT INTO playback_zones(id,user_id,device_id) VALUES($1,$2,$3)", row.zone, f.admin.id, row.device)
		rows = append(rows, row)
	}
	mustExec(t, f.integrationTestApplication, "INSERT INTO playback_group_members(device_id,user_id,leader_zone_id,ordinal) VALUES($1,$2,$3,1)", rows[1].device, f.admin.id, rows[0].zone)
	f.enable(t)
	for i, r := range renderers {
		advertiseSonosAirPlay(t, rows[i].mac)
		f.wait(t, 8*time.Second, "原 AirPlay 端点上线", func() bool {
			return strings.Contains(f.request(t, "GET", upnpAdmin+"/devices", nil, &f.admin, nil).Body.String(), "airplay:"+rows[i].mac)
		})
		f.add(t, r)
	}
	leader, member := f.device(t, &f.admin, renderers[0]), f.device(t, &f.admin, renderers[1])
	if leader.ZoneID != rows[0].zone || member.DeviceID != rows[1].device {
		t.Fatal("原 AirPlay 组所用身份丢失")
	}
	checkConfirmed := func(want bool) {
		t.Helper()
		var confirmed bool
		err := f.database.QueryRow("SELECT sonos_confirmed FROM playback_group_members WHERE leader_zone_id=$1 AND device_id=$2", leader.ZoneID, member.DeviceID).Scan(&confirmed)
		if err != nil || confirmed != want {
			t.Fatalf("成员确认位=%t，期望 %t，错误 %v", confirmed, want, err)
		}
	}
	checkConfirmed(false)
	if res := f.activate(t, &f.admin, leader, false); res.Code != 200 {
		t.Fatal(res.Body)
	}
	waitSonosMember(t, f, leader, member, "active")
	checkConfirmed(true)
	if got := renderers[1].State().URI; got != "x-rincon:"+rooms[0].UUID {
		t.Fatalf("首次原生恢复后成员 URI=%q", got)
	}
}
