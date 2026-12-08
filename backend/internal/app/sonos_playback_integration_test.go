package app

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices"
	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

func sonosRoom(i int) fakerenderer.SonosRoom {
	return fakerenderer.SonosRoom{UUID: fmt.Sprintf("RINCON_0200000000%02X01400", i), Name: fmt.Sprintf("房间 %d", i), Model: "Sonos One", ModelNumber: "S18", Generation: "S2"}
}

func sonosRenderer(t *testing.T, h *fakerenderer.Household, room fakerenderer.SonosRoom) *upnpTestRenderer {
	t.Helper()
	return newTestRenderer(t, fakerenderer.Options{Household: h, Sonos: &room}, nil)
}

func TestPostgreSQLSonosVisibleRooms(t *testing.T) {
	h := &fakerenderer.Household{ID: "house-A"}
	primary := sonosRoom(1)
	f := newUPnPFixture(t, false)
	f.enable(t)
	for i := 1; i <= 4; i++ {
		room := sonosRoom(i)
		switch i {
		case 2:
			room.StereoOf = primary.UUID
		case 3:
			room.SatelliteOf = primary.UUID
		case 4:
			room.Bridge = true
		}
		r := sonosRenderer(t, h, room)
		d, err := upnp.ManualDescription(t.Context(), r.address)
		if err != nil {
			t.Fatal(err)
		}
		if d.Sonos.Visible != (i == 1) {
			t.Fatalf("%s 可见=%t", room.Name, d.Sonos.Visible)
		}
		resp := f.request(t, "POST", upnpAdmin+"/devices", map[string]string{"address": r.address}, &f.admin, nil)
		if i == 1 && resp.Code != 200 {
			t.Fatal(resp.Body)
		}
	}
	rows := zonesSampleDecode[struct{ Items []devices.AdminDevice }](t, f.request(t, "GET", upnpAdmin+"/devices", nil, &f.admin, nil), 200)
	if len(rows.Items) != 1 || rows.Items[0].UDN != "sonos:"+primary.UUID {
		t.Fatalf("可见房间 = %+v", rows.Items)
	}
	if snap := f.snapshot(t, &f.admin); len(snap.Devices) != 1 || snap.Devices[0].ExternalID != "sonos:"+primary.UUID {
		t.Fatalf("播放区候选 = %+v", snap.Devices)
	}
}

