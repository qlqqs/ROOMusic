package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/textproto"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/hap"
	"github.com/qlqq/roomusic/backend/internal/devices/mdns"
	"github.com/qlqq/roomusic/backend/internal/insights/schema"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/ptp"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/zonestest"
)

func advertiseAirPlayFixture(t *testing.T, entry mdns.Entry) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- mdns.Advertise(ctx, entry) }()
	stop := sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(stop)
	return stop
}

func airPlayPINFixture(t *testing.T) netip.AddrPort {
	t.Helper()
	recv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/pair-pin-start" {
			w.WriteHeader(200)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.URL.Path != "/pair-setup" ||
			!bytes.Equal(body, []byte{6, 1, 1, 0, 1, 0}) {
			t.Errorf("意外的配对请求 %s %s，错误 %v", r.Method, r.URL.Path, err)
			w.WriteHeader(400)
			return
		}
		// 仅提供 M2 挑战，完整配对由独立 HAP 用例和真实接收端脚本验证。
		w.Write([]byte{6, 1, 2, 2, 2, 1, 2, 3, 1, 5})
	}))
	recv.Listener.Close()
	recv.Listener = lanTestListener(t)
	recv.Start()
	t.Cleanup(recv.Close)
	return netip.MustParseAddrPort(recv.Listener.Addr().String())
}

type testPTPClock struct {
	collision atomic.Bool
}

func (c *testPTPClock) Status() ptp.Status {
	status := ptp.Status{Available: true, Role: "master", ClockID: 42, GrandmasterID: 42}
	if c.collision.Load() {
		status = ptp.Status{ClockID: 42, Reason: "port_in_use"}
	}
	return status
}

func (c *testPTPClock) PeerStatus(netip.Addr) (ptp.Status, error) {
	return c.Status(), nil
}

