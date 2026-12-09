package ptp

import (
	"fmt"
	"net/netip"
	"syscall"
	"testing"
)

func TestPTPLocalStatusInterface(t *testing.T) {
	peer, unknown := netip.MustParseAddr("192.168.44.2"), netip.MustParseAddr("192.168.44.3")
	s := &Clock{}
	master := Status{Available: true, Role: "master", ClockID: 17, GrandmasterID: 17}
	follower := Status{Available: true, Role: "follower", ClockID: 17, GrandmasterID: 28, OffsetNS: -14590}
	s.publish(master, map[netip.Addr]Status{peer: follower})
	if got := s.Status(); got != master {
		t.Fatalf("本机时钟 = %+v", got)
	}
	if got, err := s.PeerStatus(peer); err != nil || got != follower {
		t.Fatalf("接收端时钟 = %+v，错误 %v", got, err)
	}
	if got, err := s.PeerStatus(unknown); err != nil || got.Available || got.Reason != "peer_unknown" || got.ClockID != 17 {
		t.Fatalf("未知对端时钟 = %+v，错误 %v", got, err)
	}
	for _, tc := range []struct {
		name string
		addr netip.Addr
	}{
		{"公网", netip.MustParseAddr("8.8.8.8")},
		{"回环", netip.MustParseAddr("127.0.0.1")},
		{"IPv6", netip.MustParseAddr("fd00::2")},
		{"无效地址", netip.Addr{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := s.PeerStatus(tc.addr); err == nil || got != (Status{}) {
				t.Fatalf("地址 %v 的状态 = %+v，错误 = %v，期望拒绝地址", tc.addr, got, err)
			}
		})
	}
	unavailable := Status{ClockID: 17, Reason: "port_in_use"}
	s.publish(unavailable, nil)
	if got := s.Status(); got.CanNegotiate() || got.Reason != "port_in_use" {
		t.Fatalf("端口占用时的 PTP 状态 = %+v", got)
	}
	for _, addr := range []netip.Addr{peer, unknown, netip.MustParseAddr("169.254.44.2")} {
		if got, err := s.PeerStatus(addr); err != nil || got != unavailable {
			t.Errorf("本机不可用时对端 %v 的状态 = %+v，错误 = %v，期望 %+v", addr, got, err, unavailable)
		}
	}
}

func TestUnavailableReason(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{syscall.EADDRINUSE, "port_in_use"},
		{syscall.EACCES, "permission_denied"},
		{syscall.ENETUNREACH, "network_unavailable"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			err := fmt.Errorf("绑定对时端口：%w", tc.err)
			if got := unavailableReason(err); got != tc.want {
				t.Errorf("unavailableReason(%v) = %q，期望 %q", err, got, tc.want)
			}
		})
	}
}
