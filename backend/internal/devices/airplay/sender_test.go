package airplay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtsp"
	"github.com/qlqq/roomusic/backend/internal/devices/lan"
	"github.com/qlqq/roomusic/backend/internal/ptp"
)

type classicFixture struct {
	listener       net.Listener
	audio, control *net.UDPConn
	commands       chan string
	heartbeatCodes []int
	heartbeats     int
	hookMu         sync.Mutex
	beforeReply    func(string, []byte)
	// replyStatus 按请求决定回复的状态码，返回 0 时照常回复。
	replyStatus func(string, []byte) int
}

func newClassicFixture(t *testing.T, heartbeatCodes ...int) *classicFixture {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		if err != nil || !lan.IsLANAddress(prefix.Addr()) {
			continue
		}
		ap := netip.AddrPortFrom(prefix.Addr(), 0)
		listener, err := net.Listen("tcp4", ap.String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		openUDP := func() *net.UDPConn {
			c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(ap))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.Close() })
			return c
		}
		f := &classicFixture{listener: listener, audio: openUDP(), control: openUDP(), commands: make(chan string, 16), heartbeatCodes: heartbeatCodes}
		var worker sync.WaitGroup
		worker.Go(func() {
			for {
				c, err := listener.Accept()
				if err != nil {
					return
				}
				f.serve(c, t)
			}
		})
		t.Cleanup(func() { listener.Close(); worker.Wait() })
		return f
	}
	t.Skip("RAOP 发送需要本机局域网 IPv4 地址")
	return nil
}

func (f *classicFixture) onRequest(fn func(string, []byte)) {
	f.hookMu.Lock()
	defer f.hookMu.Unlock()
	f.beforeReply = fn
}

// rejectVolume 让接收端对调音量回 400，表示明确拒绝；曲目信息等其他请求照常。
func (f *classicFixture) rejectVolume() {
	f.hookMu.Lock()
	defer f.hookMu.Unlock()
	f.replyStatus = func(method string, body []byte) int {
		if method == "SET_PARAMETER" && strings.HasPrefix(string(body), "volume:") {
			return http.StatusBadRequest
		}
		return 0
	}
}

func (f *classicFixture) serve(conn net.Conn, t *testing.T) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := textproto.NewReader(bufio.NewReader(conn))
	setup := true
	for {
		line, err := r.ReadLine()
		if err != nil {
			// 发送端取消握手时会直接断开连接。
			if err != io.EOF && !errors.Is(err, syscall.ECONNRESET) {
				t.Error(err)
			}
			return
		}
		parts := strings.Fields(line)
		if len(parts) != 3 || parts[2] != "RTSP/1.0" {
			t.Errorf("无效 RTSP 请求 %q", line)
			return
		}
		h, err := r.ReadMIMEHeader()
		if err != nil {
			t.Error(err)
			return
		}
		extra := ""
		status := http.StatusOK
		var parameters []byte
		switch parts[0] {
		case "OPTIONS":
			if !setup && f.heartbeats < len(f.heartbeatCodes) {
				status = f.heartbeatCodes[f.heartbeats]
				f.heartbeats++
			}
			setup = false
			if status == 0 {
				// 故意不回复这一次心跳，接收端对后续请求仍可正常响应。
				continue
			}
		case "SET_PARAMETER":
			n, err := strconv.Atoi(h.Get("Content-Length"))
			if err != nil {
				t.Error(err)
				return
			}
			parameters = make([]byte, n)
			if _, err := io.ReadFull(r.R, parameters); err != nil {
				t.Error(err)
				return
			}
		case "SETRATEANCHORTIME":
			n, err := strconv.ParseInt(h.Get("Content-Length"), 10, 64)
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := io.CopyN(io.Discard, r.R, n); err != nil {
				t.Error(err)
				return
			}
			f.commands <- parts[0]
			continue
		case "ANNOUNCE":
			n, err := strconv.Atoi(h.Get("Content-Length"))
			if err != nil || n <= 0 || n > 4096 {
				t.Errorf("ANNOUNCE Content-Length = %q", h.Get("Content-Length"))
				return
			}
			body := make([]byte, n)
			if _, err := io.ReadFull(r.R, body); err != nil {
				t.Error(err)
				return
			}
			lines := strings.Split(string(body), "\r\n")
			if h.Get("Content-Type") != "application/sdp" ||
				!slices.Contains(lines, "m=audio 0 RTP/AVP 96") ||
				!slices.Contains(lines, "a=rtpmap:96 AppleLossless") ||
				!slices.Contains(lines, "a=fmtp:96 352 0 16 40 10 14 2 255 0 0 44100") {
				t.Errorf("RAOP SDP = %q", body)
			}
		case "SETUP":
			for _, field := range []string{"RTP/AVP/UDP;unicast;mode=record;", ";control_port=", ";timing_port="} {
				if !strings.Contains(h.Get("Transport"), field) {
					t.Errorf("SETUP Transport = %q", h.Get("Transport"))
				}
			}
			extra = fmt.Sprintf("Session: fixture;timeout=30\r\nTransport: RTP/AVP/UDP;server_port=%d;control_port=%d\r\n",
				f.audio.LocalAddr().(*net.UDPAddr).Port, f.control.LocalAddr().(*net.UDPAddr).Port)
		case "RECORD":
			if h.Get("Session") != "fixture" || h.Get("Range") != "npt=0-" || !strings.HasPrefix(h.Get("RTP-Info"), "seq=") {
				t.Errorf("RECORD 请求头 = %v", h)
			}
			extra = "Audio-Latency: 11025\r\n"
		}
		f.hookMu.Lock()
		hook, replyStatus := f.beforeReply, f.replyStatus
		f.hookMu.Unlock()
		if hook != nil {
			hook(parts[0], parameters)
		}
		if replyStatus != nil {
			if code := replyStatus(parts[0], parameters); code != 0 {
				status = code
			}
		}
		if _, err := fmt.Fprintf(conn, "RTSP/1.0 %d %s\r\nCSeq: %s\r\n%sContent-Length: 0\r\n\r\n", status, http.StatusText(status), h.Get("CSeq"), extra); err != nil {
			t.Error(err)
			return
		}
		f.commands <- parts[0]
		if parts[0] == "TEARDOWN" {
			return
		}
	}
}

