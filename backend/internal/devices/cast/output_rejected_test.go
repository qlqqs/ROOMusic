package cast

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/cast/castv2"
	"github.com/qlqq/roomusic/backend/internal/devices/lan"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/zonestest"
)

// castStore 合成一个空播放区和一条目录摘要，写入只确认行数；写法同 devices 包的 handoffStore。
type castStore struct{ track string }

func (d *castStore) Driver() driver.Driver                        { return d }
func (d *castStore) Open(string) (driver.Conn, error)             { return d, nil }
func (d *castStore) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *castStore) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("夹具不使用预编译语句")
}
func (d *castStore) Begin() (driver.Tx, error)                                    { return d, nil }
func (d *castStore) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) { return d, nil }
func (d *castStore) Commit() error                                                { return nil }
func (d *castStore) Rollback() error                                              { return nil }
func (d *castStore) Close() error                                                 { return nil }
func (d *castStore) CheckNamedValue(*driver.NamedValue) error                     { return nil }
func (d *castStore) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}

type castRows struct {
	values   []driver.Value
	consumed bool
}

func (r *castRows) Columns() []string { return make([]string, len(r.values)) }
func (r *castRows) Close() error      { return nil }
func (r *castRows) Next(dst []driver.Value) error {
	if r.values == nil || r.consumed {
		return io.EOF
	}
	copy(dst, r.values)
	r.consumed = true
	return nil
}
func (d *castStore) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(q, "WITH selected_tracks AS MATERIALIZED"):
		return &castRows{values: []driver.Value{
			d.track, "合成录音", "演奏者", true, 2.0, "file", "flac", 24, 48000, 2, nil,
			d.track, "合成发行", "合成发行", nil, nil, "演奏者", nil, nil, nil, nil, "[]", 1, 1, 0, nil, nil, nil, nil, "[]", "[]",
			d.track, "[]", nil,
		}}, nil
	case strings.Contains(q, "SELECT id FROM playback_zones"):
		return &castRows{values: []driver.Value{args[1].Value}}, nil
	case strings.Contains(q, "FROM playback_"):
		return &castRows{}, nil
	default:
		return nil, fmt.Errorf("未期望的夹具查询：%s", q)
	}
}

// castScript 是一台合成 Cast 接收端：按请求类型计数，指定的类型回拒绝回执（如 INVALID_REQUEST）。
type castScript struct {
	mu      sync.Mutex
	counts  map[string]int
	volumes []string
	reject  map[string]string
	app     bool
	state   string
	content string
}

func (s *castScript) set(request, reply string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reply == "" {
		delete(s.reject, request)
	} else {
		s.reject[request] = reply
	}
}

func (s *castScript) count(request string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[request]
}

func (s *castScript) serve(conn net.Conn) {
	defer conn.Close()
	for {
		m, err := castv2.Read(conn)
		if err != nil {
			return
		}
		var request struct {
			Type      string          `json:"type"`
			RequestID int             `json:"requestId"`
			Volume    json.RawMessage `json:"volume"`
			Media     struct {
				ContentID string `json:"contentId"`
			} `json:"media"`
		}
		if json.Unmarshal(m.Payload, &request) != nil {
			return
		}
		reply := func(body map[string]any) {
			data, _ := json.Marshal(body)
			_ = castv2.Write(conn, castv2.Message{Source: m.Destination, Destination: m.Source, Namespace: m.Namespace, Payload: data})
		}
		if m.Namespace == castv2.Heartbeat {
			if request.Type == "PING" {
				reply(map[string]any{"type": "PONG"})
			}
			continue
		}
		if m.Namespace != castv2.Receiver && m.Namespace != castv2.Media {
			continue
		}
		s.mu.Lock()
		s.counts[request.Type]++
		if request.Type == "SET_VOLUME" {
			s.volumes = append(s.volumes, string(request.Volume))
		}
		rejected := s.reject[request.Type]
		if rejected == "" {
			switch request.Type {
			case "LAUNCH":
				s.app = true
			case "LOAD":
				s.state, s.content = "PLAYING", request.Media.ContentID
			case "PAUSE":
				s.state = "PAUSED"
			case "PLAY":
				s.state = "PLAYING"
			}
		}
		apps := []map[string]string{}
		if s.app {
			apps = append(apps, map[string]string{"appId": castv2.DefaultApp, "transportId": "transport-test", "sessionId": "session-test"})
		}
		media := []map[string]any{{"mediaSessionId": 7, "playerState": s.state, "currentTime": 0, "media": map[string]string{"contentId": s.content}}}
		s.mu.Unlock()
		switch {
		case rejected != "":
			reply(map[string]any{"type": rejected, "requestId": request.RequestID})
		case m.Namespace == castv2.Receiver:
			reply(map[string]any{"type": "RECEIVER_STATUS", "requestId": request.RequestID, "status": map[string]any{
				"applications": apps, "volume": map[string]any{"controlType": "attenuation", "level": 0.5, "muted": false}}})
		default:
			reply(map[string]any{"type": "MEDIA_STATUS", "requestId": request.RequestID, "status": media})
		}
	}
}

