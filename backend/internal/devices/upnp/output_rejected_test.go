package upnp

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/zonestest"
)

// rejectStore 合成一个空播放区和若干条目录摘要，写入只确认行数；写法同 devices 包的 handoffStore。
// 第二首起换成 16 bit、44.1 kHz，与第一首格式不同。
type rejectStore struct{ tracks []string }

func (d *rejectStore) Driver() driver.Driver                        { return d }
func (d *rejectStore) Open(string) (driver.Conn, error)             { return d, nil }
func (d *rejectStore) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *rejectStore) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("夹具不使用预编译语句")
}
func (d *rejectStore) Begin() (driver.Tx, error)                                    { return d, nil }
func (d *rejectStore) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) { return d, nil }
func (d *rejectStore) Commit() error                                                { return nil }
func (d *rejectStore) Rollback() error                                              { return nil }
func (d *rejectStore) Close() error                                                 { return nil }
func (d *rejectStore) CheckNamedValue(*driver.NamedValue) error                     { return nil }
func (d *rejectStore) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}

type rejectRows struct {
	rows [][]driver.Value
	next int
}

func (r *rejectRows) Columns() []string {
	if len(r.rows) == 0 {
		return nil
	}
	return make([]string, len(r.rows[0]))
}
func (r *rejectRows) Close() error { return nil }
func (r *rejectRows) Next(dst []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dst, r.rows[r.next])
	r.next++
	return nil
}
func (d *rejectStore) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(q, "WITH selected_tracks AS MATERIALIZED"):
		rows := &rejectRows{}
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
		return &rejectRows{rows: [][]driver.Value{{int64(1)}}}, nil
	case strings.Contains(q, "SELECT id FROM playback_zones"):
		return &rejectRows{rows: [][]driver.Value{{args[1].Value}}}, nil
	case strings.Contains(q, "FROM playback_"):
		return &rejectRows{}, nil
	default:
		return nil, fmt.Errorf("未期望的夹具查询：%s", q)
	}
}

