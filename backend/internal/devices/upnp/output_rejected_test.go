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

// rejectStore 合成一个空播放区和一条目录摘要，写入只确认行数；写法同 devices 包的 handoffStore。
type rejectStore struct{ track string }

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
	values   []driver.Value
	consumed bool
}

func (r *rejectRows) Columns() []string { return make([]string, len(r.values)) }
func (r *rejectRows) Close() error      { return nil }
func (r *rejectRows) Next(dst []driver.Value) error {
	if r.values == nil || r.consumed {
		return io.EOF
	}
	copy(dst, r.values)
	r.consumed = true
	return nil
}
func (d *rejectStore) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(q, "WITH selected_tracks AS MATERIALIZED"):
		return &rejectRows{values: []driver.Value{
			d.track, "合成录音", "演奏者", true, 2.0, "file", "flac", 24, 48000, 2, nil,
			d.track, "合成发行", "合成发行", nil, nil, "演奏者", nil, nil, nil, nil, "[]", 1, 1, 0, nil, nil, nil, nil, "[]", "[]",
			d.track, "[]", nil,
		}}, nil
	case strings.Contains(q, "SELECT id FROM playback_zones"):
		return &rejectRows{values: []driver.Value{args[1].Value}}, nil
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
	script                         *actionScript
	user, deviceID, zoneID, sessID string
}

// newRejectFixture 用真实的 zones 服务认领托管 UPnP 输出并开始播放一条流；会话方法由用例直接调用。
func newRejectFixture(t *testing.T) *rejectFixture {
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
	track, user := uuid.New(), uuid.New()
	db := sql.OpenDB(&rejectStore{track})
	t.Cleanup(func() { db.Close() })
	service := zones.NewService(db, zones.Options{Renderer: zonestest.NewRenderer(zonestest.Options{})})
	t.Cleanup(service.Close)
	rate, bits := 48000, 24
	caps := zones.Capabilities{MaxChannels: 2, DSD: "none", Volume: "number",
		StreamFormats: []zones.StreamFormatCapability{{Codec: "flac", MIMEType: "audio/flac", Lossless: true, MaxSampleRate: &rate, MaxBitDepth: &bits}}}
	volume := 0.5
	managed := zones.ManagedDevice{Kind: "upnp", UDN: device.UDN, Name: "合成渲染器", MaxSampleRate: rate, Capabilities: caps, InitialVolume: &volume}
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
	output := &Output{
		Zones: service, Registry: NewRegistry(), UserID: user, DeviceID: speaker.DeviceID, ZoneID: speaker.ZoneID,
		SessionID: claim.SessionID, BaseURL: "http://192.168.10.9", Device: device, Logger: slog.New(slog.DiscardHandler),
	}
	return &rejectFixture{
		outputSession: &outputSession{Output: output, ctx: ctx, volume: -1, zone: played.Zone},
		service:       service, script: script, user: user, deviceID: speaker.DeviceID, zoneID: speaker.ZoneID, sessID: claim.SessionID,
	}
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

// streamSeq 只取当前流的序号，失败信息不打印整条流。
func streamSeq(z zones.Zone) any {
	if z.Stream == nil {
		return nil
	}
	return z.Stream.Seq
}
