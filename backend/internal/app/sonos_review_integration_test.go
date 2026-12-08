package app

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"github.com/qlqq/roomusic/backend/internal/devices/mdns"
	"github.com/qlqq/roomusic/backend/internal/playback/render/ffmpeg"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/zonestest"
)

func sonosWait(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("等待设备状态超时")
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func TestPostgreSQLSonosMemberExternalCoordinator(t *testing.T) {
	for _, restore := range []bool{false, true} {
		t.Run(fmt.Sprintf("returning=%t", restore), func(t *testing.T) {
			f := newUPnPFixture(t, true)
			f.enable(t)
			h := &fakerenderer.Household{ID: "H"}
			a, b, c, d := sonosRoom(1), sonosRoom(2), sonosRoom(3), sonosRoom(4)
			lr, m, other, last := sonosRenderer(t, h, a), sonosRenderer(t, h, b), sonosRenderer(t, h, c), sonosRenderer(t, h, d)
			for _, r := range []*upnpTestRenderer{lr, m, other, last} {
				f.add(t, r)
			}
			leader, member := f.device(t, &f.admin, lr), f.device(t, &f.admin, m)
			if res := f.activate(t, &f.admin, leader, false); res.Code != 200 {
				t.Fatal(res.Body)
			}
			if restore {
				sonosMembership(t, f, leader, member, true)
				waitSonosMember(t, f, leader, member, "active")
				m.Close()
				waitSonosMember(t, f, leader, member, "offline")
				m = sonosRenderer(t, h, b)
			}
			for _, room := range []string{c.UUID, d.UUID} {
				if err := h.Regroup(room, b.UUID); err != nil {
					t.Fatal(err)
				}
			}
			external := httptest.NewUnstartedServer(nil)
			external.Listener.Close()
			external.Listener = lanTestListener(t)
			audio := make([]byte, 4<<20)
			external.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.ServeContent(w, r, "external.wav", time.Time{}, bytes.NewReader(audio))
			})
			external.Start()
			defer external.Close()
			defer external.CloseClientConnections()
			media := external.URL + "/external.wav"
			source := sonosControl(t, m)
			if err := source.SetAVTransportURI(t.Context(), media, ""); err != nil {
				t.Fatal(err)
			}
			if err := source.Play(t.Context()); err != nil {
				t.Fatal(err)
			}
			if restore {
				f.add(t, m)
				sonosWait(t, func() bool { return f.zone(t, &f.admin, leader).Group == nil })
				if m.State().URI != media || slices.Contains(m.transportActions(), "DelegateGroupCoordinationTo") {
					t.Fatalf("重现后接管了已有的外部组 %+v", m.State())
				}
			} else {
				sonosMembership(t, f, leader, member, true)
				waitSonosMember(t, f, leader, member, "active")
				if !slices.Contains(m.transportActions(), "DelegateGroupCoordinationTo") || m.State().URI != "x-rincon:"+a.UUID {
					t.Fatal("未委派后加入")
				}
			}
			state, err := source.GetZoneGroupState(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			cGroup, ok := state.RoomGroup(c.UUID)
			dGroup, found := state.RoomGroup(d.UUID)
			if !ok || !found || cGroup.Coordinator != dGroup.Coordinator {
				t.Fatalf("余下房间被拆开 %+v", state)
			}
			expected := b.UUID
			if !restore {
				expected = c.UUID
			}
			if cGroup.Coordinator != expected {
				t.Fatalf("接任者=%s 期望=%s", cGroup.Coordinator, expected)
			}
			target := m
			if !restore {
				target = other
			}
			if st := target.State(); st.URI != media || st.TransportState != "PLAYING" {
				t.Fatalf("外部媒体中断 %+v", st)
			}
		})
	}
}