const upnpFault = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>501</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>`

// actionScript 按动作名决定渲染器的回复：fault 是带 SOAP Fault 的拒绝，http500 是没有 Fault 的通信失败。
type actionScript struct {
	mu      sync.Mutex
	counts  map[string]int
	bodies  map[string][]string
	replies map[string]string
}

func (s *actionScript) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, action, _ := strings.Cut(strings.Trim(r.Header.Get("SOAPACTION"), `"`), "#")
		if action == "" {
			next.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		s.mu.Lock()
		s.counts[action]++
		s.bodies[action] = append(s.bodies[action], string(body))
		reply := s.replies[action]
		s.mu.Unlock()
		switch reply {
		case "fault":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, upnpFault)
		case "http500":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func (s *actionScript) set(action, reply string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reply == "" {
		delete(s.replies, action)
	} else {
		s.replies[action] = reply
	}
}

func (s *actionScript) count(action string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[action]
}

func (s *actionScript) last(action string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	bodies := s.bodies[action]
	if len(bodies) == 0 {
		return ""
	}
	return bodies[len(bodies)-1]
}

type rejectFixture struct {
	*outputSession
	service                        *zones.Service
	renderer                       *zonestest.Renderer
	script                         *actionScript
	tracks                         []string
	user, deviceID, zoneID, sessID string
}

// newRejectFixture 用真实的 zones 服务认领托管 UPnP 输出并开始播放一首歌；会话方法由用例直接调用。
func newRejectFixture(t *testing.T) *rejectFixture {
	return newRejectQueueFixture(t, "upnp", 1)
}

// newRejectQueueFixture 同 newRejectFixture，播放 count 首歌；kind 为 sonos 时按 Sonos 原生输出认领并设好 SonosRooms。
func newRejectQueueFixture(t *testing.T, kind string, count int) *rejectFixture {
	t.Helper()
	script := &actionScript{counts: map[string]int{}, bodies: map[string][]string{}, replies: map[string]string{}}
	fakeDescriptionTransport(t, script.wrap)
	device, err := ManualDescription(t.Context(), testDescription)
	if err != nil {
		t.Fatal(err)
	}
	if !device.Capabilities.Pause || device.Capabilities.Volume != "number" {
		t.Fatalf("合成渲染器能力 = %+v，用例需要暂停与数值音量", device.Capabilities)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	user := uuid.New()
	tracks := make([]string, count)
	for i := range tracks {
		tracks[i] = uuid.New()
	}
	db := sql.OpenDB(&rejectStore{tracks})
	t.Cleanup(func() { db.Close() })
	renderer := zonestest.NewRenderer(zonestest.Options{})
	options := zones.Options{Renderer: renderer}
	if kind == "sonos" {
		// Sonos 先把整首写成文件再推地址；静音长流读不到尾，换成读完即止的短文件。
		options.Renderer, options.TempDir = finiteRenderer{renderer}, t.TempDir()
		// 播放区计时器（如接续流的去抖重建）不自动触发，用例的步骤不受真实时间影响。
		options.AfterFunc = func(time.Duration, func()) zones.Timer { return heldTimer{} }
	}
	service := zones.NewService(db, options)
	t.Cleanup(service.Close)
	rate, bits := 48000, 24
	caps := zones.Capabilities{MaxChannels: 2, DSD: "none", Volume: "number",
		StreamFormats: []zones.StreamFormatCapability{{Codec: "flac", MIMEType: "audio/flac", Lossless: true, MaxSampleRate: &rate, MaxBitDepth: &bits}}}
	volume := 0.5
	managed := zones.ManagedDevice{Kind: kind, UDN: device.UDN, Name: "合成渲染器", MaxSampleRate: rate, Capabilities: caps, InitialVolume: &volume}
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
	output := &Output{
		Zones: service, Registry: NewRegistry(), UserID: user, DeviceID: speaker.DeviceID, ZoneID: speaker.ZoneID,
		SessionID: claim.SessionID, BaseURL: "http://192.168.10.9", Device: device, Logger: slog.New(slog.DiscardHandler),
	}
	if kind == "sonos" {
		output.SonosRooms = soloRooms{}
	}
	return &rejectFixture{
		outputSession: &outputSession{Output: output, ctx: ctx, volume: -1, zone: played.Zone},
		service:       service, renderer: renderer, script: script, tracks: tracks,
		user: user, deviceID: speaker.DeviceID, zoneID: speaker.ZoneID, sessID: claim.SessionID,
	}
}

type heldTimer struct{}

func (heldTimer) Stop() bool { return true }

// soloRooms 是没有成员的 Sonos 主房间：协调成员不做任何事。
type soloRooms struct{}

func (soloRooms) Reconcile(context.Context, Device, zones.Zone, bool) error { return nil }

// finiteRenderer 打开的会话 Body 只有几个字节，Sonos 文件立刻写完；事件与游标仍是静音渲染器的。
type finiteRenderer struct{ *zonestest.Renderer }

type finiteSession struct{ *zonestest.Session }

func (r finiteRenderer) Open(ctx context.Context, spec zones.RenderSpec) (zones.RenderSession, error) {
	session, err := r.Renderer.Open(ctx, spec)
	if err != nil {
		return nil, err
	}
	return finiteSession{session.(*zonestest.Session)}, nil
}

func (finiteSession) Body() io.Reader { return strings.NewReader("fLaC") }

// emit 让流 seq 的渲染会话发出一个事件，等播放区发布的状态满足 done 后更新会话所见的播放区。
func (f *rejectFixture) emit(t *testing.T, seq int64, event zones.Event, done func(zones.Zone) bool) {
	t.Helper()
	sub, err := f.service.SubscribeOutput(f.ctx, f.user, f.sessID)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err := f.session(t, seq).Emit(event); err != nil {
		t.Fatal(err)
	}
	zone := f.zone
	for !done(zone) {
		select {
		case msg := <-sub.Events:
			msg.ApplyToOutput(&zone, f.zoneID, f.deviceID)
		case <-f.ctx.Done():
			t.Fatalf("播放区没有处理渲染事件 %s", event.Kind)
		}
	}
	f.zone = zone
}

// session 找到流 seq 的渲染会话。
func (f *rejectFixture) session(t *testing.T, seq int64) *zonestest.Session {
	t.Helper()
	for _, s := range f.renderer.Sessions() {
		if s.Spec().Seq == seq {
			return s
		}
	}
	t.Fatalf("找不到流 %d 的渲染会话", seq)
	return nil
}

// openNext 让当前流在第一首末尾报格式边界，播放区据此打开第二首的接续流；等播放区给出下一条流后返回。
func (f *rejectFixture) openNext(t *testing.T) {
	t.Helper()
	spec := f.session(t, f.zone.Stream.Seq).Spec()
	next, ok := spec.Cursor.Next(spec.Start.EntryID)
	if !ok {
		t.Fatal("播放队列没有第二首")
	}
	f.emit(t, f.zone.Stream.Seq, zones.Event{Kind: "format_boundary", EntryID: spec.Start.EntryID, NextEntryID: next.EntryID, Reason: "format"},
		func(z zones.Zone) bool { return z.NextStream != nil })
}

// waitFile 等 Sonos 把流 seq 写成文件，之后才能推它的地址。
func (f *rejectFixture) waitFile(t *testing.T, seq int64) {
	t.Helper()
	for {
		info, err := f.service.SonosStream(f.user, f.sessID, seq)
		if !errors.Is(err, zones.ErrSonosRendering) {
			if err != nil {
				t.Fatalf("流 %d 的 Sonos 文件：%v", seq, err)
			}
			return
		}
		select {
		case <-info.Ready:
		case <-f.ctx.Done():
			t.Fatalf("流 %d 的 Sonos 文件没有写完", seq)
		}
	}
}

// finishFirst 相当于轮询读到第一首已放完：标记放完并推下一条流，与 poll 的放完分支相同。
func (f *rejectFixture) finishFirst() error {
	f.setState("STOPPED")
	f.ended = true
	return f.push(f.zone.NextStream)
}

// pushedURIs 按顺序列出设备收到的推流地址（SetAVTransportURI 的 CurrentURI）。
func (s *actionScript) pushedURIs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	uris := []string{}
	for _, body := range s.bodies["SetAVTransportURI"] {
		_, rest, _ := strings.Cut(body, "<CurrentURI>")
		uri, _, _ := strings.Cut(rest, "</CurrentURI>")
		uris = append(uris, uri)
	}
	return uris
}

// currentTrack 是播放区的当前曲目，没有时为空。
func currentTrack(z zones.Zone) string {
	if z.Current == nil {
		return ""
	}
	return z.Current.Track.TrackID
}

func (f *rejectFixture) command(t *testing.T, name string) {
	t.Helper()
	result, err := f.service.Command(f.ctx, f.user, f.zoneID, zones.Command{Command: name})
	if err != nil {
		t.Fatal(err)
	}
	f.zone = result.Zone
}

// applyUntil 重复一轮播放区事件，直到条件成立；每轮相当于推流被拒后的重推间隔已到、输出循环收到一次播放区事件。
func (f *rejectFixture) applyUntil(t *testing.T, rounds int, done func() bool) {
	t.Helper()
	for range rounds {
		f.retry = nil
		if err := f.apply(); err != nil {
			t.Fatalf("设备拒绝命令后会话出错：%v", err)
		}
		if done() {
			return
		}
	}
	t.Fatalf("%d 轮后仍未达到期望状态：状态 %s，动作 %v", rounds, f.state, f.script.counts)
}

// 调音量被拒后照常推流起播；同一个值不再重发，换一个值照常发送。
func TestUPnPOutputVolumeRejectedKeepsPlaying(t *testing.T) {
	f := newRejectFixture(t)
	f.script.set("SetVolume", "fault")
	if err := f.apply(); err != nil {
		t.Fatalf("音量被拒中断了播放：%v", err)
	}
	if f.script.count("SetAVTransportURI") != 1 || f.script.count("Play") != 1 || f.state != "PLAYING" {
		t.Fatalf("音量被拒后没有推流起播：动作 %v，状态 %s", f.script.counts, f.state)
	}
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if got := f.script.count("SetVolume"); got != 1 {
		t.Fatalf("被拒的同一个音量重发了：SetVolume %d 次", got)
	}
	if _, err := f.service.SetVolume(f.ctx, f.user, f.deviceID, 0.37, false); err != nil {
		t.Fatal(err)
	}
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if f.script.count("SetVolume") != 2 || !strings.Contains(f.script.last("SetVolume"), "<DesiredVolume>37</DesiredVolume>") {
		t.Fatalf("换一个音量后没有发送：SetVolume %d 次，最后一次 %s", f.script.count("SetVolume"), f.script.last("SetVolume"))
	}
}

// 推流被拒（SOAP Fault）报这条流的流中断，播放区据此换新流；只回 HTTP 500 算通信失败，下一轮重新推流。
func TestUPnPOutputSetURIRejectedVersusCommunicationFailure(t *testing.T) {
	t.Run("被拒", func(t *testing.T) {
		f := newRejectFixture(t)
		f.script.set("SetAVTransportURI", "fault")
		first := f.zone.Stream.Seq
		if err := f.apply(); err != nil {
			t.Fatalf("推流被拒应报流中断而不是出错：%v", err)
		}
		if f.zone.Stream == nil || f.zone.Stream.Seq == first || f.script.count("Play") != 0 {
			t.Fatalf("播放区没有收到流 %d 的流中断：当前流 %v，动作 %v", first, streamSeq(f.zone), f.script.counts)
		}
		// 每次换新流都被拒：播放区按现有规则重试，几轮后进入“暂时无法播放”。
		f.applyUntil(t, 4, func() bool { return f.zone.Fault != nil })
		if f.zone.Fault.Kind != "transient" || f.zone.Stream != nil {
			t.Fatalf("连续推流被拒后的播放区 = 故障 %+v，流 %v", f.zone.Fault, streamSeq(f.zone))
		}
	})
	t.Run("通信失败", func(t *testing.T) {
		f := newRejectFixture(t)
		f.script.set("SetAVTransportURI", "http500")
		first := f.zone.Stream.Seq
		err := f.apply()
		var communication *communicationError
		if !errors.As(err, &communication) {
			t.Fatalf("只回 HTTP 500 应算通信失败：%v", err)
		}
		if f.seq != nil || f.zone.Stream.Seq != first {
			t.Fatalf("通信失败时记下了这条流或报了流中断：会话 seq %v，播放区流 %d", f.seq, f.zone.Stream.Seq)
		}
		f.script.set("SetAVTransportURI", "")
		if err := f.apply(); err != nil {
			t.Fatal(err)
		}
		if f.script.count("SetAVTransportURI") != 2 || f.state != "PLAYING" {
			t.Fatalf("下一轮没有重新推流：动作 %v，状态 %s", f.script.counts, f.state)
		}
	})
}

// 暂停被拒改发停止，继续播放时重新推流；停止同样被拒时会话也继续。
func TestUPnPOutputPauseRejectedStopsAndRepushes(t *testing.T) {
	for _, stopReply := range []string{"", "fault"} {
		t.Run("停止回复="+stopReply, func(t *testing.T) {
			f := newRejectFixture(t)
			if err := f.apply(); err != nil || f.state != "PLAYING" {
				t.Fatalf("起播：状态 %s，错误 %v", f.state, err)
			}
			f.script.set("Pause", "fault")
			f.script.set("Stop", stopReply)
			f.command(t, "pause")
			if err := f.apply(); err != nil {
				t.Fatalf("暂停被拒后会话出错：%v", err)
			}
			if f.script.count("Pause") != 1 || f.script.count("Stop") != 1 || f.state != "STOPPED" {
				t.Fatalf("暂停被拒后没有改发停止：动作 %v，状态 %s", f.script.counts, f.state)
			}
			f.script.set("Pause", "")
			f.script.set("Stop", "")
			f.command(t, "play")
			f.applyUntil(t, 3, func() bool { return f.state == "PLAYING" })
			if f.script.count("SetAVTransportURI") != 2 {
				t.Fatalf("继续播放时没有重新推流：动作 %v", f.script.counts)
			}
		})
	}
}

// 会话内停止被拒按已停处理：撤销预置后停止、跳过已撤销文件时都不出错。
func TestUPnPOutputStopRejectedTreatedAsStopped(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*rejectFixture) error
	}{
		{"跳过已撤销文件", func(f *rejectFixture) error {
			f.ended = false
			return f.skipRetired()
		}},
		{"撤销预置被拒后停止", func(f *rejectFixture) error {
			f.script.set("SetNextAVTransportURI", "fault")
			f.nextPath, f.nextSeq = "/upnp/streams/retired", f.zone.Stream.Seq+100
			return f.prepareNext()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRejectFixture(t)
			if err := f.apply(); err != nil || f.state != "PLAYING" {
				t.Fatalf("起播：状态 %s，错误 %v", f.state, err)
			}
			f.script.set("Stop", "fault")
			if err := tc.run(f); err != nil {
				t.Fatalf("停止被拒后会话出错：%v", err)
			}
			if f.script.count("Stop") != 1 || f.state != "STOPPED" {
				t.Fatalf("停止被拒后的会话：动作 %v，状态 %s", f.script.counts, f.state)
			}
		})
	}
}

