package ptp

import (
	"os"
	"os/exec"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRaiseBindCapabilityWithoutPermission(t *testing.T) {
	const child = "ROOMUSIC_TEST_PTP_NO_BIND_CAP_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRaiseBindCapabilityWithoutPermission$")
		cmd.Env = append(os.Environ(), child+"=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("子进程验证绑端口能力失败：%v\n%s", err, output)
		}
		return
	}

	// Linux 能力按线程保存。只在子进程的当前线程清除能力并调用被测函数。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		t.Fatal(err)
	}
	const bind = 1 << unix.CAP_NET_BIND_SERVICE
	if data[0].Permitted&bind != 0 {
		data[0].Permitted &^= bind
		data[0].Effective &^= bind
		if err := unix.Capset(&header, &data[0]); err != nil {
			t.Fatal(err)
		}
	}
	if err := raiseBindCapability(); err != nil {
		t.Fatalf("没有获授绑端口能力时返回了错误：%v", err)
	}
}
