package devices

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"github.com/qlqq/roomusic/backend/internal/devices/lan"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

// lanListener 在本机局域网地址上监听：UPnP 设备地址不允许环回，写法同 app 包的 lanTestListener。
func lanListener(t *testing.T) net.Listener {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		if err == nil && lan.IsLANAddress(prefix.Addr()) {
			l, err := net.Listen("tcp4", net.JoinHostPort(prefix.Addr().String(), "0"))
			if err == nil {
				return l
			}
		}
	}
	t.Skip("测试需要本机局域网 IPv4 地址")
	return nil
}

const sonosFault = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>501</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>`

// rejectingRenderer 是一台合成渲染器，指定的动作回 SOAP Fault，并按动作计数。
type rejectingRenderer struct {
	device upnp.Device
	mu     sync.Mutex
	counts map[string]int
	reject map[string]bool
}

func newRejectingRenderer(t *testing.T, udn string) *rejectingRenderer {
	t.Helper()
	l := lanListener(t)
	r, err := fakerenderer.New(fakerenderer.Options{UDN: udn})
	if err != nil {
		l.Close()
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	f := &rejectingRenderer{counts: map[string]int{}, reject: map[string]bool{}}
	next := r.Handler()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, action, _ := strings.Cut(strings.Trim(req.Header.Get("SOAPACTION"), `"`), "#")
		f.mu.Lock()
		f.counts[action]++
		rejected := f.reject[action]
		f.mu.Unlock()
		if rejected {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, sonosFault)
			return
		}
		next.ServeHTTP(w, req)
	})}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { server.Close() })
	f.device, err = upnp.ManualDescription(t.Context(), "http://"+l.Addr().String()+"/description.xml")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *rejectingRenderer) count(action string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[action]
}

func (f *rejectingRenderer) setReject(action string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reject[action] = true
}

// Sonos 主房间或成员拒绝调音量：同步照常完成，同一个值不重发，换一个值照常发送。
func TestSonosVolumeRejectedKeepsSyncing(t *testing.T) {
	for _, rejected := range []string{"主房间", "成员"} {
		t.Run(rejected, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			leader := newRejectingRenderer(t, "uuid:RINCON_LEADER0001")
			member := newRejectingRenderer(t, "uuid:RINCON_MEMBER0001")
			target := map[string]*rejectingRenderer{"主房间": leader, "成员": member}[rejected]
			target.setReject("SetVolume")

			manager := &outputManager{logger: slog.New(slog.DiscardHandler), owners: map[string]*deviceOutput{}}
			leaderOutput := &deviceOutput{ctx: ctx, manager: manager, deviceID: "leader-device"}
			manager.owners["sonos:RINCON_MEMBER0001"] = &deviceOutput{ctx: ctx, manager: manager, leader: leaderOutput}
			registry := upnp.NewRegistry()
			registry.Remember(member.device)
			n := &nativeRooms{service: &Service{upnp: registry}, leader: leaderOutput,
				joined: map[string]bool{"RINCON_MEMBER0001": true}, volume: map[string]int{}}
			roster := []zones.GroupMember{
				{DeviceID: "leader-device", UDN: "sonos:RINCON_LEADER0001", Volume: 0.4},
				{DeviceID: "member-device", UDN: "sonos:RINCON_MEMBER0001", Volume: 0.3},
			}
			for range 2 {
				if err := n.syncVolumes(ctx, leader.device, roster, false); err != nil {
					t.Fatalf("%s拒绝调音量后同步出错：%v", rejected, err)
				}
			}
			if leader.count("SetVolume") != 1 || member.count("SetVolume") != 1 {
				t.Fatalf("两轮同步后 SetVolume：主房间 %d 次、成员 %d 次，期望各 1 次", leader.count("SetVolume"), member.count("SetVolume"))
			}
			roster[0].Volume, roster[1].Volume = 0.45, 0.35
			if err := n.syncVolumes(ctx, leader.device, roster, false); err != nil {
				t.Fatal(err)
			}
			if leader.count("SetVolume") != 2 || member.count("SetVolume") != 2 {
				t.Fatalf("换一个值后 SetVolume：主房间 %d 次、成员 %d 次，期望各 2 次", leader.count("SetVolume"), member.count("SetVolume"))
			}
		})
	}
}