func TestPostgreSQLSonosPreflight(t *testing.T) {
	for _, reason := range []string{"disabled", "offline", "pin", "ptp"} {
		t.Run(reason, func(t *testing.T) {
			f := newUPnPFixture(t, true)
			f.enable(t)
			r := sonosRenderer(t, &fakerenderer.Household{ID: "H"}, sonosRoom(1))
			f.add(t, r)
			addr := netip.MustParseAddrPort(strings.Split(strings.TrimPrefix(r.address, "http://"), "/")[0])
			home := groupLeaseReceiver(t, "02:00:00:00:00:22", nil)
			txt := map[string]string{"deviceid": "02:00:00:00:00:01", "model": "Sonos One"}
			if reason == "pin" {
				txt["flags"] = "0x8"
			}
			if reason == "ptp" {
				txt["model"] = "AudioAccessory1,1"
			}
			stop := advertiseAirPlayFixture(t, mdns.Entry{Service: "_airplay._tcp.local.", Instance: "Sonos", IP: addr.Addr(), Port: addr.Port(), TXT: txt})
			var leader, member zones.Device
			f.wait(t, 10*time.Second, "双协议能力", func() bool {
				snap := f.snapshot(t, &f.admin)
				leader, _ = deviceFor(snap, r.udn)
				member, _ = deviceFor(snap, home.key)
				return len(leader.Capabilities.GroupProtocols) == 2 && member.Online
			})
			f.play(t, &f.admin, leader, f.tracks(t, 35))
			sonosWait(t, func() bool { return r.State().BytesRead > 0 })
			before := f.zone(t, &f.admin, leader)
			if reason == "disabled" {
				res := f.request(t, "PUT", upnpAdmin+"/settings", map[string]bool{"enabled": true, "airplay_enabled": false}, &f.admin, nil)
				if res.Code != 200 {
					t.Fatal(res.Body)
				}
			} else if reason == "offline" {
				stop()
			}
			req := f.request(t, "POST", zonesSamplePrefix+"/zones/"+leader.ZoneID+"/group/members", map[string]string{"device_id": member.DeviceID}, &f.admin, nil)
			switch reason {
			case "pin":
				requireAPIError(t, req, 409, "airplay_pairing_required")
			case "ptp":
				requireAPIError(t, req, 409, "device_unsupported")
			default:
				requireAPIError(t, req, 404, "not_found")
			}
			after := f.zone(t, &f.admin, leader)
			if after.Group != nil || after.Intent != "play" || after.Stream == nil || after.Stream.Seq != before.Stream.Seq || len(r.State().Tracks) != 1 {
				t.Fatalf("预检失败中断原生流 %+v", after)
			}
		})
	}
}

// 控制 io.Copy 调用的 WriteTo，只关闭本用例的目标临时文件。
type sonosFaultBody struct {
	*bytes.Reader
	phase string
}

func (b sonosFaultBody) WriteTo(w io.Writer) (int64, error) {
	file := w.(*os.File)
	if b.phase == "write" {
		if err := file.Close(); err != nil {
			return 0, err
		}
		return b.Reader.WriteTo(file)
	}
	n, err := b.Reader.WriteTo(file)
	if err != nil {
		return n, err
	}
	return n, file.Close()
}

func TestPostgreSQLSonosRenderFileFault(t *testing.T) {
	for _, target := range []string{"current", "next"} {
		for _, phase := range []string{"create", "write", "close"} {
			t.Run(target+"-"+phase, func(t *testing.T) {
				f := newZonesSampleFixture(t)
				index := 0
				if target == "next" {
					index = 1
				}

				f.renderer.finiteBody = func(spec zones.RenderSpec) io.Reader {
					if spec.Start.TrackID == f.tracks[index] {
						return sonosFaultBody{bytes.NewReader([]byte("test-file")), phase}
					}
					return bytes.NewReader([]byte("finite"))
				}
				// 当前文件仍在目录下时将目录改名，模拟在创建后继文件前目录消失。
				if phase == "create" {
					f.renderer.finiteBody = func(spec zones.RenderSpec) io.Reader {
						if spec.Start.TrackID == f.tracks[index] {
							if err := os.Rename(f.dataDirectory, filepath.Join(filepath.Dir(f.dataDirectory), "moved")); err != nil {
								t.Error(err)
							}
						}
						if target == "next" && spec.Start.TrackID == f.tracks[2] {
							if err := os.Rename(filepath.Join(filepath.Dir(f.dataDirectory), "moved"), f.dataDirectory); err != nil {
								t.Error(err)
							}
						}
						return bytes.NewReader([]byte("finite"))
					}
				}
				outputs := &zonestest.GroupOutputs{Service: f.service, Devices: []zones.ManagedDevice{{Kind: "sonos", Name: "房间", UDN: "sonos:" + sonosRoom(1).UUID, MaxSampleRate: 48000, Household: "H", Capabilities: zones.Capabilities{MaxChannels: 2, Volume: "number", DSD: "none", StreamFormats: []zones.StreamFormatCapability{{Codec: "flac", Lossless: true, MIMEType: "audio/flac"}}}}}}
				f.service.SetManagedOutputs(outputs)
				c := zonesSampleCalls{t: t, f: f}
				snap := zonesSampleDecode[zones.Snapshot](t, c.call("", "GET", "", nil, 200), 200)
				d := snap.Devices[0]
				c.call("", "POST", "/devices/"+d.DeviceID+"/activate", map[string]bool{}, 200)
				c.command("", d.ZoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:3], "start_index": 0})
				if target == "next" {
					q := zonesSampleDecode[zones.QueueResult](t, c.call("", "GET", "/zones/"+d.ZoneID+"/queue", nil, 200), 200)
					err := f.renderer.Sessions()[0].Emit(zones.Event{Kind: "format_boundary", Reason: "format", NextEntryID: q.Entries[1].EntryID})
					if err != nil {
						t.Fatal(err)
					}
				}
				sonosWait(t, func() bool {
					snap := zonesSampleDecode[zones.Snapshot](t, c.call("", "GET", "", nil, 200), 200)
					if !snap.Devices[0].Online {
						t.Fatal("文件错误误标设备离线")
					}
					z := snap.Zones[0]
					if target == "current" {
						return z.Fault != nil && z.Fault.Kind == "transient" && z.Stream == nil
					}
					return z.Current != nil && z.Current.Track.TrackID == f.tracks[0] && z.Stream != nil && len(z.Failures) == 1 && z.NextStream != nil && z.NextStream.Segments[0].Track.TrackID == f.tracks[2]
				})
			})
		}
	}
}

