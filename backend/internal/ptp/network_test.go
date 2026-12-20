package ptp

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// 网卡地址变化只增删组播成员，端口保持打开，不重开引擎；停止后两个端口都释放。
func TestPTPRunKeepsPortsOpenAfterLANAddressChange(t *testing.T) {
	links, err := lanLinks()
	if err != nil {
		t.Fatal(err)
	}
	var index int
	var initial netip.Addr
	for index, initial = range links {
		break
	}
	if !initial.IsValid() {
		t.Skip("测试需要局域网 IPv4 组播接口")
	}
	for _, port := range []int{319, 320} {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
		if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EACCES) {
			t.Skipf("无法绑定 PTP 测试端口 %d：%v", port, err)
		}
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
	}
	oldList, oldInterval := listLinks, linkScanInterval
	t.Cleanup(func() { listLinks, linkScanInterval = oldList, oldInterval })
	linkScanInterval = 100 * time.Millisecond
	var changed atomic.Bool
	listLinks = func() (map[int]netip.Addr, error) {
		if changed.Load() {
			// 同一网卡使用合成的新地址，实际组播仍通过其网卡索引加入。
			return map[int]netip.Addr{index: initial.Next()}, nil
		}
		return map[int]netip.Addr{index: initial}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	events := make(ptpTestEvents, 16)
	logger := slog.New(slog.NewJSONHandler(events, nil))
	done := make(chan struct{})
	go func() {
		defer close(done)
		new(Clock).run(ctx, 17, logger)
	}()
	defer func() { cancel(); <-done }()
	waitEvent := func(want string) {
		t.Helper()
		for {
			select {
			case record := <-events:
				var event struct {
					Name  string `json:"event"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal(record, &event); err != nil {
					t.Fatal(err)
				}
				switch event.Name {
				case want:
					return
				case "ptp.unavailable":
					t.Fatalf("等待 %s 时 PTP 端口不可用：%s", want, event.Error)
				}
			case <-done:
				t.Fatalf("等待 %s 时 PTP 时钟退出", want)
			case <-ctx.Done():
				t.Fatalf("没有收到 %s 事件", want)
			}
		}
	}
	waitEvent("ptp.ready")
	changed.Store(true)
	waitEvent("ptp.interfaces.changed")
	settle := time.After(5 * linkScanInterval)
	for waiting := true; waiting; {
		select {
		case record := <-events:
			var event struct {
				Name string `json:"event"`
			}
			if err := json.Unmarshal(record, &event); err != nil {
				t.Fatal(err)
			}
			if event.Name == "ptp.ready" || event.Name == "ptp.unavailable" {
				t.Fatalf("网卡变化后引擎重开或不可用：%s", record)
			}
		case <-done:
			t.Fatal("网卡变化后 PTP 时钟退出")
		case <-settle:
			waiting = false
		}
	}
	cancel()
	<-done
	for _, port := range []int{319, 320} {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
		if err != nil {
			t.Errorf("停止时钟后无法重新绑定端口 %d：%v", port, err)
			continue
		}
		conn.Close()
	}
}

type ptpTestEvents chan []byte

func (events ptpTestEvents) Write(p []byte) (int, error) {
	select {
	case events <- append([]byte(nil), p...):
	default:
	}
	return len(p), nil
}