func TestPostgreSQLSonosSignedFile(t *testing.T) {
	for _, tc := range []struct {
		generation string
		bits       int
	}{{"S1", 16}, {"S2", 24}, {"", 16}} {
		t.Run(fmt.Sprintf("%s-%dbit", tc.generation, tc.bits), func(t *testing.T) {
			room := sonosRoom(1)
			room.Generation = tc.generation
			r := sonosRenderer(t, &fakerenderer.Household{ID: "house"}, room)
			f := newUPnPFixture(t, true)
			f.enable(t)
			f.add(t, r)
			d := f.device(t, &f.admin, r)
			rate, channels := 44100, 2
			if tc.generation == "S2" {
				rate, channels = 48000, 1
			}
			track := f.addTrackWithChannels(t, createPlaybackLibrary(t, f.integrationTestApplication), 0, rate, 30, channels)
			f.play(t, &f.admin, d, []string{track})
			f.wait(t, 8*time.Second, "收到原生 FLAC", func() bool { return r.State().BytesRead > 0 })
			state := r.State()
			if state.SampleRate != rate || state.BitDepth != tc.bits || !strings.Contains(state.URI, "/sonos/streams/") {
				t.Fatalf("输出 %s %d 位", state.URI, state.BitDepth)
			}
			files, err := filepath.Glob(filepath.Join(f.dataDirectory, "sonos-*.flac"))
			if err != nil || len(files) != 1 {
				t.Fatalf("渲染文件 %v，错误 %v", files, err)
			}
			seq := f.zone(t, &f.admin, d).Stream.Seq
			get := func(method, span string, status int) ([]byte, http.Header) {
				req, err := http.NewRequestWithContext(t.Context(), method, state.URI, nil)
				if err != nil {
					t.Fatal(err)
				}
				if span != "" {
					req.Header.Set("Range", span)
				}
				resp, err := f.server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				data, err := io.ReadAll(resp.Body)
				if err != nil || resp.StatusCode != status {
					t.Fatalf("%s %s 状态=%d 读取=%v", method, span, resp.StatusCode, err)
				}
				return data, resp.Header
			}
			head, h := get("HEAD", "", 200)
			full, _ := get("GET", "", 200)
			again, _ := get("GET", "", 200)
			part, p := get("GET", "bytes=9-37", 206)
			if len(head) != 0 || h.Get("Accept-Ranges") != "bytes" || h.Get("Content-Length") != fmt.Sprint(len(full)) || !bytes.HasPrefix(full, []byte("fLaC")) || !bytes.Equal(full, again) || len(full) < 38 || !bytes.Equal(full[9:38], part) || p.Get("Content-Range") != fmt.Sprintf("bytes 9-37/%d", len(full)) {
				t.Fatalf("HEAD=%v 完整长度=%d，Range=%v", h, len(full), p)
			}
			if len(full) < 22 || int((full[20]>>1)&7)+1 != 2 {
				t.Fatal("FLAC STREAMINFO 未报告双声道")
			}
			tail, _ := get("GET", "bytes=-15", 206)
			first, _ := get("GET", "bytes=0-3", 206)
			if !bytes.Equal(tail, full[len(full)-15:]) || !bytes.Equal(first, full[:4]) {
				t.Fatal("首尾 Range 内容不符")
			}
			get("GET", fmt.Sprintf("bytes=%d-", len(full)), 416)
			if tc.generation == "S2" {
				path := strings.TrimPrefix(state.URI, f.server.URL)
				requireAPIError(t, upnpRouteRequest(t, f, "GET", path, "192.0.2.5:9000"), 404, "not_found")
				for i := 1; i <= 30; i++ {
					res := upnpRouteRequest(t, f, "HEAD", "/sonos/streams/invalid/audio.flac", "192.168.13.9:8000")
					if i == 30 {
						requireTooManyAttempts(t, res, "60")
					} else {
						requireAPIError(t, res, 404, "not_found")
					}
				}
				requireTooManyAttempts(t, upnpRouteRequest(t, f, "HEAD", path, "192.168.13.9:8000"), "60")
			}
			t.Logf("FLAC 长度 %d 字节，采样率 %d Hz，位深 %d", len(full), state.SampleRate, state.BitDepth)
			if got := f.zone(t, &f.admin, d).Stream; got == nil || got.Seq != seq {
				t.Fatalf("重复 GET 后流变化 %+v", got)
			}
			f.command(t, &f.admin, d, map[string]any{"command": "seek", "position_seconds": 12})
			f.wait(t, 6*time.Second, "定位后撤销旧文件", func() bool { return r.State().URI != state.URI })
			get("HEAD", "", 404)
			if present, _ := filepath.Glob(files[0]); len(present) != 0 {
				t.Fatalf("句柄释放后文件仍在 %v", present)
			}
		})
	}
}

func TestPostgreSQLSonosNextTrack(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("DisableSetNext=%t", disabled), func(t *testing.T) {
			room := sonosRoom(1)
			room.DisableSetNext = disabled
			r := sonosRenderer(t, &fakerenderer.Household{ID: "house"}, room)
			f := newUPnPFixture(t, true)
			f.enable(t)
			f.add(t, r)
			d := f.device(t, &f.admin, r)
			tracks := f.tracks(t, 5, 5)
			f.play(t, &f.admin, d, tracks)
			f.wait(t, 20*time.Second, "两首结束", func() bool { return len(r.State().Tracks) >= 2 && f.zone(t, &f.admin, d).Intent == "pause" })
			st := r.State()
			actions := r.transportActions()
			sets := 0
			for _, a := range actions {
				if a == "SetAVTransportURI" {
					sets++
				}
			}
			want := 1
			if disabled {
				want = 2
			}
			if !slices.Contains(actions, "SetNextAVTransportURI") || sets != want || len(st.Tracks) != 2 || st.Tracks[0].URI == st.Tracks[1].URI || st.Tracks[1].Frames <= 0 {
				t.Fatalf("曲目=%+v SOAP=%v", st.Tracks, actions)
			}
		})
	}
}

func sonosMembership(t *testing.T, f *upnpFixture, leader, member zones.Device, add bool) zones.Zone {
	t.Helper()
	path := zonesSamplePrefix + "/zones/" + leader.ZoneID + "/group/members"
	method := "POST"
	var body any = map[string]string{"device_id": member.DeviceID}
	if !add {
		method = "DELETE"
		path += "/" + member.DeviceID
		body = nil
	}
	result := zonesSampleDecode[zones.RegisterDeviceResult](t, f.request(t, method, path, body, &f.admin, nil), 200)
	return result.Zone
}

func waitSonosMember(t *testing.T, f *upnpFixture, leader, member zones.Device, state string) {
	t.Helper()
	f.wait(t, 10*time.Second, "成员状态 "+state, func() bool {
		z := f.zone(t, &f.admin, leader)
		return z.Group != nil && slices.Contains(z.Group.Members, zones.GroupMemberState{DeviceID: member.DeviceID, State: state})
	})
}