// countURI 数地址在推流记录里出现了几次。
func countURI(uris []string, uri string) int {
	n := 0
	for _, u := range uris {
		if u == uri {
			n++
		}
	}
	return n
}

// startQueue 起播两首格式不同的歌，等播放区给出第二首的接续流；返回第一首的推流地址。
func startQueue(t *testing.T, f *rejectFixture) string {
	t.Helper()
	if err := f.apply(); err != nil || f.state != "PLAYING" {
		t.Fatalf("起播：状态 %s，错误 %v", f.state, err)
	}
	f.openNext(t)
	return f.script.pushedURIs()[0]
}

// 第一首放完、推第二首时被拒一次：不重推第一首，恢复后播第二首，播放区当前曲目也是第二首。
func TestUPnPOutputNextRejectedOnceDoesNotReplayFinished(t *testing.T) {
	for _, action := range []string{"SetAVTransportURI", "Play"} {
		t.Run(action+"被拒", func(t *testing.T) {
			f := newRejectQueueFixture(t, "upnp", 2)
			first := startQueue(t, f)
			f.script.set(action, "fault")
			if err := f.finishFirst(); err != nil {
				t.Fatalf("推第二首被拒后会话出错：%v", err)
			}
			f.script.set(action, "")
			f.retry = nil // 重推间隔已到
			if err := f.apply(); err != nil {
				t.Fatal(err)
			}
			uris := f.script.pushedURIs()
			if n := countURI(uris, first); n != 1 {
				t.Fatalf("第一首的地址推了 %d 次，推流记录 %v", n, uris)
			}
			if f.state != "PLAYING" || uris[len(uris)-1] == first || currentTrack(f.zone) != f.tracks[1] {
				t.Fatalf("恢复后没有播第二首：状态 %s，推流记录 %v，播放区当前曲目 %q", f.state, uris, currentTrack(f.zone))
			}
		})
	}
}

