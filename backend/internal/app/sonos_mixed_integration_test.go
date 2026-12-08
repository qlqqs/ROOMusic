package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/textproto"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices"
	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"github.com/qlqq/roomusic/backend/internal/devices/mdns"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/zonestest"
)

// 双公告房间的原生接收端明确拒绝 transient 配对，沿用已有的 RAOP 接收夹具收取实际 RTP。
func advertiseSonosAirPlay(t *testing.T, mac string) {
	t.Helper()
	l := lanTestListener(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(3 * time.Second))
			r := textproto.NewReader(bufio.NewReader(c))
			_, err = r.ReadLine()
			if err == nil {
				h, e := r.ReadMIMEHeader()
				if e == nil {
					fmt.Fprintf(c, "RTSP/1.0 501 Not Implemented\r\nCSeq: %s\r\nContent-Length: 0\r\n\r\n", h.Get("CSeq"))
				}
			}
			c.Close()
		}
	}()
	t.Cleanup(func() { l.Close(); <-done })
	addr := netip.MustParseAddrPort(l.Addr().String())
	advertiseAirPlayFixture(t, mdns.Entry{Service: "_airplay._tcp.local.", Instance: "Sonos One", IP: addr.Addr(), Port: addr.Port(), TXT: map[string]string{"deviceid": mac, "model": "Sonos One"}})
}

func TestPostgreSQLSonosMixedTransport(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("HomePodLeader=%t", reverse), func(t *testing.T) {
			f := newUPnPFixture(t, true)
			f.enable(t)
			h := &fakerenderer.Household{ID: "house"}
			r := sonosRenderer(t, h, sonosRoom(1))
			f.add(t, r)
			const mac = "02:00:00:00:00:01"
			sonosSink := groupLeaseReceiver(t, mac, nil)
			homepodSink := groupLeaseReceiver(t, "02:00:00:00:00:22", nil)
			advertiseSonosAirPlay(t, mac)
			peers := []leaseReceiver{sonosSink, homepodSink}
			var second *upnpTestRenderer
			if !reverse {
				second = sonosRenderer(t, h, sonosRoom(3))
				f.add(t, second)
				const extraMac = "02:00:00:00:00:03"
				peers = append(peers, groupLeaseReceiver(t, extraMac, nil))
				advertiseSonosAirPlay(t, extraMac)
				f.wait(t, 8*time.Second, "第二台 Sonos 关联", func() bool { return len(f.device(t, &f.admin, second).Capabilities.GroupProtocols) == 2 })
			}
			var sonos, homepod zones.Device
			f.wait(t, 10*time.Second, "双协议 Sonos 与 AirPlay 接收端", func() bool {
				snap := f.snapshot(t, &f.admin)
				sonos, _ = deviceFor(snap, r.udn)
				homepod, _ = deviceFor(snap, homepodSink.key)
				return slices.Equal(sonos.Capabilities.GroupProtocols, []string{"sonos", "airplay"}) && homepod.Online
			})
			if sonos.SyncDelayMS != nil {
				t.Fatal("单台原生 Sonos 暴露延时")
			}
			leader, member := sonos, homepod
			if reverse {
				leader, member = homepod, sonos
			}
			track := f.tracks(t, 40)
			if reverse {
				if res := f.activate(t, &f.admin, leader, false); res.Code != 200 {
					t.Fatal(res.Body)
				}
				sonosMembership(t, f, leader, member, true)
				f.play(t, &f.admin, leader, track)
			} else {
				f.play(t, &f.admin, leader, track)
				f.wait(t, 8*time.Second, "原生有进度", func() bool { return f.zone(t, &f.admin, leader).Position.Seconds > 1 })
				secondDevice := f.device(t, &f.admin, second)
				sonosMembership(t, f, leader, secondDevice, true)
				waitSonosMember(t, f, leader, secondDevice, "active")
				before := f.zone(t, &f.admin, leader)
				mixed := sonosMembership(t, f, leader, member, true)
				if mixed.Stream == nil || mixed.Stream.Seq <= before.Stream.Seq || mixed.Position.Seconds < before.Position.Seconds-.25 {
					t.Fatalf("原生转 AirPlay，原 seq=%d 位置=%f，变更后流=%+v 位置=%f", before.Stream.Seq, before.Position.Seconds, mixed.Stream, mixed.Position.Seconds)
				}
			}
			for _, peer := range peers {
				select {
				case <-peer.audio:
				case <-time.After(10 * time.Second):
					t.Fatalf("%s 未收到 RTP，区=%+v", peer.key, f.zone(t, &f.admin, leader))
				}
			}
			z := f.zone(t, &f.admin, leader)
			for _, row := range f.snapshot(t, &f.admin).Devices {
				if row.SyncDelayMS == nil {
					t.Fatalf("混编中设备 %s 缺少延时", row.Name)
				}
			}
			if z.Group == nil || z.Group.Protocol != "airplay" || f.device(t, &f.admin, r).SyncDelayMS == nil {
				t.Fatalf("混编时区=%+v 设备=%+v", z.Group, f.device(t, &f.admin, r))
			}
			if !reverse {
				back := sonosMembership(t, f, leader, member, false)
				if back.Group == nil || back.Group.Protocol != "sonos" {
					t.Fatalf("移出 HomePod 后编组=%+v", back.Group)
				}
				if back.Stream == nil || back.Stream.Seq <= z.Stream.Seq || back.Position.Seconds < z.Position.Seconds-.25 {
					t.Fatalf("AirPlay 返回原生，原 seq=%d 位置=%f，变更后流=%+v 位置=%f", z.Stream.Seq, z.Position.Seconds, back.Stream, back.Position.Seconds)
				}
				f.wait(t, 8*time.Second, "重新收到原生 FLAC", func() bool { return len(r.State().Tracks) >= 2 && r.State().BytesRead > 0 })
				final := f.zone(t, &f.admin, leader)
				if final.Stream == nil || final.Stream.Seq != back.Stream.Seq || len(r.State().Tracks) != 2 || f.device(t, &f.admin, r).SyncDelayMS != nil {
					t.Fatal("回到原生后重复重开或仍暴露延时")
				}
			}
		})
	}
}