func TestPostgreSQLSonosExternalGrouping(t *testing.T) {
	for _, scenario := range []string{"member-moved", "dissolved", "leader-moved", "media-replaced", "absent-and-back", "remove", "volume"} {
		t.Run(scenario, func(t *testing.T) {
			h := &fakerenderer.Household{ID: "house"}
			a, b, c := sonosRoom(1), sonosRoom(2), sonosRoom(3)
			lr, mr, other := sonosRenderer(t, h, a), sonosRenderer(t, h, b), sonosRenderer(t, h, c)
			f := newUPnPFixture(t, true)
			f.enable(t)
			for _, r := range []*upnpTestRenderer{lr, mr, other} {
				f.add(t, r)
			}
			leader, member := f.device(t, &f.admin, lr), f.device(t, &f.admin, mr)
			observer := f.createUser(t, "user")
			f.play(t, &f.admin, leader, f.tracks(t, 55))
			f.wait(t, 8*time.Second, "主设备开始播放", func() bool { return lr.State().BytesRead > 0 })
			sonosMembership(t, f, leader, member, true)
			waitSonosMember(t, f, leader, member, "active")
			if e := f.device(t, &observer, mr); e.OccupiedBy == nil || e.OccupiedBy.UserID != f.admin.id {
				t.Fatal("外部账号未见成员占用")
			}
			if st := mr.State(); st.URI != "x-rincon:"+a.UUID || len(st.Tracks) != 0 {
				t.Fatalf("成员媒体 %+v", st)
			}
			if scenario == "member-moved" {
				third := f.device(t, &f.admin, other)
				sonosMembership(t, f, leader, third, true)
				waitSonosMember(t, f, leader, third, "active")
			}
			external := func(room, to string) {
				t.Helper()
				if err := h.Regroup(room, to); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "volume":
				zonesSampleDecode[zones.DeviceResult](t, f.request(t, "PUT", zonesSamplePrefix+"/devices/"+member.DeviceID+"/volume", map[string]any{"volume": 0.25, "muted": false}, &f.admin, nil), 200)
				f.wait(t, 5*time.Second, "成员独立音量", func() bool { return mr.State().Volume == 25 && lr.State().Volume == 50 })
				resp := f.request(t, "PUT", zonesSamplePrefix+"/zones/"+leader.ZoneID+"/group/volume", map[string]float64{"volume": .8}, &f.admin, nil)
				if resp.Code != 200 {
					t.Fatal(resp.Body)
				}
				f.wait(t, 8*time.Second, "按比例设音量", func() bool { return mr.State().Volume == 40 && lr.State().Volume == 80 })
				d, err := upnp.ManualDescription(t.Context(), mr.address)
				if err != nil {
					t.Fatal(err)
				}
				if err = d.SetVolume(t.Context(), 37); err != nil {
					t.Fatal(err)
				}
				f.wait(t, 10*time.Second, "外部音量", func() bool { return f.device(t, &f.admin, mr).Volume == .37 })
				return
			case "absent-and-back":
				mr.Close()
				waitSonosMember(t, f, leader, member, "offline")
				back := sonosRenderer(t, h, b)
				f.add(t, back)
				waitSonosMember(t, f, leader, member, "active")
				if back.State().URI != "x-rincon:"+a.UUID {
					t.Fatal("重现后未重新加入")
				}
				return
			case "leader-moved", "media-replaced":
				f.wait(t, 5*time.Second, "位置保存前", func() bool { return f.zone(t, &f.admin, leader).Position.Seconds >= 1 })
				if scenario == "leader-moved" {
					external(a.UUID, c.UUID)
				} else {
					d, err := upnp.ManualDescription(t.Context(), lr.address)
					if err != nil {
						t.Fatal(err)
					}
					if err = d.SetAVTransportURI(t.Context(), f.server.URL+"/external.flac", ""); err != nil {
						t.Fatal(err)
					}
				}
				f.wait(t, 10*time.Second, "外部接管后保存与暂停", func() bool {
					z := f.zone(t, &f.admin, leader)
					return z.Intent == "pause" && z.Position.Seconds >= 1 && f.device(t, &observer, lr).OccupiedBy == nil
				})
				wantURI := f.server.URL + "/external.flac"
				if scenario == "leader-moved" {
					wantURI = "x-rincon:" + c.UUID
				}
				if lr.State().URI != wantURI {
					t.Fatalf("外部媒体被覆盖 %s", lr.State().URI)
				}
				if scenario == "leader-moved" {
					var edges int
					if err := f.database.QueryRow("SELECT count(*) FROM playback_group_members WHERE leader_zone_id=$1", leader.ZoneID).Scan(&edges); err != nil {
						t.Fatal(err)
					}
					if z, m := f.zone(t, &f.admin, leader), f.device(t, &f.admin, mr); z.Group != nil || m.Group != nil || edges != 0 || f.device(t, &observer, mr).OccupiedBy != nil {
						t.Errorf("外部接管已释放主租约，旧组仍在：主=%+v 成员=%+v 数据库关系=%d", z.Group, m.Group, edges)
					}
					if res := f.activate(t, &f.admin, leader, false); res.Code != 200 {
						t.Fatal(res.Body)
					}
					f.command(t, &f.admin, leader, map[string]any{"command": "play"})
					f.wait(t, 8*time.Second, "显式起播重新独立", func() bool { return strings.Contains(lr.State().URI, "/sonos/streams/") && lr.State().BytesRead > 0 })
				}

				return
			case "member-moved":
				fourth := sonosRoom(4)
				sonosRenderer(t, h, fourth)
				external(b.UUID, fourth.UUID)
			case "dissolved":
				external(b.UUID, b.UUID)
			case "remove":
				sonosMembership(t, f, leader, member, false)
			}
			f.wait(t, 10*time.Second, "关系和租约释放", func() bool {
				z := f.zone(t, &f.admin, leader)
				m := f.device(t, &f.admin, mr)
				groupOK := z.Group == nil
				if scenario == "member-moved" {
					groupOK = z.Group != nil && len(z.Group.Members) == 1 && z.Group.Members[0].DeviceID != member.DeviceID
				}
				return groupOK && m.Group == nil && f.zone(t, &f.admin, member).Intent == "pause" && z.Intent == "play" && f.device(t, &observer, mr).OccupiedBy == nil
			})
			var count int
			if err := f.database.QueryRow("SELECT count(*) FROM playback_group_members WHERE device_id=$1", member.DeviceID).Scan(&count); err != nil || count != 0 {
				t.Fatalf("持久关系=%d %v", count, err)
			}
			if scenario == "remove" && !slices.Contains(mr.transportActions(), "BecomeCoordinatorOfStandaloneGroup") {
				t.Fatal("移出未独立化")
			}
		})
	}
}