// 推第二首连续被拒：播放区停在暂时无法播放，整个过程没有再推第一首。
func TestUPnPOutputNextRejectedRepeatedlyStopsWithoutReplay(t *testing.T) {
	f := newRejectQueueFixture(t, "upnp", 2)
	first := startQueue(t, f)
	f.script.set("SetAVTransportURI", "fault")
	if err := f.finishFirst(); err != nil {
		t.Fatalf("推第二首被拒后会话出错：%v", err)
	}
	f.applyUntil(t, 4, func() bool { return f.zone.Fault != nil })
	if f.zone.Fault.Kind != "transient" || f.zone.Stream != nil {
		t.Fatalf("连续被拒后的播放区 = 故障 %+v，流 %v", f.zone.Fault, streamSeq(f.zone))
	}
	f.retry = nil
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if uris := f.script.pushedURIs(); countURI(uris, first) != 1 {
		t.Fatalf("连续被拒期间重推了第一首：推流记录 %v", uris)
	}
}

// 推流被拒后马上再来一轮播放区事件不再推流，重推间隔到了才推。
func TestUPnPOutputRejectedPushWaitsForRetry(t *testing.T) {
	f := newRejectFixture(t)
	f.script.set("SetAVTransportURI", "fault")
	if err := f.apply(); err != nil {
		t.Fatalf("推流被拒应报流中断而不是出错：%v", err)
	}
	f.script.set("SetAVTransportURI", "")
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if got := f.script.count("SetAVTransportURI"); got != 1 {
		t.Fatalf("被拒后没等重推间隔就推流：SetAVTransportURI %d 次", got)
	}
	f.retry = nil // 重推间隔已到
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if f.script.count("SetAVTransportURI") != 2 || f.state != "PLAYING" {
		t.Fatalf("重推间隔到了没有推流：动作 %v，状态 %s", f.script.counts, f.state)
	}
}

