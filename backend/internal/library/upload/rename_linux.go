package upload

import (
	"errors"
	"golang.org/x/sys/unix"
)

func renameNew(oldDir int, oldName string, newDir int, newName string) error {
	err := unix.Renameat2(oldDir, oldName, newDir, newName, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
		// 部分网络文件系统不支持带标志的 rename，硬链接同样不会覆盖后来出现的目标。
		return linkNew(oldDir, oldName, newDir, newName)
	}
	return err
}