func TestPostgreSQLSonosRevokesPreparedNext(t *testing.T) {
	for _, op := range []string{"queue", "seek", "release"} {
		t.Run(op, func(t *testing.T) {
			f := newUPnPFixture(t, true)
			f.enable(t)
			r := sonosRenderer(t, &fakerenderer.Household{ID: "H"}, sonosRoom(1))
			f.add(t, r)
			d := f.device(t, &f.admin, r)
			tracks := f.tracks(t, 20, 6, 8)
			f.play(t, &f.admin, d, tracks)
			f.wait(t, 8*time.Second, "预置第二首 URI", func() bool { return r.State().NextURI != "" })
			initial := r.State()
			old := initial.NextURI
			path := strings.TrimPrefix(old, f.server.URL)
			if res := upnpRouteRequest(t, f, "HEAD", path, "192.168.1.1:9000"); res.Code != 200 {
				t.Fatalf("预置曲目无法取流=%d", res.Code)
			}
			switch op {
			case "queue":
				q := zonesSampleDecode[zones.QueueResult](t, f.request(t, "GET", zonesSamplePrefix+"/zones/"+d.ZoneID+"/queue", nil, &f.admin, nil), 200)
				f.command(t, &f.admin, d, map[string]any{"command": "remove_entry", "entry_id": q.Entries[1].EntryID})
			case "seek":
				f.command(t, &f.admin, d, map[string]any{"command": "seek", "position_seconds": 3})
			case "release":
				res := f.request(t, "PUT", upnpAdmin+"/settings", map[string]bool{"enabled": false}, &f.admin, nil)
				if res.Code != 200 {
					t.Fatal(res.Body)
				}
			}
			if op == "seek" {
				f.wait(t, 6*time.Second, "定位已重建当前曲", func() bool { return r.State().URI != initial.URI && r.State().BytesRead > 0 })
			}
			resp := upnpRouteRequest(t, f, "GET", path, "192.168.1.1:9000")
			if resp.Code != 404 {
				t.Fatalf("%s 后旧接续流仍可读取，状态 %d 字节 %d", op, resp.Code, resp.Body.Len())
			}
			requireAPIError(t, resp, 404, "not_found")
			if op != "release" {
				f.wait(t, 6*time.Second, "设备撤换旧后继", func() bool { next := r.State().NextURI; return next != "" && next != old })
			}
		})
	}
}
