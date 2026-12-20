package ptp

import (
	"net/netip"
	"testing"
	"time"
)

// 测试用的网卡索引在本机不存在：加入组播会失败，退出组播的错误被忽略，不影响真实网卡。
const (
	keptIndex    = 9001
	droppedIndex = 9002
)

func TestPTPRelinkDropsOnlyPeersOnRemovedLinks(t *testing.T) {
	w := randomPortWire(t)
	kept := link{keptIndex, netip.MustParseAddr("192.168.77.10"), portID{7, 1}}
	dropped := link{droppedIndex, netip.MustParseAddr("10.77.0.10"), portID{7, 2}}
	w.links = map[int]link{keptIndex: kept, droppedIndex: dropped}
	w.interfaces = map[int]netip.Addr{keptIndex: kept.ip, droppedIndex: dropped.ip}
	keptPeer, droppedPeer := netip.MustParseAddr("192.168.77.20"), netip.MustParseAddr("10.77.0.20")
	synced := &peerClock{link: kept, expires: time.Now().Add(time.Hour), expectsMaster: true}
	synced.follower.reset(portID{42, 1})
	synced.follower.grandmaster = 42
	e := engine{wire: w, local: 7, peers: map[netip.Addr]*peerClock{
		keptPeer:    synced,
		droppedPeer: {link: dropped, expires: time.Now().Add(time.Hour)},
	}}

	if err := e.relink(map[int]netip.Addr{keptIndex: kept.ip}); err != nil {
		t.Fatalf("保留一块网卡时增删组播出错：%v", err)
	}
	if got := e.links[keptIndex]; got != kept || len(e.links) != 1 {
		t.Fatalf("网卡表 = %+v，期望只剩原样保留的 %+v", e.links, kept)
	}
	if e.peers[keptPeer] != synced || synced.follower.grandmaster != 42 || len(e.peers) != 1 {
		t.Fatalf("未变网卡上的对端或同步状态没有保留：%+v", e.peers)
	}

	// 同一网卡换了地址也算消失：它上面的对端作废；没有可用网卡时返回错误，由服务按原路径报告不可用。
	if err := e.relink(map[int]netip.Addr{keptIndex: kept.ip.Next()}); err == nil {
		t.Fatal("没有任何网卡能加入组播时应返回错误")
	}
	if len(e.peers) != 0 || len(e.links) != 0 {
		t.Fatalf("换地址后仍留着旧网卡或其对端：links=%+v peers=%+v", e.links, e.peers)
	}
}

func TestPTPRelinkJoinsNewLinkWithFreePortNumber(t *testing.T) {
	index, ip := multicastLANLink(t)
	w := randomPortWire(t)
	w.clock = 7
	kept := link{keptIndex, netip.MustParseAddr("192.168.77.10"), portID{7, 1}}
	w.links = map[int]link{keptIndex: kept}
	w.interfaces = map[int]netip.Addr{keptIndex: kept.ip}
	if err := w.relink(map[int]netip.Addr{keptIndex: kept.ip, index: ip}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.relink(map[int]netip.Addr{keptIndex: kept.ip}) })
	added, ok := w.links[index]
	if !ok || added.ip != ip || added.id != (portID{7, 2}) || w.links[keptIndex] != kept {
		t.Fatalf("新增网卡后网卡表 = %+v", w.links)
	}
}

func multicastLANLink(t *testing.T) (int, netip.Addr) {
	t.Helper()
	links, err := lanLinks()
	if err != nil {
		t.Fatal(err)
	}
	for index, ip := range links {
		return index, ip
	}
	t.Skip("测试需要局域网 IPv4 组播接口")
	return 0, netip.Addr{}
}