func TestPostgreSQLAirPlayAPISamplesAndAccess(t *testing.T) {
	clock := &testPTPClock{}
	app := newConfiguredIntegrationTestApplication(t, slog.New(slog.NewTextHandler(io.Discard, nil)),
		config.Server{}, WithPTPClock(clock))
	t.Cleanup(func() {
		app.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := app.app.WaitForZones(ctx); err != nil {
			t.Error(err)
		}
	})
	f := &upnpFixture{integrationTestApplication: app, admin: app.createUser(t, "admin")}
	member, other := f.createUser(t, "user"), f.createUser(t, "user")
	const id = "02:3F:BA:15:D9:79"
	const key = "airplay:" + id
	const name = "ROOMusic-AirPlay2"
	base := upnpAdmin + "/devices"
	path := base + "/" + url.PathEscape(key)
	headers := map[string]string{"X-Request-ID": "sample-request"}
	addBody := map[string]string{"kind": "airplay", "address": "8.8.8.8"}
	requireAPIError(t, f.request(t, "POST", base, addBody, &f.admin, nil), 409, "airplay_disabled")
	settings := zonesSampleDecode[devices.Settings](t, f.request(t, "PUT", upnpAdmin+"/settings",
		map[string]bool{"enabled": true, "upnp_enabled": false, "cast_enabled": false}, &f.admin, nil), 200)
	if !settings.Enabled || !settings.Shared || !settings.AirPlayEnabled || settings.UPnPEnabled || settings.CastEnabled {
		t.Fatalf("启用局域网后的协议设置 = %+v", settings)
	}
	requireAPIError(t, f.request(t, "POST", base, addBody, &f.admin, nil), 400, "invalid_address")

	address := airPlayPINFixture(t)
	entry := mdns.Entry{
		Service: "_airplay._tcp.local.", Instance: name, IP: address.Addr(), Port: address.Port(),
		TXT: map[string]string{"deviceid": id, "model": "ShairportSync", "features": "0x401c4a00,0x5c340", "flags": "0x4",
			"pk": "e953ee348102f56c50026bec32bd2de1c38715844384c1f7b825b5aa796fb900"},
	}
	stopNative := advertiseAirPlayFixture(t, entry)
	classic := entry
	classic.Service, classic.Instance = "_raop._tcp.local.", "023FBA15D979@"+name
	classic.TXT = map[string]string{"am": "ShairportSync", "sf": "0x4", "et": "0,1"}
	stopClassic := advertiseAirPlayFixture(t, classic)
	list := func() *httptest.ResponseRecorder {
		return f.request(t, "GET", base, nil, &f.admin, nil)
	}
	f.wait(t, 8*time.Second, "两种 AirPlay 服务公告已合并", func() bool {
		for _, d := range zonesSampleDecode[struct{ Items []devices.AdminDevice }](t, list(), 200).Items {
			if d.UDN == key && d.Online && d.Capabilities.AirPlay != nil &&
				d.Capabilities.AirPlay.AirPlayAddress != "" && d.Capabilities.AirPlay.RAOPAddress != "" {
				return true
			}
		}
		return false
	})
	assertUPnPSample(t, "airplay-list", list(), "192.168.144.2:7000", address.String())
	addBody["address"] = address.Addr().String()
	assertUPnPSample(t, "airplay-manual-added", f.request(t, "POST", base, addBody, &f.admin, nil),
		"192.168.144.2:7000", address.String())

	pin := map[string]string{"pin": "0123"}
	defaultFormat := devices.DeviceFormat{Codec: "alac", MaxSampleRate: 44100, MaxBitDepth: 16}
	highFormat := devices.DeviceFormat{Codec: "alac", MaxSampleRate: 48000, MaxBitDepth: 24}
	for _, req := range []struct {
		method, path string
		body         any
	}{
		{"GET", upnpAdmin + "/settings", nil}, {"GET", base, nil}, {"POST", base, addBody},
		{"POST", path + "/pair/start", nil}, {"POST", path + "/pair/finish", pin}, {"PUT", path + "/format", highFormat},
	} {
		requireAPIError(t, f.request(t, req.method, req.path, req.body, &member, nil), 403, "forbidden")
	}
	requireAPIError(t, f.request(t, "POST", path+"/pair/finish", map[string]string{"pin": "1x23"}, &f.admin, nil), 400, "invalid_input")
	assertUPnPSample(t, "airplay-pair-expired", f.request(t, "POST", path+"/pair/finish", pin, &f.admin, headers))
	assertUPnPSample(t, "airplay-pair-start", f.request(t, "POST", path+"/pair/start", nil, &f.admin, headers))
	requireAPIError(t, f.request(t, "POST", path+"/pair/start", nil, &f.admin, nil), 409, "pairing_busy")

	assertUPnPSample(t, "airplay-format", f.request(t, "PUT", path+"/format", defaultFormat, &f.admin, nil))
	for _, invalid := range []devices.DeviceFormat{
		{Codec: "mp3", MaxSampleRate: 44100, MaxBitDepth: 16},
		{Codec: "alac", MaxSampleRate: 48000, MaxBitDepth: 16},
		{Codec: "alac", MaxSampleRate: 44100, MaxBitDepth: 24},
	} {
		requireAPIError(t, f.request(t, "PUT", path+"/format", invalid, &f.admin, nil), 400, "invalid_input")
	}
	assertUPnPSample(t, "airplay-high-resolution-format", f.request(t, "PUT", path+"/format", highFormat, &f.admin, nil))

	memberDevice, ok := deviceFor(f.snapshot(t, &member), key)
	otherDevice, otherOK := deviceFor(f.snapshot(t, &other), key)
	if !ok || !otherOK || memberDevice.DeviceID == otherDevice.DeviceID || memberDevice.ZoneID == otherDevice.ZoneID ||
		memberDevice.Kind != "airplay" || memberDevice.MaxSampleRate != 48000 {
		t.Fatalf("共享成员设备 = %+v / %+v", memberDevice, otherDevice)
	}
	zonesSampleDecode[zones.DeviceResult](t, f.activate(t, &member, memberDevice, false), 200)
	occupied, _ := deviceFor(f.snapshot(t, &other), key)
	if occupied.OccupiedBy == nil || occupied.OccupiedBy.UserID != member.id {
		t.Fatalf("共享设备占用者 = %+v", occupied.OccupiedBy)
	}
	requireAPIError(t, f.activate(t, &other, otherDevice, false), 409, "device_busy")
	zonesSampleDecode[zones.DeviceResult](t, f.activate(t, &other, otherDevice, true), 200)
	zonesSampleDecode[devices.Settings](t, f.request(t, "PUT", upnpAdmin+"/settings",
		map[string]bool{"shared": false}, &f.admin, nil), 200)
	requireAPIError(t, f.activate(t, &other, otherDevice, true), 404, "not_found")
	if _, visible := deviceFor(f.snapshot(t, &member), key); visible {
		t.Fatal("关闭共享后未分配的账号仍看到设备")
	}
	zonesSampleDecode[map[string][]string](t, f.request(t, "PUT", path+"/grants",
		map[string][]string{"user_ids": {member.id}}, &f.admin, nil), 200)
	reassigned, ok := deviceFor(f.snapshot(t, &member), key)
	if !ok || reassigned.DeviceID != memberDevice.DeviceID || reassigned.OccupiedBy != nil {
		t.Fatalf("重新分配后应恢复原设备且释放占用，实际 %+v", reassigned)
	}
	if _, visible := deviceFor(f.snapshot(t, &other), key); visible {
		t.Fatal("未获分配的账号仍看到设备")
	}
	status := zonesSampleDecode[struct{ Payload json.RawMessage }](t, f.request(t, "GET", insightsAdminPath, nil, &f.admin, nil), 200)
	payload, err := schema.Decode(bytes.NewReader(status.Payload))
	if err != nil || payload.Schema != 3 || payload.Devices30d.AirPlay != "1" {
		t.Fatalf("两位用户共享同一物理设备后的统计 = %+v，错误 %v", payload, err)
	}

	clock.collision.Store(true)
	for _, model := range []struct{ id, name string }{{"02:00:00:00:00:51", "AudioAccessory5,1"}, {"02:00:00:00:00:53", "Sonos Era 300"}} {
		e := entry
		e.Instance = "ROOMusic Fixture " + model.name
		e.TXT = map[string]string{"deviceid": model.id, "model": model.name}
		advertiseAirPlayFixture(t, e)
		var blocked zones.Device
		f.wait(t, 8*time.Second, model.name+"设备公告", func() bool {
			var visible bool
			blocked, visible = deviceFor(f.snapshot(t, &f.admin), "airplay:"+model.id)
			return visible
		})
		if blocked.UnavailableReason != airplay.PrecisionUnavailable {
			t.Fatalf("%s 不可用原因 = %q", model.name, blocked.UnavailableReason)
		}
		requireAPIError(t, f.activate(t, &f.admin, blocked, false), 409, "device_unsupported")
		for _, row := range zonesSampleDecode[struct{ Items []devices.AdminDevice }](t, list(), 200).Items {
			if row.UDN == "airplay:"+model.id && (!row.Capabilities.AirPlay.PTPRequired ||
				!row.Capabilities.AirPlay.Unsupported || row.Capabilities.AirPlay.TimingReason != "port_in_use") {
				t.Fatalf("%s 端口冲突时的管理员设备信息 = %+v", model.name, row.Capabilities.AirPlay)
			}
		}
	}

	stopNative()
	stopClassic()
	f.wait(t, 8*time.Second, "接收端离线", func() bool {
		_, online := deviceFor(f.snapshot(t, &member), key)
		return !online
	})
	settings = zonesSampleDecode[devices.Settings](t, f.request(t, "PUT", upnpAdmin+"/settings",
		map[string]bool{"airplay_enabled": false}, &f.admin, nil), 200)
	if !settings.Enabled || settings.AirPlayEnabled {
		t.Fatalf("单独关闭 AirPlay 后的设置 = %+v", settings)
	}
	requireAPIError(t, f.request(t, "POST", base, addBody, &f.admin, nil), 409, "airplay_disabled")
	assertUPnPSample(t, "airplay-pair-expired", f.request(t, "POST", path+"/pair/finish", pin, &f.admin, headers))
}

