package embedded

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

func databaseUser() (*syscall.Credential, error) {
	if os.Geteuid() != 0 {
		return nil, nil
	}
	account, err := user.Lookup("postgres")
	if err != nil {
		return nil, fmt.Errorf("无法查找 postgres 用户：%w", err)
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("无法读取 postgres 用户编号：%w", err)
	}
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("无法读取 postgres 用户组编号：%w", err)
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, nil
}

func privateDirectory(path string, credential *syscall.Credential) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	if err := os.Chmod(path, 0700); err != nil {
		return err
	}
	if credential != nil {
		return os.Chown(path, int(credential.Uid), int(credential.Gid))
	}
	return nil
}

type processLog struct {
	logger   *slog.Logger
	password string
	line     bytes.Buffer
}

func (output *processLog) Write(data []byte) (int, error) {
	size := len(data)
	for len(data) > 0 {
		line, rest, complete := bytes.Cut(data, []byte{'\n'})
		output.line.Write(line)
		if complete {
			output.flush()
		}
		data = rest
	}
	return size, nil
}

func (output *processLog) flush() {
	if output.line.Len() == 0 {
		return
	}
	line := strings.ReplaceAll(output.line.String(), output.password, "[redacted]")
	output.line.Reset()
	output.logger.Info("数据库进程输出", "event", "platform.embedded_db.output", "line", diagnostics.RedactLogDetail(line))
}

func initialize(ctx context.Context, settings config.EmbeddedPostgres, directory string, credential *syscall.Credential, output *processLog) error {
	if err := privateDirectory(directory, credential); err != nil {
		return fmt.Errorf("无法创建数据库目录：%w", err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("无法创建密码管道：%w", err)
	}
	defer reader.Close()
	defer writer.Close()
	if credential != nil {
		if err := reader.Chown(int(credential.Uid), int(credential.Gid)); err != nil {
			return fmt.Errorf("无法设置密码管道属主：%w", err)
		}
	}
	command := exec.CommandContext(ctx, filepath.Join(settings.BinDirectory, "initdb"), "-D", directory,
		"--username=roomusic", "--pwfile=/dev/stdin", "--auth=scram-sha-256", "--encoding=UTF8",
		"--locale-provider=builtin", "--builtin-locale=C.UTF-8", "--locale=C.UTF-8")
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGINT) }
	command.SysProcAttr = &syscall.SysProcAttr{Credential: credential, Setpgid: true}
	command.Stdin, command.Stdout, command.Stderr = reader, output, output
	if err := command.Start(); err != nil {
		return fmt.Errorf("无法启动 initdb：%w", err)
	}
	reader.Close()
	_, writeErr := writer.WriteString(output.password + "\n")
	writer.Close()
	err = command.Wait()
	output.flush()
	if err != nil {
		return fmt.Errorf("初始化数据库失败：%w", err)
	}
	if writeErr != nil {
		return errors.New("无法向 initdb 传入密码")
	}
	return nil
}

// maxLocksPerTransaction 决定共享锁表大小：槽位 = 本值 ×（max_connections 100 + 后台进程约 36 个份额），
// 约 27.8 万个。0125–0162 等旧迁移在同一事务里逐个发行取 advisory 锁，
// 从旧版本直接升级时需要“发行数 + 关系锁”个槽位，不够时报 53200，整次升级回滚；
// 2048 覆盖 20 万发行加关系锁，共享内存比 512 多约 80MB。
const maxLocksPerTransaction = "2048"

func postgresCommand(settings config.EmbeddedPostgres, directory string, credential *syscall.Credential, output *processLog) *exec.Cmd {
	command := exec.Command(filepath.Join(settings.BinDirectory, "postgres"), "-D", directory,
		"-c", "listen_addresses=", "-c", `unix_socket_directories="`+strings.ReplaceAll(settings.SocketDirectory, `"`, `""`)+`"`,
		"-c", "hba_file="+settings.HBAFile, "-c", "shared_buffers="+settings.SharedBuffers,
		"-c", "work_mem="+settings.WorkMem, "-c", "maintenance_work_mem="+settings.MaintenanceWorkMem,
		"-c", "max_wal_size="+settings.MaxWALSize, "-c", "max_locks_per_transaction="+maxLocksPerTransaction,
		"-c", "wal_compression=lz4", "-c", "default_toast_compression=lz4", "-c", "log_min_duration_statement=5s")
	command.SysProcAttr = &syscall.SysProcAttr{Credential: credential, Setpgid: true, Pdeathsig: syscall.SIGQUIT}
	command.Stdout, command.Stderr = output, output
	return command
}
