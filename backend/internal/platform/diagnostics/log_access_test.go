package diagnostics

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"testing"
)

func TestLogDetailIncludesNonAllowlistedAttributes(t *testing.T) {
	ring, logger := detailTestLogger()
	logger = logger.With("source", "合成扫描器")
	logger.WarnContext(t.Context(), "http request completed",
		"track", "首曲", "attempt", 7, "ratio", 0.25, "resolved", true,
		"failure", errors.New("合成读取错误"), "authorization", "synthetic-auth",
		slog.Group("输入", slog.String("filename", "示例.flac"), slog.String("access_token", "synthetic-token")),
	)
	record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	want := map[string]string{
		"source": "合成扫描器", "resolved": "true", "track": "首曲", "attempt": "7",
		"ratio": "0.25", "failure": "合成读取错误", "authorization": "[redacted]",
		"输入.filename": "示例.flac", "输入.access_token": "[redacted]",
	}
	if !maps.Equal(record.Detail, want) {
		t.Errorf("详情为 %#v，期望 %#v", record.Detail, want)
	}
}

func TestLogDetailBoundsCombinedAttributes(t *testing.T) {
	ring, logger := detailTestLogger()
	const max = 8 << 10
	const size = 1 << 10
	attrs := make([]slog.Attr, 0, 9)
	for i := range 9 {
		attrs = append(attrs, slog.String(fmt.Sprintf("payload_%d", i), strings.Repeat("a", size)))
	}
	logger.LogAttrs(t.Context(), slog.LevelWarn, "http request completed", attrs...)
	record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	total := 0
	for _, value := range record.Detail {
		total += len(value)
	}
	if total != max || len(record.Detail) != 8 || record.Detail["payload_7"] != attrs[7].Value.String() {
		t.Errorf("详情保留 %d 项、%d 字节，期望前 8 项共 8192 字节", len(record.Detail), total)
	}
}
