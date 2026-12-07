package diagnostics

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestLogRingReportErrorBypass(t *testing.T) {
	ring := NewLogRing()
	var output bytes.Buffer
	logger := slog.New(NewHandler(slog.NewJSONHandler(&output, nil), ring))

	logger.WarnContext(t.Context(), "合成告警", "event", "report.test.warning")
	select {
	case record := <-ring.Errors():
		t.Fatalf("WARN 进入 ERROR 通道：%+v", record)
	default:
	}

	logger.ErrorContext(t.Context(), "合成错误", "event", "report.test.error")
	select {
	case record := <-ring.Errors():
		if record.Level != "ERROR" || record.Fields["event"] != "report.test.error" {
			t.Fatalf("ERROR 通道收到了错误记录：%+v", record)
		}
	default:
		t.Fatal("ERROR 未进入通道")
	}

	logger.ErrorContext(DuringDiagnosis(t.Context()), "合成调查内部错误", "event", "report.test.diagnosis")
	select {
	case record := <-ring.Errors():
		t.Errorf("调查内部 ERROR 进入通道：%+v", record)
	default:
	}
	records := ring.Recent(LogFilter{Level: "ERROR"})
	if len(records) != 2 || records[0].Fields["event"] != "report.test.diagnosis" {
		t.Errorf("诊断环缺少调查内部 ERROR：%+v", records)
	}
	if !strings.Contains(output.String(), "合成调查内部错误") {
		t.Errorf("下游缺少调查内部 ERROR：%s", &output)
	}
}

func TestLogRingReportFullErrorBypassDoesNotBlock(t *testing.T) {
	ring := NewLogRing()
	logger := slog.New(NewHandler(slog.NewJSONHandler(io.Discard, nil), ring))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 40 {
			logger.ErrorContext(t.Context(), "合成错误", "event", "report.test.burst", "count", i)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("连续写入 40 条 ERROR 时阻塞，期间没有消费旁路通道")
	}
	if got := len(ring.Errors()); got != 32 {
		t.Errorf("ERROR 旁路保留了 %d 条，期望 32 条", got)
	}
	if got := len(ring.Recent(LogFilter{Level: "ERROR"})); got != 40 {
		t.Errorf("日志环保留了 %d 条 ERROR，期望 40 条", got)
	}
}