func TestPostgreSQLAirPlayCredentialsEncryptedAndRestored(t *testing.T) {
	app := newIntegrationTestApplication(t)
	keyStore := func() *airplay.CredentialStore {
		return airplay.NewCredentialStore(app.database, newInstanceSecrets(app.dataDirectory))
	}
	const key = "airplay:02:00:00:00:00:01"
	want := hap.Credentials{
		ControllerID: "synthetic-controller", AccessoryID: "synthetic-accessory",
		ControllerSeed: bytes.Repeat([]byte{0x52}, 32), AccessoryPublicKey: bytes.Repeat([]byte{0x27}, 32),
	}
	ctx := t.Context()
	if err := keyStore().Save(ctx, key, want); err != nil {
		t.Fatal(err)
	}
	read := func() []byte {
		t.Helper()
		var sealed []byte
		if err := app.database.QueryRowContext(ctx, "SELECT credentials_ciphertext FROM airplay_pairings WHERE udn=$1", key).Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		return sealed
	}
	stored := read()
	if len(stored) == 0 || json.Valid(stored) || bytes.Contains(stored, []byte(want.ControllerID)) ||
		bytes.Contains(stored, []byte(want.AccessoryID)) || bytes.Contains(stored, want.ControllerSeed) ||
		bytes.Contains(stored, []byte(base64.StdEncoding.EncodeToString(want.ControllerSeed))) {
		t.Fatal("数据库中的配对凭据含有明文或可逆编码")
	}
	if got, err := keyStore().Load(ctx, key); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("重新打开同一实例密钥文件后恢复凭据失败，错误 %v", err)
	}
	if err := keyStore().Save(ctx, key, want); err != nil || bytes.Equal(stored, read()) {
		t.Fatalf("以相同配对身份更新时没有重新加密，错误 %v", err)
	}
	const differentKey = "airplay:02:00:00:00:00:02"
	mustExec(t, app, "INSERT INTO airplay_pairings(udn, credentials_ciphertext) VALUES($1, $2)", differentKey, stored)
	if _, err := keyStore().Load(ctx, differentKey); !errors.Is(err, secret.ErrCannotOpen) {
		t.Fatalf("将密文复制给其他设备后错误 = %v", err)
	}
	stored[len(stored)-1] ^= 1
	mustExec(t, app, "UPDATE airplay_pairings SET credentials_ciphertext=$2 WHERE udn=$1", key, stored)
	if _, err := keyStore().Load(ctx, key); !errors.Is(err, secret.ErrCannotOpen) {
		t.Fatalf("损坏密文后错误 = %v", err)
	}
}