func TestPostgreSQLSonosUnrelatedAcquireDuringDetach(t *testing.T) {
	f := newUPnPFixture(t, false)
	f.enable(t)
	h := &fakerenderer.Household{ID: "H"}
	r, m, other := sonosRenderer(t, h, sonosRoom(1)), sonosRenderer(t, h, sonosRoom(2)), sonosRenderer(t, h, sonosRoom(3))
	for _, item := range []*upnpTestRenderer{r, m, other} {
		f.add(t, item)
	}
	second := f.createUser(t, "user")
	leader, member := f.device(t, &f.admin, r), f.device(t, &f.admin, m)
	if res := f.activate(t, &f.admin, leader, false); res.Code != 200 {
		t.Fatal(res.Body)
	}
	sonosMembership(t, f, leader, member, true)
	waitSonosMember(t, f, leader, member, "active")
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	once := sync.OnceFunc(func() { close(entered); <-release })
	m.mu.Lock()
	m.respond = func(_ http.ResponseWriter, _ *http.Request, action string) bool {
		if action == "BecomeCoordinatorOfStandaloneGroup" {
			once()
		}
		return false
	}
	m.mu.Unlock()
	reply := make(chan int, 1)
	go func() {
		reply <- f.request(t, "DELETE", zonesSamplePrefix+"/zones/"+leader.ZoneID+"/group/members/"+member.DeviceID, nil, &f.admin, nil).Code
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("未发出独立化动作")
	}
	acquired := make(chan int, 1)
	go func() {
		row, ok := deviceFor(f.snapshot(t, &second), other.udn)
		if !ok {
			acquired <- 404
			return
		}
		acquired <- f.activate(t, &second, row, false).Code
	}()
	select {
	case code := <-acquired:
		if code != 200 {
			t.Fatalf("无关认领状态 %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Error("移出 SOAP 阻塞了另一个房间的枚举或认领")
	}
	unblock()
	if code := <-reply; code != 200 {
		t.Fatalf("移出响应=%d", code)
	}
}

func TestPostgreSQLSonosSetNext701(t *testing.T) {
	h := &fakerenderer.Household{ID: "H"}
	r := sonosRenderer(t, h, sonosRoom(1))
	var count atomic.Int32
	r.mu.Lock()
	r.respond = func(w http.ResponseWriter, req *http.Request, action string) bool {
		if action != "SetNextAVTransportURI" || count.Add(1) != 1 {
			return false
		}
		w.Header().Set("Content-Type", "text/xml")
		w.WriteHeader(500)
		io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>701</errorCode><errorDescription>Transition not available</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
		return true
	}
	r.mu.Unlock()
	f := newUPnPFixture(t, true)
	f.enable(t)
	f.add(t, r)
	d := f.device(t, &f.admin, r)
	f.play(t, &f.admin, d, f.tracks(t, 5, 8, 6))
	f.wait(t, 16*time.Second, "701 后为第三首恢复预置", func() bool { return count.Load() >= 2 && len(r.State().Tracks) == 2 && r.State().NextURI != "" })
	third := r.State().NextURI
	f.wait(t, 14*time.Second, "第三首用预置 URI 开始播放", func() bool { return len(r.State().Tracks) == 3 && r.State().URI == third })
}

func TestPostgreSQLSonosCachedNext(t *testing.T) {
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "ffmpeg")
	if err := os.Symlink(requireTestFFmpeg(t), filepath.Join(dir, "real")); err != nil {
		t.Fatal(err)
	}
	// B 已预置后让下一次解码等待，收到标记后再检查音箱实际保存的 Next。
	const script = `#!/bin/sh
dir=${0%/*}
if [ -f "$dir/hold" ]; then
	touch "$dir/rendering"
	while [ -f "$dir/hold" ]; do sleep .05; done
fi
exec "$dir/real" "$@"
`
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tool, err := ffmpeg.Open(t.Context(), wrapper)
	if err != nil {
		t.Fatal(err)
	}
	f := newUPnPFixture(t, false, WithRenderer(tool))
	f.enable(t)
	h := &fakerenderer.Household{ID: "H"}
	r, m := sonosRenderer(t, h, sonosRoom(1)), sonosRenderer(t, h, sonosRoom(2))
	f.add(t, r)
	f.add(t, m)
	leader, member := f.device(t, &f.admin, r), f.device(t, &f.admin, m)
	tracks := f.tracks(t, 40, 10, 15)
	f.play(t, &f.admin, leader, tracks)
	sonosWait(t, func() bool { return r.State().NextURI != "" })
	old := r.State().NextURI
	q := zonesSampleDecode[zones.QueueResult](t, f.request(t, "GET", zonesSamplePrefix+"/zones/"+leader.ZoneID+"/queue", nil, &f.admin, nil), 200)
	for _, add := range []bool{true, false} {
		sonosMembership(t, f, leader, member, add)
		if add {
			waitSonosMember(t, f, leader, member, "active")
		}
		info := upnpRouteRequest(t, f, "HEAD", strings.TrimPrefix(old, f.server.URL), "192.168.1.1:9000")
		if next := r.State().NextURI; info.Code != 200 || next != old {
			t.Fatalf("同户名单变化后预置令牌=%s HEAD=%d", next, info.Code)
		}
	}
	gate := filepath.Join(dir, "hold")
	if err = os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(gate)
	// 保留 B 在队列里；将 C 移到第二位，以便从历史判断是否错误晋升 B。
	f.command(t, &f.admin, leader, map[string]any{"command": "move_entry", "entry_id": q.Entries[2].EntryID, "to_index": 1})
	sonosWait(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "rendering"))
		return err == nil && r.State().NextURI == ""
	})
	if got := upnpRouteRequest(t, f, "HEAD", strings.TrimPrefix(old, f.server.URL), "192.168.1.1:9000"); got.Code != 404 {
		t.Fatalf("撤销的 B 状态=%d", got.Code)
	}
	// 模拟音箱使用先前已缓存的 B，位置轮询必须识别已撤销的地址。
	before := len(r.transportActions())
	if err = sonosControl(t, r).SetAVTransportURI(t.Context(), old, ""); err != nil {
		t.Fatal(err)
	}
	sonosWait(t, func() bool { return slices.Contains(r.transportActions()[before:], "Stop") })
	if err = os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	sonosWait(t, func() bool {
		z := f.zone(t, &f.admin, leader)
		return z.Current != nil && z.Current.Track.TrackID == tracks[2] && r.State().TransportState == "PLAYING"
	})
	var inHistory bool
	if err = f.database.QueryRow("SELECT $1=ANY(history) FROM playback_zones WHERE id=$2", q.Entries[1].EntryID, leader.ZoneID).Scan(&inHistory); err != nil || inHistory {
		t.Fatalf("旧后继进入历史=%t 错误=%v", inHistory, err)
	}
}

