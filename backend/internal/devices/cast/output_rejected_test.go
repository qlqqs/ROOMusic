package cast

import (
	"cmp"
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

// castStore 合成一个空播放区和若干条目录摘要，写入只确认行数；写法同 devices 包的 handoffStore。
// 第二首起换成 16 bit、44.1 kHz，与第一首格式不同。
type castStore struct{ tracks []string }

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
	rows [][]driver.Value
	next int
}

func (r *castRows) Columns() []string {
	if len(r.rows) == 0 {
		return nil
	}
	return make([]string, len(r.rows[0]))
}
func (r *castRows) Close() error { return nil }
func (r *castRows) Next(dst []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dst, r.rows[r.next])
	r.next++
	return nil
}
func (d *castStore) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(q, "WITH selected_tracks AS MATERIALIZED"):
		rows := &castRows{}
		for i, track := range d.tracks {
			depth, rate := 24, 48000
			if i > 0 {
				depth, rate = 16, 44100
			}
			rows.rows = append(rows.rows, []driver.Value{
				track, fmt.Sprintf("合成录音 %d", i+1), "演奏者", true, 2.0, "file", "flac", depth, rate, 2, nil,
				track, "合成发行", "合成发行", nil, nil, "演奏者", nil, nil, nil, nil, "[]", 1, 1, 0, nil, nil, nil, nil, "[]", "[]",
				track, "[]", nil,
			})
		}
		return rows, nil
	// 播放区按目录读取修订号复用曲目摘要；夹具的目录不变，修订号固定。
	case strings.Contains(q, "FROM catalog_read_versions"):
		return &castRows{rows: [][]driver.Value{{int64(1)}}}, nil
	case strings.Contains(q, "SELECT id FROM playback_zones"):
		return &castRows{rows: [][]driver.Value{{args[1].Value}}}, nil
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
	loads   []string // 每次 LOAD 请求的 contentId，含被拒的
	reject  map[string]string
	app     bool
	state   string
	content string
	// loadState 是 LOAD 成功后回执里的播放状态，空时为 PLAYING。
	loadState string
	// 最近一条连接与发送端编号，broadcast 用它主动发媒体状态。
	conn    net.Conn
	sender  string
	writeMu sync.Mutex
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

func (s *castScript) loaded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.loads...)
}

func (s *castScript) setLoadState(state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadState = state
}