// 租约测试只需一次明文 RAOP 会话。收到真实音频并完成 TEARDOWN 可区分自然结束与握手失败。
type leaseReceiver struct {
	key             string
	audio, teardown <-chan struct{}
}

func groupLeaseReceiver(t *testing.T, id string, beforeRecord func()) leaseReceiver {
	t.Helper()
	listener := lanTestListener(t)
	address := netip.MustParseAddrPort(listener.Addr().String())
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(address.Addr(), 0)))
	if err != nil {
		t.Fatal(err)
	}
	port := udp.LocalAddr().(*net.UDPAddr).Port
	done := make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		r := textproto.NewReader(bufio.NewReader(conn))
		for {
			line, err := r.ReadLine()
			if err != nil {
				return
			}
			h, err := r.ReadMIMEHeader()
			if err != nil {
				t.Error(err)
				return
			}
			if raw := h.Get("Content-Length"); raw != "" {
				n, err := strconv.ParseInt(raw, 10, 64)
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := io.CopyN(io.Discard, r.R, n); err != nil {
					t.Error(err)
					return
				}
			}
			method, _, _ := strings.Cut(line, " ")
			extra := ""
			switch method {
			case "SETUP":
				extra = fmt.Sprintf("Session: lease-test\r\nTransport: RTP/AVP/UDP;server_port=%d;control_port=%d\r\n", port, port)
			case "RECORD":
				if beforeRecord != nil {
					beforeRecord()
				}
				extra = "Audio-Latency: 11025\r\n"
			}
			if _, err := fmt.Fprintf(conn, "RTSP/1.0 200 OK\r\nCSeq: %s\r\n%sContent-Length: 0\r\n\r\n", h.Get("CSeq"), extra); err != nil {
				t.Error(err)
				return
			}
			if method == "TEARDOWN" {
				close(done)
				return
			}
		}
	})
	t.Cleanup(func() { listener.Close(); udp.Close(); workers.Wait() })
	received := make(chan struct{})
	workers.Go(func() {
		b := make([]byte, 2048)
		for {
			n, _, err := udp.ReadFromUDP(b)
			if err != nil {
				return
			}
			if n > 12 && b[1]&0x7f == 96 {
				close(received)
				return
			}
		}
	})
	advertiseAirPlayFixture(t, mdns.Entry{Service: "_raop._tcp.local.", Instance: strings.ReplaceAll(id, ":", "") + "@Lease" + id[len(id)-2:], IP: address.Addr(), Port: address.Port(), TXT: map[string]string{"am": "ShairportSync", "et": "0"}})
	return leaseReceiver{"airplay:" + id, received, done}
}

