package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

func TestAdminDiagnosticsOmitsLogDetail(t *testing.T) {
	fixture := newDiagnosticsFixture(t)
	logger := slog.New(diagnostics.NewHandler(slog.NewJSONHandler(io.Discard, nil), fixture.service.Logs))
	const warning = "合成诊断告警原文"
	const failure = "合成诊断错误原文"
	logger.WarnContext(t.Context(), "http request completed", "event", "test.detail.warning", "error", errors.New(warning))
	logger.ErrorContext(t.Context(), "http request completed", "event", "test.detail.error", "error", errors.New(failure))
	records := fixture.service.Logs.Recent(diagnostics.LogFilter{Detail: true})
	if len(records) != 2 || records[0].Detail["error"] != failure || records[1].Detail["error"] != warning {
		t.Fatalf("夹具未捕获两条带详情的日志：%+v", records)
	}

	response := fixture.serve(diagnosticsRequest(t, http.MethodGet, diagnosticsPath, adminSession, ""))
	if response.Code != http.StatusOK {
		t.Fatalf("管理员诊断接口返回 HTTP %d：%s", response.Code, response.Body)
	}
	var body struct {
		Logs        []map[string]json.RawMessage `json:"logs"`
		ProblemLogs []map[string]json.RawMessage `json:"problem_logs"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, list := range []struct {
		name string
		rows []map[string]json.RawMessage
	}{
		{"logs", body.Logs},
		{"problem_logs", body.ProblemLogs},
	} {
		t.Run(list.name, func(t *testing.T) {
			if len(list.rows) != 2 {
				t.Fatalf("返回 %d 条日志，期望 2 条", len(list.rows))
			}
			for i, level := range []string{`"ERROR"`, `"WARN"`} {
				if got := string(list.rows[i]["level"]); got != level {
					t.Errorf("第 %d 条日志的级别 = %s，期望 %s", i, got, level)
				}
				if raw, ok := list.rows[i]["detail"]; ok {
					t.Errorf("第 %d 条日志包含 detail 键：%s", i, raw)
				}
			}
		})
	}
}