// startCastReceiver 在本机局域网地址上起 TLS 监听：castv2.Dial 只连局域网地址。没有时跳过，写法同 app 包的 lanTestListener。
func startCastReceiver(t *testing.T) (string, *castScript) {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var l net.Listener
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		if err == nil && lan.IsLANAddress(prefix.Addr()) {
			if l, err = net.Listen("tcp4", net.JoinHostPort(prefix.Addr().String(), "0")); err == nil {
				break
			}
		}
	}
	if l == nil {
		t.Skip("测试需要本机局域网 IPv4 地址")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: "合成 Cast"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	listener := tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12})
	t.Cleanup(func() { listener.Close() })
	script := &castScript{counts: map[string]int{}, reject: map[string]string{}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go script.serve(conn)
		}
	}()
	return l.Addr().String(), script
}

type castFixture struct {
	*session
	service                *zones.Service
	script                 *castScript
	user, deviceID, zoneID string
}

// newCastFixture 用真实的 zones 服务认领托管 Cast 输出并开始播放一条流；会话方法由用例直接调用。
func newCastFixture(t *testing.T) *castFixture {
	t.Helper()
	address, script := startCastReceiver(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	track, user := uuid.New(), uuid.New()
	db := sql.OpenDB(&castStore{track})
	t.Cleanup(func() { db.Close() })
	service := zones.NewService(db, zones.Options{Renderer: zonestest.NewRenderer(zonestest.Options{})})
	t.Cleanup(service.Close)
	rate, bits := 48000, 24
	caps := zones.Capabilities{MaxChannels: 2, DSD: "none", Volume: "number",
		StreamFormats: []zones.StreamFormatCapability{{Codec: "flac", MIMEType: "audio/flac", Lossless: true, MaxSampleRate: &rate, MaxBitDepth: &bits}}}
	volume := 0.5
	managed := zones.ManagedDevice{Kind: "cast", UDN: "cast:0123456789abcdef0123456789abcdef", Name: "合成 Cast", MaxSampleRate: rate, Capabilities: caps, InitialVolume: &volume}
	service.SetManagedOutputs(&zonestest.GroupOutputs{Service: service, Devices: []zones.ManagedDevice{managed}})
	snapshot, err := service.Snapshot(ctx, user)
	if err != nil || len(snapshot.Devices) != 1 {
		t.Fatalf("托管设备快照 = %+v，错误 %v", snapshot, err)
	}
	speaker := snapshot.Devices[0]
	claim, err := service.ClaimOutput(ctx, user, speaker.DeviceID, zones.ClaimOutputInput{Managed: true, Protocol: 1, Capabilities: caps})
	if err != nil {
		t.Fatal(err)
	}
	service.SetManagedOutputs(nil)
	played, err := service.Command(ctx, user, speaker.ZoneID, zones.Command{Command: "play_tracks", TrackIDs: []string{track}})
	if err != nil || played.Zone.Stream == nil {
		t.Fatalf("播放区没有开始播放：%+v，错误 %v", played.Zone, err)
	}
	client, err := castv2.Dial(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	output := &Output{Zones: service, UserID: user, DeviceID: speaker.DeviceID, ZoneID: speaker.ZoneID, SessionID: claim.SessionID,
		BaseURL: "http://192.168.10.9", Address: address, Online: func() bool { return true }, Offline: func() {}, Logger: slog.New(slog.DiscardHandler)}
	return &castFixture{
		session: &session{Output: output, client: client, ctx: ctx, zone: played.Zone, volume: castv2.Volume{ControlType: "attenuation"}},
		service: service, script: script, user: user, deviceID: speaker.DeviceID, zoneID: speaker.ZoneID,
	}
}

func (f *castFixture) command(t *testing.T, name string) {
	t.Helper()
	result, err := f.service.Command(f.ctx, f.user, f.zoneID, zones.Command{Command: name})
	if err != nil {
		t.Fatal(err)
	}
	f.zone = result.Zone
}

// SET_VOLUME 回 INVALID_REQUEST：照常启动并加载媒体；同一个值不再重发，换一个值照常发送。
func TestCastOutputVolumeRejectedKeepsLoading(t *testing.T) {
	f := newCastFixture(t)
	f.script.set("SET_VOLUME", "INVALID_REQUEST")
	if err := f.apply(); err != nil {
		t.Fatalf("音量被拒后输出退出：%v", err)
	}
	if f.script.count("LAUNCH") != 1 || f.script.count("LOAD") != 1 || f.state != "PLAYING" {
		t.Fatalf("音量被拒后没有加载媒体：请求 %v，状态 %s", f.script.counts, f.state)
	}
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if got := f.script.count("SET_VOLUME"); got != 1 {
		t.Fatalf("被拒的同一个音量重发了：SET_VOLUME %d 次", got)
	}
	if _, err := f.service.SetVolume(f.ctx, f.user, f.deviceID, 0.37, false); err != nil {
		t.Fatal(err)
	}
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if f.script.count("SET_VOLUME") != 2 || f.script.volumes[1] != `{"level":0.37}` {
		t.Fatalf("换一个音量后没有发送：%v", f.script.volumes)
	}
}

// PAUSE 回 INVALID_REQUEST：只记日志，输出不退出。
func TestCastOutputPauseRejectedKeepsRunning(t *testing.T) {
	f := newCastFixture(t)
	if err := f.apply(); err != nil || f.state != "PLAYING" {
		t.Fatalf("起播：状态 %s，错误 %v", f.state, err)
	}
	f.script.set("PAUSE", "INVALID_REQUEST")
	f.command(t, "pause")
	if err := f.apply(); err != nil {
		t.Fatalf("暂停被拒后输出退出：%v", err)
	}
	if f.script.count("PAUSE") != 1 {
		t.Fatalf("没有发送暂停：%v", f.script.counts)
	}
}

// 启动或加载被拒报这条流的流中断：播放区按 seq 匹配到当前流并换新流，输出不退出。
func TestCastOutputLoadRejectedReportsStreamLost(t *testing.T) {
	for _, tc := range []struct{ request, reply string }{
		{"LOAD", "LOAD_FAILED"},
		{"LAUNCH", "LAUNCH_ERROR"},
	} {
		t.Run(tc.reply, func(t *testing.T) {
			f := newCastFixture(t)
			f.script.set(tc.request, tc.reply)
			first := f.zone.Stream.Seq
			if err := f.apply(); err != nil {
				t.Fatalf("%s 后输出退出：%v", tc.reply, err)
			}
			if f.script.count(tc.request) != 1 || f.zone.Stream == nil || f.zone.Stream.Seq == first {
				t.Fatalf("播放区没有收到流 %d 的流中断：当前流 %v，请求 %v", first, streamSeq(f.zone), f.script.counts)
			}
		})
	}
}

// streamSeq 只取当前流的序号，失败信息不打印整条流。
func streamSeq(z zones.Zone) any {
	if z.Stream == nil {
		return nil
	}
	return z.Stream.Seq
}
