package slimproto

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// freeSlimProtoPort 找一个 TCP 与 UDP 在测试用环回地址上都空闲的端口。
func freeSlimProtoPort(t *testing.T) uint16 {
	t.Helper()
	probe, err := net.ListenTCP("tcp4", &net.TCPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(probe.Addr().(*net.TCPAddr).Port)
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// occupyUDP 让另一个套接字先占住这张网卡地址的发现端口。
func occupyUDP(t *testing.T, address netip.Addr, port uint16) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(address, port)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) count(event string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), `"event":"`+event+`"`)
}

// 一张网卡绑不上时其他网卡照常应答；同一张持续失败只警告一次，绑上后再失败重新警告。
func TestSlimProtoDiscoveryKeepsHealthyLinkWhenOneFails(t *testing.T) {
	port := freeSlimProtoPort(t)
	good := link{index: 1, prefix: netip.MustParsePrefix("127.0.0.1/8")}
	bad := link{index: 2, prefix: netip.MustParsePrefix("127.0.0.3/8")}
	useSlimProtoPort(t, port, []link{good, bad})
	blocker := occupyUDP(t, bad.prefix.Addr(), port)
	logs := &syncBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	d := newDiscovery(ctx, "ROOMusic", slog.New(slog.NewJSONHandler(logs, nil)), &wg)
	t.Cleanup(func() { cancel(); d.close(); wg.Wait() })
	warnings := func(want int, when string) {
		t.Helper()
		if got := logs.count("slimproto.interface.failed"); got != want {
			t.Fatalf("%s：网卡失败警告 %d 条，期望 %d 条", when, got, want)
		}
	}

	if err := d.refresh(); err != nil {
		t.Fatalf("一张网卡绑不上时整体失败：%v", err)
	}
	warnings(1, "首次失败")
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if _, err := client.WriteToUDPAddrPort([]byte{'e'}, netip.AddrPortFrom(good.prefix.Addr(), port)); err != nil {
		t.Fatal(err)
	}
	select {
	case packet := <-d.packets:
		d.respond(packet)
	case <-time.After(2 * time.Second):
		t.Fatal("正常网卡没有收到发现请求")
	}
	if err := client.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var reply [8]byte
	if n, _, err := client.ReadFromUDPAddrPort(reply[:]); err != nil || n != 1 || reply[0] != 'E' {
		t.Fatalf("正常网卡的应答 = %x，错误 %v", reply[:n], err)
	}

	for range 3 {
		if err := d.refresh(); err != nil {
			t.Fatal(err)
		}
	}
	warnings(1, "持续失败")

	blocker.Close()
	if err := d.refresh(); err != nil {
		t.Fatal(err)
	}
	if d.sockets[bad] == nil {
		t.Fatal("端口释放后没有重新监听这张网卡")
	}
	warnings(1, "恢复后")

	// 套接字中断后地址又被占用：再次失败要重新警告。
	s := d.sockets[bad]
	s.failed.Store(true)
	s.conn.Close()
	occupyUDP(t, bad.prefix.Addr(), port)
	if err := d.refresh(); err != nil {
		t.Fatal(err)
	}
	warnings(2, "恢复后再失败")
}

// 一张网卡都绑不上时返回错误；端口被占用时注册表报告端口占用。
func TestSlimProtoDiscoveryAllLinksFail(t *testing.T) {
	port := freeSlimProtoPort(t)
	only := link{index: 2, prefix: netip.MustParsePrefix("127.0.0.3/8")}
	useSlimProtoPort(t, port, []link{only})
	occupyUDP(t, only.prefix.Addr(), port)

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	d := newDiscovery(ctx, "ROOMusic", slog.New(slog.DiscardHandler), &wg)
	err := d.refresh()
	cancel()
	d.close()
	wg.Wait()
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("全部网卡绑不上时的错误 = %v，期望端口占用", err)
	}

	r := NewRegistry("ROOMusic", slog.New(slog.DiscardHandler), nil)
	if err := r.Start(t.Context()); err != nil {
		t.Fatalf("端口占用时启动应等待重试而不是失败：%v", err)
	}
	t.Cleanup(r.Stop)
	if !r.PortInUse() {
		t.Fatal("发现端口被占用时 PortInUse 应为真")
	}
}

// 有局域网网卡时只绑上回环地址不算绑上，返回错误；只有回环网卡时绑上就照常，与原来相同。
func TestSlimProtoDiscoveryLoopbackOnlyCountsWithoutLAN(t *testing.T) {
	// 本机没有的私有地址：监听会失败，地址本身仍算局域网网卡。
	absent := netip.MustParseAddr("10.254.254.254")
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		if prefix, err := netip.ParsePrefix(addr.String()); err == nil && prefix.Addr() == absent {
			t.Skipf("本机恰好有地址 %s", absent)
		}
	}
	loopback := link{index: 1, prefix: netip.MustParsePrefix("127.0.0.1/8")}
	for _, tc := range []struct {
		name    string
		links   []link
		wantErr bool
	}{
		{"局域网网卡失败只绑上回环", []link{loopback, {index: 2, prefix: netip.PrefixFrom(absent, 24)}}, true},
		{"只有回环网卡", []link{loopback}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSlimProtoPort(t, freeSlimProtoPort(t), tc.links)
			ctx, cancel := context.WithCancel(t.Context())
			var wg sync.WaitGroup
			d := newDiscovery(ctx, "ROOMusic", slog.New(slog.DiscardHandler), &wg)
			t.Cleanup(func() { cancel(); d.close(); wg.Wait() })
			err := d.refresh()
			if d.sockets[loopback] == nil {
				t.Fatalf("回环地址没有绑上，用例前提不成立：%v", err)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("refresh 错误 = %v，期望返回错误 %t", err, tc.wantErr)
			}
		})
	}
}
