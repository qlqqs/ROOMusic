package ptp

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// 只启用镜像与容器已授予的低端口权限。Go 可以在任意线程上打开 UDP 套接字。
func raiseBindCapability() error {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		return err
	}
	const bind = 1 << unix.CAP_NET_BIND_SERVICE
	if data[0].Permitted&bind == 0 {
		return nil
	}
	data[0].Effective |= bind
	_, _, errno := syscall.AllThreadsSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&data[0])), 0)
	if errno != 0 {
		return errno
	}
	return nil
}
