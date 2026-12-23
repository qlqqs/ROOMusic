package devices

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/zones"
)

// enableHandoffVolumes 给夹具里的主设备和成员设一个音量：没有初始音量的托管设备只显示音量、不发送。
func enableHandoffVolumes(t *testing.T, f *handoffFixture) {
	t.Helper()
	service, user := f.manager.zones, f.actor.ID
	snapshot, err := service.Snapshot(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range snapshot.Devices {
		if _, err := service.SetVolume(t.Context(), user, d.DeviceID, 0.5, false); err != nil {
			t.Fatal(err)
		}
	}
	if snapshot, err = service.Snapshot(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	for _, z := range snapshot.Zones {
		if z.ZoneID == f.zoneID {
			f.zone = z
		}
	}
}

// airplayParameter 区分音量与曲目信息两种 SET_PARAMETER，并对指定的一种回给定状态码。
type airplayParameter struct {
	volumes, metadata atomic.Int32
	target            string
	status            int
}

func (a *airplayParameter) hook(req fallbackRequest) {
	if !strings.HasPrefix(req.line, "SET_PARAMETER ") {
		return
	}
	kind := "metadata"
	if bytes.HasPrefix(req.body, []byte("volume:")) {
		kind = "volume"
		a.volumes.Add(1)
	} else {
		a.metadata.Add(1)
	}
	if kind == a.target {
		*req.status = a.status
	}
}

// 主输出：调音量回 453 继续播放且同一个值不重发；454（会话丢失）、401（配对失效）仍结束；曲目信息回 400、403 放行。
func TestAirPlayOutputRejectedParameters(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		status       int
		ends         bool
	}{
		{"音量453", "volume", 453, false},
		{"音量454", "volume", 454, true},
		{"音量401", "volume", 401, true},
		{"曲目信息400", "metadata", 400, false},
		{"曲目信息403", "metadata", 403, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parameter := &airplayParameter{target: tc.target, status: tc.status}
			f := newHandoffFixture(t, false, parameter.hook)
			enableHandoffVolumes(t, f)
			err := f.applyState()
			if tc.ends {
				if err == nil {
					t.Fatalf("音量回 %d 后输出没有结束", tc.status)
				}
				return
			}
			if err != nil {
				t.Fatalf("回 %d 后输出结束：%v", tc.status, err)
			}
			if parameter.volumes.Load() != 1 || parameter.metadata.Load() == 0 {
				t.Fatalf("起播后音量请求 %d 次、曲目信息 %d 次", parameter.volumes.Load(), parameter.metadata.Load())
			}
			if tc.target != "volume" {
				return
			}
			if err := f.updateControls(); err != nil {
				t.Fatal(err)
			}
			if got := parameter.volumes.Load(); got != 1 {
				t.Fatalf("被拒的同一个音量重发了：%d 次", got)
			}
			if _, err := f.manager.zones.SetVolume(t.Context(), f.actor.ID, f.deviceID, 0.37, false); err != nil {
				t.Fatal(err)
			}
			if err := f.updateControls(); err != nil {
				t.Fatal(err)
			}
			if got := parameter.volumes.Load(); got != 2 {
				t.Fatalf("换一个音量后请求 %d 次，期望 2 次", got)
			}
		})
	}
}

// 组成员调音量回 453 仍留在组里；回 454 时这个成员结束（主输出照常）。
func TestAirPlayGroupMemberVolumeRejected(t *testing.T) {
	for _, tc := range []struct {
		status int
		closes int32
	}{{453, 0}, {454, 1}} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			member := &airplayParameter{target: "volume", status: tc.status}
			f := newHandoffFixture(t, true, nil, member.hook)
			enableHandoffVolumes(t, f)
			// 夹具借出的租约没有 cancel；成员断线时运行时会取消租约。
			borrow := f.borrow
			f.borrow = func(run context.Context, row zones.GroupMember) (*deviceOutput, error) {
				lease, err := borrow(run, row)
				if lease != nil && lease.cancel == nil {
					lease.cancel = func() {}
				}
				return lease, err
			}
			if err := f.applyState(); err != nil {
				t.Fatalf("成员音量回 %d 后主输出出错：%v", tc.status, err)
			}
			if member.volumes.Load() != 1 {
				t.Fatalf("成员音量请求 %d 次", member.volumes.Load())
			}
			if got := f.closes.Load(); got != tc.closes {
				t.Fatalf("成员音量回 %d 后关闭会话 %d 次，期望 %d 次", tc.status, got, tc.closes)
			}
		})
	}
}
