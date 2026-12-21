package parser

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// OpenMediaFile 只读打开扫描要解析的音频或 CUE，并对句柄核对为普通文件。
// 以 O_NONBLOCK 打开，路径在 Stat 之后被换成 FIFO 也不会卡住扫描；
// 普通文件被他人持有租约（如 Samba 内核 oplock）时非阻塞打开立即返回 EWOULDBLOCK，
// 这时改为阻塞打开，等对方让出租约后照常读取，读取期间的变化由调用方的读后核对发现。
func OpenMediaFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		file, err = os.Open(path)
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fs.ErrInvalid
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
