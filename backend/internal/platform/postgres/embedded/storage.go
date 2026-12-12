package embedded

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

var errDatabaseInUse = errors.New("数据库正被另一个 ROOMusic 进程使用。执行命令行操作前请先停止应用")

func checkStartupUser(dataRoot string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	for _, directory := range []string{config.DataDirectory(), dataRoot} {
		info, err := os.Stat(directory)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("无法检查数据目录：%w", err)
		}
		if info.Sys().(*syscall.Stat_t).Uid != 0 {
			return errors.New("数据目录不属于 root，请以应用用户运行 ROOMusic 命令")
		}
		break
	}
	return nil
}

func lockDataRoot(root string) (*os.File, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, fmt.Errorf("无法创建数据库根目录：%w", err)
	}
	lock, err := os.OpenFile(filepath.Join(root, "roomusic.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("无法打开数据库锁文件：%w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errDatabaseInUse
		}
		return nil, fmt.Errorf("无法锁定数据库目录：%w", err)
	}
	return lock, nil
}

func prepareDataDirectory(root, passwordFile string) (string, bool, error) {
	directory := filepath.Join(root, "roomusic")
	legacy := filepath.Join(root, "docker")
	_, err := os.Stat(directory)
	exists := err == nil
	if !exists && !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("无法检查数据库目录：%w", err)
	}
	var adopt bool
	if !exists {
		entries, err := os.ReadDir(legacy)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", false, fmt.Errorf("无法检查旧数据库目录：%w", err)
		}
		adopt = len(entries) != 0
	}
	if err := ensurePassword(passwordFile, exists || adopt); err != nil {
		return "", false, err
	}
	if adopt {
		if _, err := os.Lstat(filepath.Join(legacy, "postmaster.pid")); err == nil {
			return "", false, errors.New("数据库目录正被旧的 postgres 进程使用，或上次没有正常关闭。请先停止旧数据库，再启动 ROOMusic")
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", false, fmt.Errorf("无法检查旧数据库进程文件：%w", err)
		}
		if err := os.Rename(legacy, directory); err != nil {
			return "", false, fmt.Errorf("无法接管旧数据库目录：%w", err)
		}
	}
	return directory, !exists && !adopt, nil
}

func ensurePassword(path string, existing bool) error {
	info, err := os.Stat(path)
	if err == nil && info.Size() > 0 {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("无法检查数据库密码文件")
	}
	if existing {
		return errors.New("数据库已存在但缺少密码文件 secrets/postgres_password，请从备份恢复该文件")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return errors.New("无法生成数据库密码")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("无法创建数据库密码文件的上级目录")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".postgres_password-*")
	if err != nil {
		return errors.New("无法创建数据库密码文件")
	}
	defer os.Remove(file.Name())
	if _, err = file.WriteString(hex.EncodeToString(secret[:])); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return errors.New("无法写入数据库密码文件")
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return errors.New("无法保存数据库密码文件")
	}
	return nil
}