func TestPostgreSQLAirPlayGroupLeaseAfterPlaylistEnd(t *testing.T) {
	f := newUPnPFixture(t, true)
	a, b := f.createUser(t, "user"), f.createUser(t, "user")
	tracks := f.tracks(t, 2)
	zonesSampleDecode[devices.Settings](t, f.request(t, "PUT", upnpAdmin+"/settings", map[string]bool{"enabled": true, "upnp_enabled": false, "cast_enabled": false, "airplay_enabled": true}, &f.admin, nil), 200)
	ready := make(chan struct{}, 2)
	recordAck := make(chan struct{})
	release := sync.OnceFunc(func() { close(recordAck) })
	defer release()
	beforeRecord := func() func() { return sync.OnceFunc(func() { ready <- struct{}{}; <-recordAck }) }
	l := groupLeaseReceiver(t, "02:00:00:00:00:71", beforeRecord())
	m := groupLeaseReceiver(t, "02:00:00:00:00:72", beforeRecord())
	var leader, member, other zones.Device
	f.wait(t, 8*time.Second, "两个账号收到设备公告", func() bool {
		rows := f.snapshot(t, &a)
		leader, _ = deviceFor(rows, l.key)
		member, _ = deviceFor(rows, m.key)
		other, _ = deviceFor(f.snapshot(t, &b), m.key)
		return leader.Online && member.Online && other.Online
	})
	zonesSampleDecode[zones.DeviceResult](t, f.activate(t, &a, leader, false), 200)
	zonesSampleDecode[zones.RegisterDeviceResult](t, f.request(t, "POST", zonesSamplePrefix+"/zones/"+leader.ZoneID+"/group/members", map[string]string{"device_id": member.DeviceID}, &a, nil), 200)
	f.play(t, &a, leader, tracks)
	for range 2 {
		select {
		case <-ready:
		case <-time.After(2 * time.Second):
			t.Fatal("主设备和成员未同时进入 RECORD")
		}
	}
	tx, err := f.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(t.Context(), "SELECT id FROM playback_zones WHERE id=$1 FOR UPDATE", leader.ZoneID); err != nil {
		t.Fatal(err)
	}
	// 放行 RECORD 应答后继续持有行锁，直到两台接收端都收到首包或共用的等待期限到期。
	const firstPacketTimeout = 5 * time.Second
	firstPacketCtx, cancel := context.WithTimeout(t.Context(), firstPacketTimeout)
	defer cancel()
	release()
	for _, peer := range []leaseReceiver{l, m} {
		select {
		case <-peer.audio:
		case <-firstPacketCtx.Done():
			select {
			case <-peer.audio:
			default:
				t.Errorf("状态写入阻塞期间，%s 在 %s 内未收到共同首包", peer.key, firstPacketTimeout)
			}
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.wait(t, 8*time.Second, "两台接收端起播", func() bool {
		z := f.zone(t, &a, leader)
		return z.Status == "playing" && z.Group != nil && len(z.Group.Members) == 1 && z.Group.Members[0].State == "active"
	})
	for _, done := range []<-chan struct{}{l.teardown, m.teardown} {
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("接收端未收齐音频首包和 TEARDOWN")
		}
	}
	f.wait(t, 3*time.Second, "列表结束且成员 waiting", func() bool {
		z := f.zone(t, &a, leader)
		return z.Stream == nil && z.Intent == "pause" && z.Group != nil && len(z.Group.Members) == 1 && z.Group.Members[0] == (zones.GroupMemberState{DeviceID: member.DeviceID, State: "waiting"})
	})
	requireAPIError(t, f.activate(t, &b, other, false), 409, "device_busy")
	zonesSampleDecode[zones.DeviceResult](t, f.activate(t, &b, other, true), 200)
	row, ok := deviceFor(f.snapshot(t, &a), m.key)
	if !ok || row.OccupiedBy == nil || row.OccupiedBy.UserID != b.id {
		t.Fatalf("接管后成员占用 = %+v", row.OccupiedBy)
	}
}

// 放行前，真实设备服务已归还占用，zones 仍持有移出预约且数据库关系尚在。
type heldAirPlayRelease struct {
	*devices.Service
	released, commit chan struct{}
}

func (r *heldAirPlayRelease) ReleaseMember(ctx context.Context, userID, udn string) error {
	if err := r.Service.ReleaseMember(ctx, userID, udn); err != nil {
		return err
	}
	close(r.released)
	select {
	case <-r.commit:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type raopTestRenderer struct{ *zonestest.Renderer }
type raopTestSession struct{ zones.RenderSession }

func (s raopTestSession) Format() zones.StreamFormat {
	return zones.StreamFormat{Codec: "alac", SampleRate: 44100, BitDepth: 16, Channels: 2}
}
func (r raopTestRenderer) Open(ctx context.Context, spec zones.RenderSpec) (zones.RenderSession, error) {
	s, err := r.Renderer.Open(ctx, spec)
	if err != nil {
		return nil, err
	}
	return raopTestSession{s}, nil
}

func TestPostgreSQLAirPlayGroupRemovalDuringRejoin(t *testing.T) {
	f := newZonesSampleFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	service := zones.NewService(f.database, zones.Options{Renderer: raopTestRenderer{f.renderer.Renderer}})
	t.Cleanup(service.Close)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	lan := devices.NewService(ctx, f.database, logger, airplay.NewCredentialStore(f.database, nil), &ptp.Clock{})
	lan.AttachOutput(service, "", "", logger)
	r := &heldAirPlayRelease{lan, make(chan struct{}), make(chan struct{})}
	service.SetManagedOutputs(r)
	yes, no := true, false
	if _, err := lan.UpdateSettings(ctx, devices.SettingsUpdate{Enabled: &yes, Shared: &yes, AirPlayEnabled: &yes, UPnPEnabled: &no, CastEnabled: &no, SlimProtoEnabled: &no}); err != nil {
		t.Fatal(err)
	}
	leaderKey := groupLeaseReceiver(t, "02:00:00:00:00:73", nil).key
	memberKey := groupLeaseReceiver(t, "02:00:00:00:00:74", nil).key
	t.Cleanup(lan.Close)
	a, b := f.user, f.createUser(t, "user")
	var leader, member, other zones.Device
	snapshot := func(userID string) zones.Snapshot {
		s, err := service.Snapshot(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for !leader.Online || !member.Online || !other.Online {
		s := snapshot(a.id)
		leader, _ = deviceFor(s, leaderKey)
		member, _ = deviceFor(s, memberKey)
		other, _ = deviceFor(snapshot(b.id), memberKey)
		if !leader.Online || !member.Online || !other.Online {
			select {
			case <-ctx.Done():
				t.Fatal("未发现两台合成 RAOP 接收端")
			case <-time.After(40 * time.Millisecond):
			}
		}
	}
	if _, err := service.ActivateDevice(ctx, a.id, leader.DeviceID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddGroupMember(ctx, a.id, leader.ZoneID, member.DeviceID, false); err != nil {
		t.Fatal(err)
	}
	sub := service.Subscribe(a.id)
	defer sub.Close()
	removed := make(chan error, 1)
	go func() { _, err := service.RemoveGroupMember(ctx, a.id, leader.ZoneID, member.DeviceID); removed <- err }()
	select {
	case <-r.released:
	case err := <-removed:
		t.Fatalf("未经过设备释放入口：%v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	release := sync.OnceFunc(func() { close(r.commit) })
	defer release()
	if _, err := service.Command(ctx, a.id, leader.ZoneID, zones.Command{Command: "play_tracks", TrackIDs: f.tracks[:1]}); err != nil {
		t.Fatal(err)
	}
	// 认领失败时 runMember 发布 offline，证明借用已发生在提交屏障内。
	var projection zones.Zone
	for {
		select {
		case msg := <-sub.Events:
			if msg.ApplyToOutput(&projection, leader.ZoneID, leader.DeviceID) && projection.Group != nil && len(projection.Group.Members) == 1 {
				state := projection.Group.Members[0].State
				if state == "active" {
					t.Fatal("移出未提交时，旧主输出重新取得了成员")
				}
				if state == "offline" {
					goto attempted
				}
			}
		case <-ctx.Done():
			t.Fatal("未观察到新流的重新认领结果")
		}
	}
attempted:
	release()
	if err := <-removed; err != nil {
		t.Fatal(err)
	}
	row, ok := deviceFor(snapshot(a.id), memberKey)
	if !ok || row.Group != nil || row.OccupiedBy != nil {
		t.Fatalf("提交后成员仍有组或占用：%+v", row)
	}
	if _, err := service.ActivateDevice(ctx, b.id, other.DeviceID, false); err != nil {
		t.Fatalf("另一账号普通认领：%v", err)
	}
}
