package ptp

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/ipv4"
)

// 网卡集合在运行中变化时引擎不退出、不发布空表：未变网卡上的对端一直在发布的快照里，
// 消失网卡上的对端随后移除。
func TestPTPServeKeepsPeersAcrossLinkChanges(t *testing.T) {
	keptLink := link{9001, netip.MustParseAddr("192.168.78.10"), portID{8, 1}}
	droppedLink := link{9002, netip.MustParseAddr("10.78.0.10"), portID{8, 2}}
	initial := map[int]netip.Addr{keptLink.index: keptLink.ip, droppedLink.index: droppedLink.ip}
	changed := map[int]netip.Addr{keptLink.index: keptLink.ip}
	oldList, oldInterval := listLinks, linkScanInterval
	t.Cleanup(func() { listLinks, linkScanInterval = oldList, oldInterval })
	var phase atomic.Bool
	listLinks = func() (map[int]netip.Addr, error) {
		if phase.Load() {
			return maps.Clone(changed), nil
		}
		return maps.Clone(initial), nil
	}
	linkScanInterval = 20 * time.Millisecond

	w := randomPortWire(t)
	w.links = map[int]link{keptLink.index: keptLink, droppedLink.index: droppedLink}
	w.interfaces = maps.Clone(initial)
	kept, dropped := netip.MustParseAddr("192.168.78.20"), netip.MustParseAddr("10.78.0.20")
	far := time.Now().Add(time.Hour)
	e := engine{wire: w, local: 8, peers: map[netip.Addr]*peerClock{
		kept: {link: keptLink, expires: far}, dropped: {link: droppedLink, expires: far},
	}}
	clock := new(Clock)
	events := make(ptpTestEvents, 64)
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan struct{})
	var serveErr error
	go func() {
		defer close(served)
		serveErr = e.serve(ctx, clock, slog.New(slog.NewJSONHandler(events, nil)))
	}()
	defer func() { cancel(); <-served }()

	published := func() map[netip.Addr]Status {
		clock.mu.RLock()
		defer clock.mu.RUnlock()
		return clock.peers
	}
	deadline := time.After(3 * time.Second)
	for {
		if peers := published(); len(peers) == 2 {
			break
		}
		select {
		case <-served:
			t.Fatalf("引擎在首次发布前退出：%v", serveErr)
		case <-deadline:
			t.Fatal("没有发布两台对端")
		case <-time.After(time.Millisecond):
		}
	}
	phase.Store(true)
	for {
		peers := published()
		if _, ok := peers[kept]; !ok {
			t.Fatalf("网卡变化期间发布的对端表缺少未变网卡上的对端：%v", peers)
		}
		if _, ok := peers[dropped]; !ok {
			break
		}
		select {
		case <-served:
			t.Fatalf("网卡变化后引擎退出：%v", serveErr)
		case <-deadline:
			t.Fatal("消失网卡上的对端没有移除")
		case <-time.After(time.Millisecond):
		}
	}
	// 再看几个扫描周期：集合不再变化，引擎继续运行，对端保留。
	settle := time.After(5 * linkScanInterval)
	for waiting := true; waiting; {
		select {
		case <-served:
			t.Fatalf("网卡稳定后引擎退出：%v", serveErr)
		case <-settle:
			waiting = false
		case <-time.After(time.Millisecond):
			if _, ok := published()[kept]; !ok {
				t.Fatal("网卡稳定后未变网卡上的对端丢失")
			}
		}
	}
	logged := false
	for len(events) > 0 {
		var event struct {
			Name string `json:"event"`
		}
		if err := json.Unmarshal(<-events, &event); err == nil && event.Name == "ptp.interfaces.changed" {
			logged = true
		}
	}
	if !logged {
		t.Fatal("网卡变化没有记录 ptp.interfaces.changed")
	}
}

// randomPortWire 在回环地址的随机端口上打开两个套接字，替代 319/320。
func randomPortWire(t *testing.T) *wire {
	t.Helper()
	open := func() *ipv4.PacketConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		p := ipv4.NewPacketConn(c)
		if err := p.SetControlMessage(ipv4.FlagInterface, true); err != nil {
			t.Fatal(err)
		}
		return p
	}
	w := &wire{links: make(map[int]link)}
	w.event, w.general = open(), open()
	t.Cleanup(w.close)
	return w
}