// 在设备已读出旧值、SOAP 响应尚未送达时暂停一次。后来的请求正常处理。
func sonosHoldSOAP(r *upnpTestRenderer, action string) (<-chan struct{}, func()) {
	entered, release := make(chan struct{}), make(chan struct{})
	var taken atomic.Bool
	r.mu.Lock()
	r.respond = func(w http.ResponseWriter, req *http.Request, got string) bool {
		if got != action || !taken.CompareAndSwap(false, true) {
			return false
		}
		response := httptest.NewRecorder()
		r.Renderer.Handler().ServeHTTP(response, req)
		close(entered)
		<-release
		for key, values := range response.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(response.Code)
		_, _ = w.Write(response.Body.Bytes())
		return true
	}
	r.mu.Unlock()
	return entered, sync.OnceFunc(func() { close(release) })
}

func sonosAwait(t *testing.T, entered <-chan struct{}, action string) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(12 * time.Second):
		t.Fatalf("等待 %s 超时", action)
	}
}

func TestPostgreSQLSonosDelayedVolumeRead(t *testing.T) {
	f := newUPnPFixture(t, false)
	f.enable(t)
	h := &fakerenderer.Household{ID: "H"}
	r, m := sonosRenderer(t, h, sonosRoom(1)), sonosRenderer(t, h, sonosRoom(2))
	f.add(t, r)
	f.add(t, m)
	a, b := f.device(t, &f.admin, r), f.device(t, &f.admin, m)
	if res := f.activate(t, &f.admin, a, false); res.Code != 200 {
		t.Fatal(res.Body)
	}
	sonosMembership(t, f, a, b, true)
	waitSonosMember(t, f, a, b, "active")
	read, release := sonosHoldSOAP(m, "GetVolume")
	defer release()
	// 设置独立的物理值，让旧回读确实会改变服务器的静音和音量。
	if err := sonosControl(t, m).SetVolume(t.Context(), 17); err != nil {
		t.Fatal(err)
	}
	sonosAwait(t, read, "GetVolume")
	set := f.request(t, "PUT", zonesSamplePrefix+"/devices/"+b.DeviceID+"/volume", map[string]any{"volume": .63, "muted": true}, &f.admin, nil)
	if set.Code != 200 {
		t.Fatal(set.Body)
	}
	release()
	f.wait(t, 7*time.Second, "设备收到静音", func() bool { return m.State().Volume == 0 })
	row := f.device(t, &f.admin, m)
	if !row.Muted || row.Volume != .63 {
		t.Fatalf("过时的 17%% 回读覆盖了已静音的 63%%：%+v", row)
	}
}