// broadcast 让接收端主动发一条媒体状态，如 IDLE/FINISHED。
func (s *castScript) broadcast(t *testing.T, state, reason string) {
	t.Helper()
	s.mu.Lock()
	s.state = state
	status := []map[string]any{{"mediaSessionId": 7, "playerState": state, "idleReason": reason, "currentTime": 0, "media": map[string]string{"contentId": s.content}}}
	conn, sender := s.conn, s.sender
	s.mu.Unlock()
	data, _ := json.Marshal(map[string]any{"type": "MEDIA_STATUS", "requestId": 0, "status": status})
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := castv2.Write(conn, castv2.Message{Source: "transport-test", Destination: sender, Namespace: castv2.Media, Payload: data}); err != nil {
		t.Fatal(err)
	}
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
			s.writeMu.Lock()
			defer s.writeMu.Unlock()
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
		s.conn, s.sender = conn, m.Source
		s.counts[request.Type]++
		switch request.Type {
		case "SET_VOLUME":
			s.volumes = append(s.volumes, string(request.Volume))
		case "LOAD":
			s.loads = append(s.loads, request.Media.ContentID)
		}
		rejected := s.reject[request.Type]
		if rejected == "" {
			switch request.Type {
			case "LAUNCH":
				s.app = true
			case "LOAD":
				s.state, s.content = cmp.Or(s.loadState, "PLAYING"), request.Media.ContentID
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
	service                        *zones.Service
	renderer                       *zonestest.Renderer
	script                         *castScript
	tracks                         []string
	user, deviceID, zoneID, sessID string
}

// newCastFixture 用真实的 zones 服务认领托管 Cast 输出并开始播放一首歌；会话方法由用例直接调用。
func newCastFixture(t *testing.T) *castFixture {
	return newCastQueueFixture(t, 1)
}

// newCastQueueFixture 同 newCastFixture，播放 count 首歌。
func newCastQueueFixture(t *testing.T, count int) *castFixture {
	t.Helper()
	address, script := startCastReceiver(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	user := uuid.New()
	tracks := make([]string, count)
	for i := range tracks {
		tracks[i] = uuid.New()
	}
	db := sql.OpenDB(&castStore{tracks})
	t.Cleanup(func() { db.Close() })
	renderer := zonestest.NewRenderer(zonestest.Options{})
	service := zones.NewService(db, zones.Options{Renderer: renderer})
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
	played, err := service.Command(ctx, user, speaker.ZoneID, zones.Command{Command: "play_tracks", TrackIDs: tracks})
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
		service: service, renderer: renderer, script: script, tracks: tracks,
		user: user, deviceID: speaker.DeviceID, zoneID: speaker.ZoneID, sessID: claim.SessionID,
	}
}

// openNext 让当前流在第一首末尾报格式边界，播放区据此打开第二首的接续流；等播放区给出下一条流后返回。
func (f *castFixture) openNext(t *testing.T) {
	t.Helper()
	var current *zonestest.Session
	for _, s := range f.renderer.Sessions() {
		if s.Spec().Seq == f.zone.Stream.Seq {
			current = s
		}
	}
	if current == nil {
		t.Fatalf("找不到流 %d 的渲染会话", f.zone.Stream.Seq)
	}
	spec := current.Spec()
	next, ok := spec.Cursor.Next(spec.Start.EntryID)
	if !ok {
		t.Fatal("播放队列没有第二首")
	}
	sub, err := f.service.SubscribeOutput(f.ctx, f.user, f.sessID)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err := current.Emit(zones.Event{Kind: "format_boundary", EntryID: spec.Start.EntryID, NextEntryID: next.EntryID, Reason: "format"}); err != nil {
		t.Fatal(err)
	}
	for f.zone.NextStream == nil {
		select {
		case msg := <-sub.Events:
			f.receive(msg)
		case <-f.ctx.Done():
			t.Fatal("播放区没有给出下一条流")
		}
	}
}

// deliver 让接收端广播一条媒体状态，并像输出循环一样交给会话处理。
func (f *castFixture) deliver(t *testing.T, state, reason string) error {
	t.Helper()
	f.script.broadcast(t, state, reason)
	select {
	case e := <-f.client.Events():
		return f.event(e)
	case <-f.ctx.Done():
		t.Fatalf("没有收到接收端广播的 %s/%s", state, reason)
		return nil
	}
}

// startQueue 起播两首格式不同的歌，等播放区给出第二首的接续流；返回第一首的地址。
func startQueue(t *testing.T, f *castFixture) string {
	t.Helper()
	if err := f.apply(); err != nil || f.state != "PLAYING" {
		t.Fatalf("起播：状态 %s，错误 %v", f.state, err)
	}
	f.openNext(t)
	return f.script.loaded()[0]
}

// currentTrack 是播放区的当前曲目，没有时为空。
func currentTrack(z zones.Zone) string {
	if z.Current == nil {
		return ""
	}
	return z.Current.Track.TrackID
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

// PAUSE 回 INVALID_REQUEST：改发 STOP，播放区显示已暂停；接收端随后的 IDLE/CANCELLED 不让输出退出，继续播放时重新 LOAD。
func TestCastOutputPauseRejectedStopsAndReloads(t *testing.T) {
	f := newCastFixture(t)
	if err := f.apply(); err != nil || f.state != "PLAYING" {
		t.Fatalf("起播：状态 %s，错误 %v", f.state, err)
	}
	f.script.set("PAUSE", "INVALID_REQUEST")
	f.command(t, "pause")
	if err := f.apply(); err != nil {
		t.Fatalf("暂停被拒后输出退出：%v", err)
	}
	if f.script.count("PAUSE") != 1 || f.script.count("STOP") != 1 || f.zone.Status != "paused" {
		t.Fatalf("暂停被拒后没有改发停止：请求 %v，播放区状态 %s", f.script.counts, f.zone.Status)
	}
	if err := f.deliver(t, "IDLE", "CANCELLED"); err != nil {
		t.Fatalf("停止后接收端的 IDLE/CANCELLED 让输出退出：%v", err)
	}
	f.command(t, "play")
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if f.script.count("LOAD") != 2 || f.state != "PLAYING" {
		t.Fatalf("继续播放时没有重新加载：请求 %v，状态 %s", f.script.counts, f.state)
	}
}

// 第一首放完、加载第二首时 LOAD 被拒一次：不重新加载第一首，恢复后播第二首。
func TestCastOutputNextLoadRejectedOnceDoesNotReplayFinished(t *testing.T) {
	f := newCastQueueFixture(t, 2)
	first := startQueue(t, f)
	f.script.set("LOAD", "LOAD_FAILED")
	if err := f.deliver(t, "IDLE", "FINISHED"); err != nil {
		t.Fatalf("加载第二首被拒后输出退出：%v", err)
	}
	f.script.set("LOAD", "")
	f.retry = nil // 重新加载的间隔已到
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	loads := f.script.loaded()
	if n := countLoads(loads, first); n != 1 {
		t.Fatalf("第一首加载了 %d 次，LOAD 记录 %v", n, loads)
	}
	if f.state != "PLAYING" || loads[len(loads)-1] == first || currentTrack(f.zone) != f.tracks[1] {
		t.Fatalf("恢复后没有播第二首：状态 %s，LOAD 记录 %v，播放区当前曲目 %q", f.state, loads, currentTrack(f.zone))
	}
}

// 第二首加载成功、还在缓冲时接收端报 IDLE/ERROR：只加载新的下一条流，不重新加载第一首。
func TestCastOutputNextErrorAfterLoadDoesNotReplayFinished(t *testing.T) {
	f := newCastQueueFixture(t, 2)
	first := startQueue(t, f)
	f.script.setLoadState("BUFFERING")
	if err := f.deliver(t, "IDLE", "FINISHED"); err != nil {
		t.Fatal(err)
	}
	if err := f.deliver(t, "IDLE", "ERROR"); err != nil {
		t.Fatalf("第二首加载后报错让输出退出：%v", err)
	}
	f.script.setLoadState("")
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	loads := f.script.loaded()
	if n := countLoads(loads, first); n != 1 || len(loads) != 3 {
		t.Fatalf("第一首加载了 %d 次，LOAD 记录 %v，期望第一首、第二首、新的下一条流各一次", n, loads)
	}
	if f.state != "PLAYING" || currentTrack(f.zone) != f.tracks[1] {
		t.Fatalf("没有播新的下一条流：状态 %s，播放区当前曲目 %q", f.state, currentTrack(f.zone))
	}
}

// countLoads 数地址在 LOAD 记录里出现了几次。
func countLoads(loads []string, uri string) int {
	n := 0
	for _, l := range loads {
		if l == uri {
			n++
		}
	}
	return n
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