func newHeartbeatTestSender(t *testing.T, codes ...int) (*Sender, *classicFixture) {
	t.Helper()
	f := newClassicFixture(t, codes...)
	device := Device{Info: Info{RAOPAddress: f.listener.Addr().String()}}
	cfg := SenderConfig{SampleRate: 44100, BitDepth: 16}
	media, err := openMedia(t.Context(), device, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// 手动触发心跳，避免后台计时器插入额外请求。
	s := &Sender{device: device, cfg: cfg, media: media, done: make(chan struct{}), wake: make(chan struct{}, 1)}
	t.Cleanup(func() { _ = s.Close() })
	for _, method := range []string{"OPTIONS", "ANNOUNCE", "SETUP", "RECORD"} {
		f.expect(t, method)
	}
	return s, f
}

func TestAirPlayHeartbeatConsecutiveFailures(t *testing.T) {
	const failure = http.StatusServiceUnavailable
	codes := []int{failure, failure, http.StatusOK, failure, failure, failure}
	s, f := newHeartbeatTestSender(t, codes...)
	for i := range codes {
		s.heartbeat()
		f.expect(t, "OPTIONS")
		select {
		case <-s.Done():
			if i != len(codes)-1 {
				t.Fatalf("第 %d 次心跳提前结束会话：%v", i+1, s.Err())
			}
			var status *rtsp.StatusError
			if !errors.As(s.Err(), &status) || status.Code != failure {
				t.Fatalf("会话结束错误 = %v，期望 RTSP %d", s.Err(), failure)
			}
		default:
			if i == len(codes)-1 {
				t.Fatal("连续第三次心跳失败后会话仍然存活")
			}
		}
	}
}

func TestAirPlayHeartbeatRecoversAfterTimeout(t *testing.T) {
	s, f := newHeartbeatTestSender(t, 0, http.StatusOK)
	s.heartbeat()
	select {
	case <-s.Done():
		t.Fatalf("一次心跳超时就结束了会话：%v", s.Err())
	default:
	}
	s.heartbeat()
	select {
	case method := <-f.commands:
		if method != "OPTIONS" {
			t.Fatalf("超时后收到 %s，期望 OPTIONS", method)
		}
	case <-time.After(time.Second):
		t.Fatal("一次心跳超时后，接收端没有收到下一次 OPTIONS")
	}
}

func (f *classicFixture) expect(t *testing.T, method string) {
	t.Helper()
	select {
	case got := <-f.commands:
		if got != method {
			t.Fatalf("收到 %s，期望 %s", got, method)
		}
	case <-time.After(time.Second):
		t.Fatalf("未收到 %s", method)
	}
}

func (f *classicFixture) packet(t *testing.T) []byte {
	t.Helper()
	f.audio.SetReadDeadline(time.Now().Add(time.Second))
	packet := make([]byte, 4096)
	n, _, err := f.audio.ReadFromUDP(packet)
	if err != nil {
		t.Fatal(err)
	}
	if n <= 12 {
		t.Fatalf("RTP 包过短，长度 %d", n)
	}
	return packet[:n]
}

func TestAirPlayClassicSenderPacingAndPauseTimeout(t *testing.T) {
	f := newClassicFixture(t)
	d := Device{Info: Info{RAOPAddress: f.listener.Addr().String()}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s, err := OpenSender(ctx, d, SenderConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, method := range []string{"OPTIONS", "ANNOUNCE", "SETUP", "RECORD"} {
		f.expect(t, method)
	}
	if s.Protocol() != "raop" || s.TimingProtocol() != "NTP" || s.media.transport.Latency() != 1250*time.Millisecond {
		t.Fatal("RAOP 默认协商格式、NTP 计时或输出延迟错误")
	}

	pcm1 := bytes.Repeat([]byte{1, 2, 3, 4}, 100)
	pcm2 := bytes.Repeat([]byte{5, 6, 7, 8}, rtp.FramesPerPacket-100)
	if err := s.WritePCM(ctx, pcm1); err != nil || s.FramesSent() != 0 {
		t.Fatalf("首段不足一包时发送了 PCM，错误 %v", err)
	}
	const packets = 12
	content := append(bytes.Clone(pcm2), bytes.Repeat([]byte{6, 7, 8, 9}, (packets-1)*rtp.FramesPerPacket)...)
	start := time.Now()
	if err := s.WritePCM(ctx, content); err != nil {
		t.Fatal(err)
	}
	wantFrames := uint64(packets * rtp.FramesPerPacket)
	if elapsed := time.Since(start); elapsed < 75*time.Millisecond || s.FramesSent() != wantFrames || s.PlayedFrames() != 0 {
		t.Fatalf("连续发送耗时 %s，已发送 %d 帧，已播放 %d 帧", elapsed, s.FramesSent(), s.PlayedFrames())
	}
	first := f.packet(t)
	want, _ := rtp.ALAC(append(bytes.Clone(pcm1), pcm2...), 16)
	if !bytes.Equal(first[12:], want) {
		t.Fatal("两段 PCM 未无缝拼入同一 ALAC 帧")
	}
	seq, stamp := binary.BigEndian.Uint16(first[2:]), binary.BigEndian.Uint32(first[4:])
	for i := 1; i < packets; i++ {
		p := f.packet(t)
		if binary.BigEndian.Uint16(p[2:]) != seq+uint16(i) || binary.BigEndian.Uint32(p[4:]) != stamp+uint32(i*rtp.FramesPerPacket) {
			t.Fatalf("第 %d 个包的序号或时间戳错误", i+1)
		}
	}
	if err := s.SetVolume(ctx, 0.35, false); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "SET_PARAMETER")
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	silence, _ := rtp.ALAC(make([]byte, rtp.FramesPerPacket*4), 16)
	if got := f.packet(t); !bytes.Equal(got[12:], silence) || s.FramesSent() != wantFrames {
		t.Fatal("暂停时仍推进内容计数或输出了非静音")
	}

	// 推进暂停计时，保留真实维护循环和 TEARDOWN，无需等待十分钟。
	s.mu.Lock()
	s.paused = time.Now().Add(-10 * time.Minute)
	s.signal()
	s.mu.Unlock()
	f.expect(t, "TEARDOWN")
	volume := make(chan string, 2)
	ack := make(chan struct{})
	release := sync.OnceFunc(func() { close(ack) })
	defer release()
	f.onRequest(func(method string, body []byte) {
		if method == "SET_PARAMETER" {
			volume <- string(body)
			<-ack
		}
	})
	resumed := make(chan error, 1)
	go func() { resumed <- s.Resume(ctx) }()
	for _, method := range []string{"OPTIONS", "ANNOUNCE", "SETUP", "RECORD"} {
		f.expect(t, method)
	}
	select {
	case v := <-volume:
		if v != "volume: -19.500000\r\n" {
			t.Fatalf("长暂停后的恢复音量 %q", v)
		}
	case err := <-resumed:
		t.Fatalf("音量初始化前已就绪：%v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-resumed:
		t.Fatalf("音量应答前已就绪：%v", err)
	default:
	}
	release()
	if err := <-resumed; err != nil {
		t.Fatal(err)
	}
	f.expect(t, "SET_PARAMETER")
	select {
	case <-volume:
		t.Fatal("重复恢复音量")
	default:
	}
	if err := s.WritePCM(ctx, append(bytes.Clone(pcm1), pcm2...)); err != nil {
		t.Fatal(err)
	}
	// 暂停计时切换前维护循环可能已经发送过一个旧会话的静音包。
	for {
		p := f.packet(t)
		if p[1]&0x80 != 0 {
			if !bytes.Equal(p[12:], want) {
				t.Fatal("续播首包的 ALAC 内容错误")
			}
			break
		}
	}
}

func TestAirPlaySendAtMatchesWritePCMAnchor(t *testing.T) {
	solo, soloReceiver := newHeartbeatTestSender(t)
	group, groupReceiver := newHeartbeatTestSender(t)
	pcm := make([]byte, rtp.FramesPerPacket*4)
	solo.pending = make([]byte, 0, len(pcm))
	var at time.Time
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		at = now.Add(50 * time.Millisecond)
		if err := group.SendAt(t.Context(), pcm, at, rtp.FramesPerPacket); err != nil {
			t.Fatal(err)
		}
		if !time.Now().Equal(now) {
			t.Fatal("SendAt 等待了发包时刻")
		}
		time.Sleep(at.Sub(now))
		if err := solo.WritePCM(t.Context(), pcm); err != nil {
			t.Fatal(err)
		}
		if len(group.flights) != 1 || len(solo.flights) != 1 || group.flights[0] != solo.flights[0] || group.next != solo.next {
			t.Fatal("播放头与下一包时刻不一致")
		}
	})
	for _, receiver := range []*classicFixture{soloReceiver, groupReceiver} {
		var syncPacket [20]byte
		receiver.control.SetReadDeadline(time.Now().Add(time.Second))
		n, _, err := receiver.control.ReadFromUDP(syncPacket[:])
		if err != nil || n != len(syncPacket) || syncPacket[0] != 0x90 || syncPacket[1] != 0xd4 {
			t.Fatalf("首个同步包 = %x，%v", syncPacket[:n], err)
		}
		stamp := binary.BigEndian.Uint32(syncPacket[16:])
		receiverLatency := stamp - binary.BigEndian.Uint32(syncPacket[4:]) + 11025
		want := uint64(at.Unix()+2208988800)<<32 | (uint64(at.Nanosecond())<<32)/1_000_000_000
		if receiverLatency != solo.GroupLatency() || binary.BigEndian.Uint64(syncPacket[8:16]) != want {
			t.Fatalf("同步包的时间或协商延迟错误：%x", syncPacket)
		}
		var audio [4096]byte
		receiver.audio.SetReadDeadline(time.Now().Add(time.Second))
		n, _, err = receiver.audio.ReadFromUDP(audio[:])
		if err != nil || n < 12 || binary.BigEndian.Uint32(audio[4:8]) != stamp {
			t.Fatalf("音频包未对应同步包 RTP 时间戳 %d：%v", stamp, err)
		}
	}
}

func TestAirPlaySendAtCancelBlockedRateAnchor(t *testing.T) {
	for _, tc := range []struct {
		name           string
		replay, member bool
	}{
		{"主设备首包", false, false}, {"主设备重发", true, false}, {"成员首包", false, true}, {"成员重发", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newHeartbeatTestSender(t)
			s.cfg.GroupMember = tc.member
			if !tc.member {
				s.BeginGroup()
			}
			pcm := make([]byte, rtp.FramesPerPacket*4)
			if tc.replay {
				if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err != nil {
					t.Fatal(err)
				}
				f.packet(t)
				if err := s.Flush(t.Context()); err != nil {
					t.Fatal(err)
				}
				f.expect(t, "FLUSH")
			}
			s.media.clock = &ptp.Clock{}
			s.media.transport.SetPTPClock(42, 0)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.SendAt(ctx, pcm, time.Now(), rtp.FramesPerPacket) }()
			f.expect(t, "SETRATEANCHORTIME")
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("取消发送得到 %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("取消后 RTSP 请求仍阻塞")
			}
		})
	}
}