// 暂停后继续时 Play 被拒：立即重新推流，不等重推间隔。
func TestUPnPOutputResumePlayRejectedRepushesImmediately(t *testing.T) {
	f := newRejectFixture(t)
	if err := f.apply(); err != nil || f.state != "PLAYING" {
		t.Fatalf("起播：状态 %s，错误 %v", f.state, err)
	}
	f.command(t, "pause")
	if err := f.apply(); err != nil || f.state != "PAUSED_PLAYBACK" {
		t.Fatalf("暂停：状态 %s，错误 %v", f.state, err)
	}
	f.command(t, "play")
	f.script.set("Play", "fault")
	if err := f.apply(); err != nil {
		t.Fatalf("继续播放被拒后会话出错：%v", err)
	}
	f.script.set("Play", "")
	if err := f.apply(); err != nil {
		t.Fatal(err)
	}
	if f.script.count("SetAVTransportURI") != 2 || f.state != "PLAYING" {
		t.Fatalf("继续播放被拒后没有立即重新推流：动作 %v，状态 %s", f.script.counts, f.state)
	}
}

// startSonosQueue 在 Sonos 上起播两首，等第二首的文件写完；返回第一首的推流地址。
func startSonosQueue(t *testing.T, f *rejectFixture) string {
	t.Helper()
	f.waitFile(t, f.zone.Stream.Seq)
	first := startQueue(t, f)
	f.waitFile(t, f.zone.NextStream.Seq)
	return first
}

