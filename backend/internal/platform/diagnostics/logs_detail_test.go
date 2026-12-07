package diagnostics

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"unicode/utf8"
)

func detailTestLogger() (*LogRing, *slog.Logger) {
	ring := NewLogRing()
	return ring, slog.New(NewHandler(slog.NewJSONHandler(io.Discard, nil), ring))
}

func latestDetailTestRecord(t *testing.T, ring *LogRing, filter LogFilter) LogRecord {
	t.Helper()
	filter.Limit = 1
	records := ring.Recent(filter)
	if len(records) != 1 {
		t.Fatalf("日志环返回 %d 条记录，期望 1 条", len(records))
	}
	return records[0]
}

func TestLogDetailCapture(t *testing.T) {
	const fixed = "http request completed"
	tests := []struct {
		name    string
		message string
		attrs   []any
		detail  map[string]string
		fields  map[string]any
	}{
		{
			name: "error类型和err键", message: fixed,
			attrs:  []any{"event", "test.capture", "error", errors.New("扫描写入失败"), "err", "扫描清理失败", "count", 2},
			detail: map[string]string{"error": "扫描写入失败", "err": "扫描清理失败"},
			fields: map[string]any{"event": "test.capture", "msg": fixed, "count": int64(2)},
		},
		{
			name: "字符串error和动态消息", message: "扫描第 17 个文件失败",
			attrs:  []any{"event", "test.capture", "error", "文件无法打开", "request_id", "test-request"},
			detail: map[string]string{"msg": "扫描第 17 个文件失败", "error": "文件无法打开"},
			fields: map[string]any{"event": "test.capture", "request_id": "test-request"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ring, logger := detailTestLogger()
			logger.WarnContext(t.Context(), tc.message, tc.attrs...)
			record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
			if !maps.Equal(record.Detail, tc.detail) {
				t.Errorf("Detail = %#v，期望 %#v", record.Detail, tc.detail)
			}
			if !maps.Equal(record.Fields, tc.fields) {
				t.Errorf("Fields = %#v，期望 %#v", record.Fields, tc.fields)
			}
		})
	}
}

func TestLogDetailRedactsCredentialsAndPreservesContext(t *testing.T) {
	ring, logger := detailTestLogger()
	const contextLine = "open /music/艺人/专辑/01.flac: permission denied for 用户musicreader"
	const redacted = "[redacted]"
	lines := []struct{ input, want string }{
		{contextLine, contextLine},
		{"连接参数 password=synthetic-db-password", redacted},
		{"postgres://synthetic-user:synthetic-pass@host.example.test/library", redacted},
		{"请求携带 Bearer xxx", redacted},
		{"GitHub: ghp_" + "SyntheticTokenForRedaction123456", "GitHub: " + redacted},
		{"GitHub: github_pat_" + "SyntheticTokenForRedaction123456", "GitHub: " + redacted},
		{"AWS: AKIA" + "0000000000000000", "AWS: " + redacted},
		{"Slack: xoxb-" + "synthetic-access-token", "Slack: " + redacted},
		{"-----BEGIN " + "OPENSSH PRIVATE KEY-----\nsynthetic-key-body\n-----END OPENSSH PRIVATE KEY-----", redacted},
		{"用户musicreader可以读取曲库目录", "用户musicreader可以读取曲库目录"},
	}
	var input, want []string
	for _, line := range lines {
		input = append(input, line.input)
		want = append(want, line.want)
	}
	logger.WarnContext(t.Context(), "http request completed", "error", errors.New(strings.Join(input, "\n")))
	record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	if got, expected := record.Detail["error"], strings.Join(want, "\n"); got != expected {
		t.Errorf("错误详情 = %q，期望 %q", got, expected)
	}
}

func TestLogDetailPreservesOrdinaryErrors(t *testing.T) {
	tests := []struct{ name, message string }{
		{"数据库锁等待", "pq: canceling statement due to lock timeout"},
		{"文件权限", "open /music/a/b.flac: permission denied"},
		{"上下文超时", "context deadline exceeded"},
		{"唯一约束", `ERROR: duplicate key value violates unique constraint "albums_pkey" (SQLSTATE 23505)`},
		{"连接拒绝", "dial tcp 10.0.0.1:5432: connect: connection refused"},
		{"域名查询", `Get "https://api.example.com/v1/models": dial tcp: lookup api.example.com: no such host`},
		{"中文扫描错误", "等待写锁超时（30s）：扫描收尾失败"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ring, logger := detailTestLogger()
			logger.WarnContext(t.Context(), "http request completed", "error", errors.New(tc.message))
			record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
			if got := record.Detail["error"]; got != tc.message {
				t.Errorf("错误详情 = %q，期望原文 %q", got, tc.message)
			}
		})
	}
}