func TestAirPlaySoloDrainPads24BitTail(t *testing.T) {
	// 直接建立本地 RTP 传输，使用与原生流相同的 48 kHz/24 位分包。
	f := newClassicFixture(t)
	addr := f.audio.LocalAddr().(*net.UDPAddr).AddrPort()
	transport, err := rtp.New(addr.Addr(), addr.Addr(), 48000, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(transport.Close)
	transport.Configure(addr.Port(), f.control.LocalAddr().(*net.UDPAddr).AddrPort().Port(), nil)
	transport.SetLatency(4800)
	const n = rtp.FramesPerPacket
	const stride = 6
	s := &Sender{cfg: SenderConfig{SampleRate: 48000, BitDepth: 24}, media: &mediaSession{transport: transport}, done: make(chan struct{}), pending: make([]byte, 0, n*stride), silence: make([]byte, n*stride)}
	pcm := make([]byte, (n+17)*stride)
	for i := range n + 17 {
		binary.LittleEndian.PutUint32(pcm[i*stride:], uint32(i+1))
	}
	start := time.Now()
	if err := s.WritePCM(t.Context(), pcm); err != nil {
		t.Fatal(err)
	}
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	tail := make([]byte, n*stride)
	copy(tail, pcm[n*stride:])
	for _, block := range [][]byte{pcm[:n*stride], tail} {
		payload, err := rtp.ALAC(block, 24)
		if err != nil {
			t.Fatal(err)
		}
		if packet := f.packet(t); !bytes.Equal(packet[12:], payload) {
			t.Fatal("48 kHz/24 位尾帧编号或补零与预期不符")
		}
	}
	if s.FramesSent() != n+17 || s.PlayedFrames() != n+17 || time.Since(start) < transport.Latency() {
		t.Fatalf("排空完成时已播/已发 %d/%d，耗时 %v", s.PlayedFrames(), s.FramesSent(), time.Since(start))
	}
}

func TestAirPlayGroupFlushIncludesPauseSilence(t *testing.T) {
	s, f := newHeartbeatTestSender(t)
	s.BeginGroup()
	s.SetLatency(4410)
	pcm := make([]byte, rtp.FramesPerPacket*4)
	at := time.Now()
	if err := s.SendAt(t.Context(), pcm, at, 0); err != nil {
		t.Fatal(err)
	}
	f.packet(t)
	if err := s.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	end := at.Add(100*time.Millisecond + s.frameDuration(rtp.FramesPerPacket))
	if time.Now().Before(end) {
		t.Fatal("暂停静音尚未播完就允许发送新首包")
	}
	s.silence = pcm
	go s.maintain()
	f.audio.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
	if _, _, err := f.audio.ReadFromUDP(make([]byte, 2048)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("FLUSH 后到共同首包前应保持空队列，读取错误 %v", err)
	}
	if err := s.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err != nil {
		t.Fatal(err)
	}
	if f.packet(t)[1]&0x80 == 0 {
		t.Fatal("共同首包缺少新的 RTP 标记")
	}
}

func TestAirPlayFlushPlayedWaitsForPresentationAndReply(t *testing.T) {
	s, f := newHeartbeatTestSender(t)
	s.BeginGroup()
	s.SetLatency(4410)
	pcm := make([]byte, rtp.FramesPerPacket*4)
	at := time.Now().Add(50 * time.Millisecond)
	if err := s.SendAt(t.Context(), pcm, at, 17); err != nil {
		t.Fatal(err)
	}
	end := at.Add(100*time.Millisecond + s.frameDuration(17))
	received := make(chan time.Time, 1)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	f.onRequest(func(method string, _ []byte) {
		if method == "FLUSH" {
			received <- time.Now()
			<-release
		}
	})
	done := make(chan error, 1)
	go func() { done <- s.FlushPlayed(t.Context()) }()
	select {
	case got := <-received:
		if got.Before(end) {
			t.Fatalf("FLUSH 早于最后 17 个内容帧的呈现终点 %v", end.Sub(got))
		}
	case <-time.After(time.Second):
		t.Fatal("未收到 FLUSH")
	}
	select {
	case err := <-done:
		t.Fatalf("应答前已完成 FLUSH：%v", err)
	case <-time.After(80 * time.Millisecond):
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := s.PlayedFrames(); got != 17 {
		t.Fatalf("FLUSH 后的内容播放头 %d", got)
	}
}

func TestAirPlayGroupClockRebuildRestoresLatestControls(t *testing.T) {
	s, f := newHeartbeatTestSender(t)
	s.BeginGroup()
	s.SetLatency(4410)
	pcm := bytes.Repeat([]byte{1, 2, 3, 4}, rtp.FramesPerPacket)
	at := time.Now()
	if err := s.SendAt(t.Context(), pcm, at, rtp.FramesPerPacket); err != nil {
		t.Fatal(err)
	}
	f.packet(t)
	if err := s.SetVolume(t.Context(), 0.3, false); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "SET_PARAMETER")
	setup := make(chan struct{})
	unblockSetup := make(chan struct{})
	release := sync.OnceFunc(func() { close(unblockSetup) })
	defer release()
	teardown := make(chan time.Time, 1)
	controls := make(chan string, 3)
	f.onRequest(func(method string, body []byte) {
		switch method {
		case "TEARDOWN":
			select {
			case teardown <- time.Now():
			default:
			}
		case "SETUP":
			close(setup)
			<-unblockSetup
		case "SET_PARAMETER":
			controls <- string(body)
		}
	})
	s.clockLost(s.media, errPTPUnavailable)
	result := s.RebuildGroupClock(t.Context(), <-s.GroupClockLoss())
	select {
	case <-setup:
	case <-time.After(time.Second):
		t.Fatal("未发起回退握手")
	}
	if got := <-teardown; got.Before(at.Add(100*time.Millisecond + s.frameDuration(rtp.FramesPerPacket))) {
		t.Fatal("旧会话在最后的内容帧出声之前被关闭")
	}
	if got := s.PlayedFrames(); got != rtp.FramesPerPacket {
		t.Fatalf("重建期间旧会话播放头 %d", got)
	}
	if err := s.SetVolume(t.Context(), 0.75, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMetadata(t.Context(), Metadata{Title: "合成回退曲"}); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("NTP 连接未交付")
	}
	if volume, title := <-controls, <-controls; volume != "volume: -7.500000\r\n" || !strings.Contains(title, "合成回退曲") {
		t.Fatalf("回退恢复了错误的音量或标题：%q %q", volume, title)
	}
	if s.TimingProtocol() != "NTP" || s.FallbackReason() == nil {
		t.Fatal("重建后的计时协议或原因错误")
	}
	if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err != nil {
		t.Fatal(err)
	}
	if got := s.FramesSent(); got != 2*rtp.FramesPerPacket {
		t.Fatalf("回退后内容位置 %d", got)
	}
}

// 长时间暂停后继续：重建会话时接收端拒绝调音量，照常继续播放。
func TestAirPlayResumeAfterLongPauseVolumeRejected(t *testing.T) {
	f := newClassicFixture(t)
	d := Device{Info: Info{RAOPAddress: f.listener.Addr().String()}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s, err := OpenSender(ctx, d, SenderConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, method := range []string{"OPTIONS", "ANNOUNCE", "SETUP", "RECORD"} {
		f.expect(t, method)
	}
	if err := s.SetVolume(ctx, 0.35, false); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "SET_PARAMETER")
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	// 推进暂停计时，由真实维护循环关闭会话，写法同 TestAirPlayClassicSenderPacingAndPauseTimeout。
	s.mu.Lock()
	s.paused = time.Now().Add(-10 * time.Minute)
	s.signal()
	s.mu.Unlock()
	f.expect(t, "TEARDOWN")

	f.rejectVolume()
	if err := s.Resume(ctx); err != nil {
		t.Fatalf("重建会话时音量被拒，继续播放失败：%v", err)
	}
	for _, method := range []string{"OPTIONS", "ANNOUNCE", "SETUP", "RECORD", "SET_PARAMETER"} {
		f.expect(t, method)
	}
	pcm := bytes.Repeat([]byte{1, 2, 3, 4}, rtp.FramesPerPacket)
	if err := s.WritePCM(ctx, pcm); err != nil {
		t.Fatalf("音量被拒后写入失败：%v", err)
	}
	want, _ := rtp.ALAC(pcm, 16)
	// 旧会话关闭前维护循环可能已经发出过静音包，续播首包带标记位。
	for {
		p := f.packet(t)
		if p[1]&0x80 != 0 {
			if !bytes.Equal(p[12:], want) {
				t.Fatal("续播首包的 ALAC 内容错误")
			}
			break
		}
	}
}
