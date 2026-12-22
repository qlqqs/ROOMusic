package main

import (
	"io"
	"log"
	"log/slog"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

// 进程默认日志器换成应用日志器后，slog 默认日志器与标准库 log 的输出都进日志环（系统日志）。
func TestProcessLoggerCapturesDefaultAndStandardLog(t *testing.T) {
	previous, writer, flags, prefix := slog.Default(), log.Writer(), log.Flags(), log.Prefix()
	t.Cleanup(func() {
		// 换回原来的 slog 默认日志器不会改回标准库 log 的输出，要分别恢复。
		slog.SetDefault(previous)
		log.SetOutput(writer)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	})
	ring := diagnostics.NewLogRing()
	processLogger(ring, io.Discard)
	slog.Info("合成的 slog 默认日志")
	log.Print("合成的标准库日志")
	got := map[string]bool{}
	for _, record := range ring.Recent(diagnostics.LogFilter{Detail: true}) {
		got[record.Detail["msg"]] = true
	}
	for _, want := range []string{"合成的 slog 默认日志", "合成的标准库日志"} {
		if !got[want] {
			t.Errorf("日志环里没有 %q：%v", want, got)
		}
	}
}
