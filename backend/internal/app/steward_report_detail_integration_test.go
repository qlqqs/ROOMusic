package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardReportDiagnosticsOmitsLogDetail(t *testing.T) {
	f := newIssueReportFixture(t)
	const event = "report.test.detail"
	const requestID = "synthetic-error-detail-request"
	const warning = "synthetic-warning-detail-sentinel"
	const failure = "synthetic-error-detail-sentinel"
	f.logger.WarnContext(t.Context(), "http request completed", "event", event, "request_id", requestID, "reason", "warning-marker", "error", errors.New(warning))
	f.logger.ErrorContext(t.Context(), "http request completed", "event", event, "request_id", requestID, "reason", "error-marker", "error", errors.New(failure))
	records := f.service.Logs.Recent(diagnostics.LogFilter{MinLevel: slog.LevelWarn, Detail: true})
	if len(records) != 2 || records[0].Detail["error"] != failure || records[1].Detail["error"] != warning {
		t.Fatalf("夹具未捕获两条带详情的日志：%+v", records)
	}

	input := issueReportInput("bug")
	input["request_id"] = requestID
	filed := f.file(t, issueReportCaller(f.admin, "admin", tool.SourceChat, f.chat(t, f.admin)), input)
	row := f.reportHTTP(t, f.admin, http.MethodGet, filed.ID)
	if row.Report == nil {
		t.Fatal("接口读取的报告缺少正文")
	}
	for _, result := range []struct {
		name string
		body string
	}{
		{"工具返回", filed.Report.Diagnostics},
		{"接口读取", row.Report.Diagnostics},
	} {
		t.Run(result.name, func(t *testing.T) {
			for _, marker := range []string{event, "warning-marker", "error-marker"} {
				if !strings.Contains(result.body, marker) {
					t.Errorf("诊断栏缺少关联日志标记 %q：%s", marker, result.body)
				}
			}
			for _, private := range []string{warning, failure, `"detail":`} {
				if strings.Contains(result.body, private) {
					t.Errorf("诊断栏含日志详情 %q：%s", private, result.body)
				}
			}
		})
	}
}

func TestPostgreSQLStewardReportDiagnosisFirstMessageIncludesRedactedLogDetail(t *testing.T) {
	f := newDiagnosisScheduleFixture(t)
	f.configureModel(t)
	_, err := f.writer.SetSettings(t.Context(), f.admin.id, true)
	requireCurationOK(t, err)

	const event = "report.test.diagnosis-detail"
	const original = "open /music/艺人/专辑/01.flac: permission denied"
	const credential = "password=synthetic-diagnosis-password"
	f.logger.ErrorContext(t.Context(), "http request completed", "event", event, "module", "scanner", "error_code", "io",
		"error", errors.New(original+"\n"+credential))
	var record diagnostics.LogRecord
	select {
	case record = <-f.service.Logs.Errors():
	default:
		t.Fatal("诊断环没有旁路合成 ERROR")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	requireCurationOK(t, investigate(ctx, f.service, f.writer, f.api, record))
	f.requireActivity(t, 1)

	requests := f.modelRequests()
	if len(requests) == 0 {
		t.Fatal("后台调查没有发出模型请求")
	}
	for _, message := range requests[0].Messages {
		if message.Role != "user" {
			continue
		}
		var text string
		requireCurationOK(t, json.Unmarshal(message.Content, &text))
		if strings.Contains(text, "synthetic-diagnosis-password") {
			t.Errorf("首条用户消息中含凭据原值：%s", text)
		}
		_, raw, ok := strings.Cut(text, "\n")
		if !ok {
			t.Fatalf("首条用户消息缺少触发日志 JSON：%q", text)
		}
		var trigger diagnostics.LogRecord
		requireCurationOK(t, json.Unmarshal([]byte(raw), &trigger))
		if trigger.Fields["event"] != event || trigger.Detail["error"] != original+"\n[redacted]" {
			t.Errorf("首条用户消息的触发日志有误：%+v", trigger)
		}
		return
	}
	t.Fatal("后台调查的首个模型请求缺少用户消息")
}