// Sonos 换曲被拒、等待重推期间轮询：设备上还留着被拒的地址，不当成别的控制端接管，会话继续；到点后播第二首。
func TestSonosOutputNextRejectedPollDuringRetryKeepsSession(t *testing.T) {
	f := newRejectQueueFixture(t, "sonos", 2)
	first := startSonosQueue(t, f)
	f.script.set("Play", "fault")
	if err := f.finishFirst(); err != nil {
		t.Fatalf("推第二首被拒后会话出错：%v", err)
	}
	rejected := f.script.pushedURIs()[1]
	if uri, _, err := f.Device.TrackPosition(f.ctx); err != nil || uri != rejected {
		t.Fatalf("设备上的地址 = %q，错误 %v；用例需要设备留着被拒的 %q", uri, err, rejected)
	}
	if err := f.step(true); err != nil {
		t.Fatalf("等待重推期间轮询出错：%v", err)
	}
	if f.external || f.zone.Intent != "play" {
		t.Fatalf("被拒的地址被当成别的控制端接管：接管 %t，播放区意图 %s", f.external, f.zone.Intent)
	}
	if uris := f.script.pushedURIs(); countURI(uris, first) != 1 || f.zone.NextStream == nil {
		t.Fatalf("等待重推期间重推了第一首或丢了下一条流：推流记录 %v，下一条流 %v", uris, f.zone.NextStream != nil)
	}
	f.script.set("Play", "")
	f.retry = nil // 重推间隔已到
	f.waitFile(t, f.zone.NextStream.Seq)
	if err := f.step(true); err != nil {
		t.Fatalf("重推间隔到后会话出错：%v", err)
	}
	uris := f.script.pushedURIs()
	if n := countURI(uris, first); n != 1 {
		t.Fatalf("第一首的地址推了 %d 次，推流记录 %v", n, uris)
	}
	if f.state != "PLAYING" || currentTrack(f.zone) != f.tracks[1] {
		t.Fatalf("恢复后没有播第二首：状态 %s，推流记录 %v，播放区当前曲目 %q", f.state, uris, currentTrack(f.zone))
	}
}

