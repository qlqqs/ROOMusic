package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

const logFileName = "roomusic.log"
const maxLogFileSize = 20 << 20

type rollingLog struct {
	mu        sync.Mutex
	disabled  atomic.Bool
	directory string
	file      *os.File
	size      int64
	warnings  *slog.Logger
	failure   atomic.Pointer[fileFailure]
}

// EnableFileLog 把持久日志挂在共享环上，使此前派生的 logger 也能输出。
func (r *LogRing) EnableFileLog(ctx context.Context, dataDirectory string, warnings *slog.Logger) {
	if dataDirectory == "" {
		return
	}
	sink := &rollingLog{directory: filepath.Join(dataDirectory, "logs"), warnings: warnings}
	if !r.disk.CompareAndSwap(nil, sink) {
		return
	}
	context.AfterFunc(ctx, func() {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		sink.disabled.Store(true)
		if sink.file != nil {
			sink.file.Close()
		}
	})
}

type logOutput struct {
	stdout io.Writer
	ring   *LogRing
}

type fileFailure struct{ err error }

// Output 接收 JSON Handler 已编码的整行，避免再次求值或序列化业务属性。
func (r *LogRing) Output(stdout io.Writer) io.Writer {
	return logOutput{stdout: stdout, ring: r}
}

func (w logOutput) Write(line []byte) (int, error) {
	n, err := w.stdout.Write(line)
	if sink := w.ring.disk.Load(); sink != nil && !sink.disabled.Load() {
		sink.write(line)
	}
	return n, err
}

func (s *rollingLog) write(line []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.disabled.Load() {
		return
	}
	if err := s.appendLine(line); err != nil {
		s.disabled.Store(true)
		if s.file != nil {
			s.file.Close()
			s.file = nil
		}
		s.failure.Store(&fileFailure{err: err})
	}
}

func (s *rollingLog) appendLine(line []byte) error {
	line, err := redactJSONLine(line)
	if err != nil {
		return err
	}
	if len(line) > maxLogFileSize {
		return fmt.Errorf("日志行超过 %d 字节", maxLogFileSize)
	}
	if s.file == nil {
		if err := os.MkdirAll(s.directory, 0700); err != nil {
			return err
		}
		if err := s.open(); err != nil {
			return err
		}
	}
	if s.size+int64(len(line)) > maxLogFileSize {
		if err := s.rotate(); err != nil {
			return err
		}
	}
	n, err := s.file.Write(line)
	s.size += int64(n)
	if n != len(line) && err == nil {
		return io.ErrShortWrite
	}
	return err
}

func (s *rollingLog) open() error {
	file, err := os.OpenFile(filepath.Join(s.directory, logFileName), os.O_APPEND|os.O_CREATE|os.O_WRONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return errors.New("无法读取日志文件信息")
	}
	s.file, s.size = file, info.Size()
	return nil
}

func (s *rollingLog) rotate() error {
	if err := s.file.Close(); err != nil {
		return err
	}
	s.file = nil
	path := filepath.Join(s.directory, logFileName)
	if err := os.Rename(path+".1", path+".2"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(path, path+".1"); err != nil {
		return err
	}
	return s.open()
}