func TestPostgreSQLSonosHouseholds(t *testing.T) {
	f := newUPnPFixture(t, false)
	f.enable(t)
	a := sonosRenderer(t, &fakerenderer.Household{ID: "A"}, sonosRoom(1))
	b := sonosRenderer(t, &fakerenderer.Household{ID: "B"}, sonosRoom(2))
	f.add(t, a)
	f.add(t, b)
	leader, member := f.device(t, &f.admin, a), f.device(t, &f.admin, b)
	// 首次合并需等设备释放，因此在激活前备好主设备端点。
	advertiseSonosAirPlay(t, "02:00:00:00:00:01")
	f.wait(t, 8*time.Second, "主设备关联", func() bool { return len(f.device(t, &f.admin, a).Capabilities.GroupProtocols) == 2 })
	if resp := f.activate(t, &f.admin, leader, false); resp.Code != 200 {
		t.Fatal(resp.Body)
	}
	path := zonesSamplePrefix + "/zones/" + leader.ZoneID + "/group/members"
	requireAPIError(t, f.request(t, "POST", path, map[string]string{"device_id": member.DeviceID}, &f.admin, nil), 409, "group_unsupported")
	advertiseSonosAirPlay(t, "02:00:00:00:00:02")
	f.wait(t, 8*time.Second, "另一家庭关联", func() bool { return len(f.device(t, &f.admin, b).Capabilities.GroupProtocols) == 2 })
	if z := sonosMembership(t, f, leader, member, true); z.Group == nil || z.Group.Protocol != "airplay" {
		t.Fatalf("跨家庭协议=%+v", z.Group)
	}
	res := f.request(t, "PUT", upnpAdmin+"/devices/"+a.udn+"/format", devices.DeviceFormat{Codec: "alac", MaxSampleRate: 48000, MaxBitDepth: 24}, &f.admin, nil)
	if res.Code != 200 {
		t.Fatal(res.Body)
	}
	var key string
	if err := f.database.QueryRow("SELECT udn FROM airplay_device_formats WHERE max_sample_rate=48000 AND max_bit_depth=24").Scan(&key); err != nil || key != "airplay:02:00:00:00:00:01" {
		t.Fatalf("ALAC 存储键=%s %v", key, err)
	}
}

type sonosSessionOutputs struct {
	*zonestest.GroupOutputs
	session string
}

func (o *sonosSessionOutputs) Acquire(ctx context.Context, user, id, _ string, caps zones.Capabilities, _ bool) error {
	res, err := o.Service.ClaimOutput(ctx, user, id, zones.ClaimOutputInput{Managed: true, Protocol: 1, Capabilities: caps})
	o.session = res.SessionID
	return err
}