// Sonos 晋升没成功、退回第一首时位置也还原：随后释放输出，播放区停在第一首放完的位置，不回到第一首开头。
func TestSonosOutputPromotionFailedRestoresPosition(t *testing.T) {
	f := newRejectQueueFixture(t, "sonos", 2)
	first := startSonosQueue(t, f)
	// 第二首的文件推出前要重建（如刚改了设置）：设备接受了它的地址并开始播放，播放区却不能晋升它。
	revision := f.zone.Revision
	f.emit(t, f.zone.NextStream.Seq, zones.Event{Kind: "rebuild_needed"},
		func(z zones.Zone) bool { return z.Revision > revision })
	f.seconds, f.started = 1.5, time.Time{} // 最后一次轮询读到第一首播到 1.5 秒
	if err := f.finishFirst(); err != nil {
		t.Fatalf("晋升没成功后会话出错：%v", err)
	}
	if f.zone.Stream == nil || currentTrack(f.zone) != f.tracks[0] {
		t.Fatalf("用例需要晋升没成功：播放区流 %v，当前曲目 %q", streamSeq(f.zone), currentTrack(f.zone))
	}
	// 输出退出时按 RunSwitchable 的写法交回会话的流与位置。
	if err := f.service.ReleaseOutput(f.ctx, f.user, f.sessID, zones.ReleaseOutputInput{StreamSeq: f.seq, StreamSeconds: f.position()}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.service.Snapshot(f.ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	for _, z := range snapshot.Zones {
		if z.ZoneID != f.zoneID {
			continue
		}
		if currentTrack(z) != f.tracks[0] || z.Position.Seconds < 1.5 {
			t.Fatalf("释放后播放区 = 当前曲目 %q、位置 %.3f 秒，期望停在第一首 1.5 秒处", currentTrack(z), z.Position.Seconds)
		}
	}
	if uris := f.script.pushedURIs(); countURI(uris, first) != 1 {
		t.Fatalf("晋升没成功后重推了第一首：推流记录 %v", uris)
	}
}

// streamSeq 只取当前流的序号，失败信息不打印整条流。
func streamSeq(z zones.Zone) any {
	if z.Stream == nil {
		return nil
	}
	return z.Stream.Seq
}