func TestPostgreSQLSonosDelayedProtocolChange(t *testing.T) {
	f := newUPnPFixture(t, true)
	f.enable(t)
	h := &fakerenderer.Household{ID: "H"}
	r := sonosRenderer(t, h, sonosRoom(1))
	f.add(t, r)
	const mac = "02:00:00:00:00:01"
	groupLeaseReceiver(t, mac, nil)
	advertiseSonosAirPlay(t, mac)
	rec, ack := make(chan struct{}), make(chan struct{})
	releaseHandshake := sync.OnceFunc(func() { close(ack) })
	defer releaseHandshake()
	home := groupLeaseReceiver(t, "02:00:00:00:00:22", sync.OnceFunc(func() { close(rec); <-ack }))
	var a, b zones.Device
	sonosWait(t, func() bool {
		s := f.snapshot(t, &f.admin)
		a, _ = deviceFor(s, r.udn)
		b, _ = deviceFor(s, home.key)
		return len(a.Capabilities.GroupProtocols) == 2 && b.Online
	})
	f.play(t, &f.admin, a, f.tracks(t, 45))
	sonosWait(t, func() bool { return r.State().BytesRead > 0 })
	entered, releaseTopology := sonosHoldSOAP(r, "GetZoneGroupState")
	defer releaseTopology()
	sonosAwait(t, entered, "GetZoneGroupState")
	mixed := sonosMembership(t, f, a, b, true)
	if mixed.Group == nil || mixed.Group.Protocol != "airplay" {
		t.Fatalf("延迟的拓扑读取阻止切换 %+v", mixed.Group)
	}
	releaseTopology()
	sonosAwait(t, rec, "AirPlay RECORD")
	back := sonosMembership(t, f, a, b, false)
	if back.Stream == nil || back.Group != nil {
		t.Fatalf("握手未返回时不能恢复原生：%+v", back)
	}
	releaseHandshake()
	sonosWait(t, func() bool { return len(r.State().Tracks) == 2 && r.State().BytesRead > 0 })
	final := f.zone(t, &f.admin, a)
	if final.Stream == nil || final.Stream.Seq != back.Stream.Seq || final.Group != nil || final.Intent != "play" {
		t.Fatalf("迟到的握手修改了原生输出：%+v", final)
	}
}