func TestPostgreSQLSonosSwitchRenderCount(t *testing.T) {
	f := newZonesSampleFixture(t)
	outputs := &sonosSessionOutputs{GroupOutputs: &zonestest.GroupOutputs{Service: f.service}}
	caps := zones.Capabilities{MaxChannels: 2, Volume: "number", DSD: "none", StreamFormats: []zones.StreamFormatCapability{{Codec: "flac", MIMEType: "audio/flac", Lossless: true}}}
	for i := 1; i <= 2; i++ {
		outputs.Devices = append(outputs.Devices, zones.ManagedDevice{Kind: "sonos", UDN: "sonos:" + sonosRoom(i).UUID, Name: sonosRoom(i).Name, Household: "A", SonosAirPlay: true, AirPlayRate: 44100, AirPlayBits: 16, MaxSampleRate: 48000, Capabilities: caps})
	}
	hz, bits := 44100, 16
	caps.StreamFormats = []zones.StreamFormatCapability{{Codec: "alac", MIMEType: "audio/alac", Lossless: true, MaxSampleRate: &hz, MaxBitDepth: &bits}}
	outputs.Devices = append(outputs.Devices, zones.ManagedDevice{Kind: "airplay", UDN: "airplay:02:00:00:00:00:04", Name: "HomePod", MaxSampleRate: 44100, Capabilities: caps})
	f.service.SetManagedOutputs(outputs)
	c := zonesSampleCalls{t: t, f: f}
	snap := zonesSampleDecode[zones.Snapshot](t, c.call("", "GET", "", nil, 200), 200)
	a, _ := deviceFor(snap, outputs.Devices[0].UDN)
	b, _ := deviceFor(snap, outputs.Devices[1].UDN)
	other, _ := deviceFor(snap, outputs.Devices[2].UDN)
	path := "/zones/" + a.ZoneID + "/group/members"
	c.call("", "POST", "/devices/"+a.DeviceID+"/activate", map[string]bool{}, 200)
	c.call("", "POST", path, map[string]string{"device_id": b.DeviceID}, 200)
	c.command("", a.ZoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:1], "start_index": 0})
	verify := func(count int, finite bool) {
		t.Helper()
		sessions := f.renderer.Sessions()
		if len(sessions) != count {
			t.Fatalf("Render.Open 实际 %d 次，期望 %d 次", len(sessions), count)
		}
		s := sessions[len(sessions)-1].Spec()
		if s.FiniteFile != finite || s.Start.TrackID != f.tracks[0] {
			t.Fatalf("第 %d 次渲染路径或曲目不符 %+v", count, s)
		}
	}
	verify(1, true)
	user, session := f.user.id, outputs.session
	native, stopNative, err := f.service.GroupControl(t.Context(), user, session, "sonos")
	if err != nil {
		t.Fatal(err)
	}
	defer stopNative()
	roster := f.service.ProtocolMembers(user, session, "sonos")
	if len(roster) != 2 {
		t.Fatal(roster)
	}
	oldVolume := roster[1]
	if _, err := f.service.SetVolume(t.Context(), user, oldVolume.DeviceID, .67, true); err != nil {
		t.Fatal(err)
	}
	changed, err := f.service.ReportGroupVolume(native, user, session, oldVolume, 9, t.Context())
	if err != nil || changed {
		t.Fatalf("过期音量覆盖新值 changed=%t err=%v", changed, err)
	}
	volumeSnap := zonesSampleDecode[zones.Snapshot](t, c.call("", "GET", "", nil, 200), 200)
	vol, _ := deviceFor(volumeSnap, b.ExternalID)
	if !vol.Muted || vol.Volume != .67 {
		t.Fatalf("静音和音量被更改 %+v", vol)
	}

	c.call("", "POST", path, map[string]string{"device_id": other.DeviceID}, 200)
	verify(2, false)
	if err := f.service.RemoveExternalMember(native, user, session, b.DeviceID); !errors.Is(err, zones.ErrGroupChanged) && !errors.Is(err, context.Canceled) {
		t.Fatalf("上次拓扑结果仍可移出成员 %v", err)
	}
	mixedRoster := f.service.ProtocolMembers(user, session, "airplay")
	if len(mixedRoster) != 3 {
		t.Fatalf("AirPlay 发送名单=%+v", mixedRoster)
	}
	for _, m := range mixedRoster {
		if m.MaxSampleRate != 44100 {
			t.Fatalf("AirPlay 成员 %s 采样率上限=%d", m.DeviceID, m.MaxSampleRate)
		}
	}
	stale := mixedRoster[1].Epoch
	air, stopAir, err := f.service.ProtocolControl(t.Context(), user, session, "airplay")
	if err != nil {
		t.Fatal(err)
	}
	defer stopAir()

	c.call("", "DELETE", path+"/"+other.DeviceID, nil, 200)
	verify(3, true)
	if err := f.service.ReportGroupMemberAt(t.Context(), user, session, b.DeviceID, "dropped", stale); !errors.Is(err, zones.ErrGroupChanged) {
		t.Fatalf("旧 AirPlay 握手状态仍生效 %v", err)
	}
	if _, err := f.service.CommandFromOutput(air, user, session, "pause"); err == nil {
		t.Fatal("旧协议仍能暂停新输出")
	}
	z := zonesSampleDecode[zones.Snapshot](t, c.call("", "GET", "", nil, 200), 200)
	for _, zone := range z.Zones {
		if zone.ZoneID == a.ZoneID && (zone.Intent != "play" || zone.Group == nil || len(zone.Group.Members) != 1 || zone.Group.Members[0].State == "dropped") {
			t.Fatalf("旧回报修改了当前组 %+v", zone.Group)
		}
	}
}