func TestLogDetailTruncatesOnUTF8Boundary(t *testing.T) {
	ring, logger := detailTestLogger()
	const character = "音"
	const maxBytes = 2048
	const ellipsis = "…"
	logger.WarnContext(t.Context(), "http request completed", "error", strings.Repeat(character, 1000))
	record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	got := record.Detail["error"]
	if !utf8.ValidString(got) || !strings.HasSuffix(got, ellipsis) || len(got) > maxBytes {
		t.Fatalf("截断结果为 %d 字节，UTF-8 有效 = %t，带省略号 = %t", len(got), utf8.ValidString(got), strings.HasSuffix(got, ellipsis))
	}
	if want := strings.Repeat(character, (maxBytes-len(ellipsis))/len(character)) + ellipsis; got != want {
		t.Errorf("截断结果为 %d 字节，期望保留 %d 字节的前缀和省略号", len(got), len(want))
	}
}

func TestLogDetailSkipsValuesOverRecordBudget(t *testing.T) {
	ring, logger := detailTestLogger()
	message := strings.Repeat("m", 2048)
	errText := strings.Repeat("e", 2048)
	logger.WarnContext(t.Context(), message, "error", errText, "first", errText, "second", errText, "err", "超出总量")
	record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	total := 0
	for _, value := range record.Detail {
		total += len(value)
	}
	if total != 8192 || record.Detail["msg"] != message || record.Detail["error"] != errText {
		t.Errorf("详情使用 %d 字节，期望完整保留前四个 2048 字节的值", total)
	}
	if _, ok := record.Detail["err"]; ok {
		t.Error("Detail 包含超出总预算的 err 键")
	}
}

func TestLogDetailRecentRequiresOptInAndReturnsCopy(t *testing.T) {
	ring, logger := detailTestLogger()
	const original = "文件读取失败"
	logger.WarnContext(t.Context(), "http request completed", "error", original)

	record := latestDetailTestRecord(t, ring, LogFilter{})
	if record.Detail != nil {
		t.Errorf("默认查询带有 Detail：%#v", record.Detail)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	if _, ok := object["detail"]; ok {
		t.Errorf("默认查询的 JSON 含 detail 键：%s", raw)
	}

	detailed := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	if got := detailed.Detail["error"]; got != original {
		t.Fatalf("开启详情时 error = %q，期望 %q", got, original)
	}
	detailed.Detail["error"] = "已修改"
	detailed.Detail["err"] = "已添加"
	next := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	if !maps.Equal(next.Detail, map[string]string{"error": original}) {
		t.Errorf("下一次查询受上次返回值修改影响：%#v", next.Detail)
	}
}

func TestLogDetailErrorNotifications(t *testing.T) {
	ring, logger := detailTestLogger()
	const original = "文件写入失败"
	logger.ErrorContext(t.Context(), "http request completed", "error", errors.New(original))
	select {
	case record := <-ring.Errors():
		if record.Level != "ERROR" || record.Detail["error"] != original {
			t.Fatalf("ERROR 通道记录 = %+v，期望带原文 %q", record, original)
		}
		record.Detail["error"] = "已修改"
	default:
		t.Fatal("ERROR 未进入通道")
	}
	if got := latestDetailTestRecord(t, ring, LogFilter{Detail: true}).Detail["error"]; got != original {
		t.Errorf("通道记录的修改影响日志环，error = %q，期望 %q", got, original)
	}

	logger.ErrorContext(DuringDiagnosis(t.Context()), "http request completed", "error", "调查内部错误")
	logger.WarnContext(t.Context(), "http request completed", "error", "扫描告警")
	select {
	case record := <-ring.Errors():
		t.Errorf("ERROR 通道收到调查内部 ERROR 或 WARN：%+v", record)
	default:
	}
}

type detailTestPanicError struct{}

func (detailTestPanicError) Error() string { panic("合成 Error 方法异常") }

func TestLogDetailKeepsRecordWhenErrorPanics(t *testing.T) {
	ring, logger := detailTestLogger()
	logger.WarnContext(t.Context(), "http request completed", "event", "test.panic", "error", detailTestPanicError{}, "count", 2, "err", "另一条错误")
	record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	if !maps.Equal(record.Fields, map[string]any{"msg": "http request completed", "event": "test.panic", "count": int64(2)}) {
		t.Errorf("Error 方法 panic 后的 Fields = %#v", record.Fields)
	}
	if !maps.Equal(record.Detail, map[string]string{"err": "另一条错误"}) {
		t.Errorf("Error 方法 panic 后的 Detail = %#v，期望仅保留另一条错误", record.Detail)
	}
}

func TestLogDetailCapturesNamedGroups(t *testing.T) {
	ring, logger := detailTestLogger()
	logger.With("err", "顶层错误").WarnContext(t.Context(), "http request completed", slog.Group("g", slog.String("error", "组内错误")))
	record := latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	if !maps.Equal(record.Detail, map[string]string{"err": "顶层错误", "g.error": "组内错误"}) {
		t.Errorf("命名组日志的 Detail = %#v，期望保留顶层与命名组的错误", record.Detail)
	}

	logger.WithGroup("g").With("err", "组内绑定错误").WarnContext(t.Context(), "http request completed", "error", "组内错误")
	record = latestDetailTestRecord(t, ring, LogFilter{Detail: true})
	if !maps.Equal(record.Detail, map[string]string{"g.err": "组内绑定错误", "g.error": "组内错误"}) {
		t.Errorf("WithGroup 日志的 Detail = %#v，期望保留组内绑定与本条属性", record.Detail)
	}
}
