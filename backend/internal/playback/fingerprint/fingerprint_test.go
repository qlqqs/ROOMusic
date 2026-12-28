//go:build unix

package fingerprint

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// 子进程的退出方式决定错误种类：只有 SIGKILL 与文件内容无关，进程自己崩溃和普通失败都不算。
func TestFingerprintProcessFailures(t *testing.T) {
	const (
		endless = "while :; do echo synthetic; done"
		drain   = "while read -r line; do :; done"
		empty   = drain + "; echo 'ERROR: Empty fingerprint' >&2; exit 2"
	)
	for _, tc := range []struct {
		name, ffmpeg, fpcalc string
		check                func(error) bool
	}{
		{"解码器被系统杀掉", "kill -KILL $$", empty, func(err error) bool { return errors.Is(err, ErrKilled) }},
		{"指纹程序被系统杀掉", endless, "kill -KILL $$", func(err error) bool { return errors.Is(err, ErrKilled) }},
		{"解码器段错误", "kill -SEGV $$", empty, signaled(syscall.SIGSEGV)},
		{"解码器异常中止", "kill -ABRT $$", empty, signaled(syscall.SIGABRT)},
		{"指纹程序段错误", "exit 0", drain + "; kill -SEGV $$", signaled(syscall.SIGSEGV)},
		{"解码器普通失败", "echo 'invalid data' >&2; exit 1", empty, exited(1)},
		{"指纹程序普通失败", "exit 0", drain + "; exit 3", exited(3)},
		{"没有足够音频", "exit 0", empty, func(err error) bool { return errors.Is(err, ErrTooShort) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, err := fakeFingerprinter(t, tc.ffmpeg, tc.fpcalc).File(t.Context(), syntheticSource(t), nil, nil)
			if value != "" || !tc.check(err) {
				t.Fatalf("指纹 %q，错误 %v", value, err)
			}
		})
	}
	t.Run("正常", func(t *testing.T) {
		value, err := fakeFingerprinter(t, "exit 0", drain+`; echo '{"duration":12,"fingerprint":"AQAA"}'`).File(t.Context(), syntheticSource(t), nil, nil)
		if err != nil || value != "AQAA" {
			t.Fatalf("指纹 %q，错误 %v", value, err)
		}
	})
	t.Run("超时", func(t *testing.T) {
		// 超时也由 SIGKILL 结束子进程，不能算成被系统杀掉。
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		value, err := fakeFingerprinter(t, endless, drain).File(ctx, syntheticSource(t), nil, nil)
		if value != "" || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrKilled) {
			t.Fatalf("指纹 %q，错误 %v", value, err)
		}
	})
}

func signaled(want syscall.Signal) func(error) bool {
	return func(err error) bool {
		var exit *exec.ExitError
		if errors.Is(err, ErrKilled) || !errors.As(err, &exit) {
			return false
		}
		status, ok := exit.Sys().(syscall.WaitStatus)
		return ok && status.Signaled() && status.Signal() == want
	}
}

func exited(want int) func(error) bool {
	return func(err error) bool {
		var exit *exec.ExitError
		return !errors.Is(err, ErrKilled) && errors.As(err, &exit) && exit.ExitCode() == want
	}
}

func fakeFingerprinter(t *testing.T, ffmpeg, fpcalc string) *Fingerprinter {
	t.Helper()
	dir := t.TempDir()
	f := &Fingerprinter{Timeout: 60 * time.Second, ffmpeg: filepath.Join(dir, "ffmpeg"), fpcalc: filepath.Join(dir, "fpcalc")}
	for path, script := range map[string]string{f.ffmpeg: ffmpeg, f.fpcalc: fpcalc} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func syntheticSource(t *testing.T) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.flac")
	if err := os.WriteFile(path, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}
