package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

type diagnosisScheduleFixture struct {
	*issueReportFixture
	writer    *curation.Writer
	scheduler diagnosisScheduler

	mu       sync.Mutex
	requests []stewardAPIModelRequest
	endpoint string
}

func newDiagnosisScheduleFixture(t *testing.T) *diagnosisScheduleFixture {
	t.Helper()
	base := newIssueReportFixture(t)
	app := base.app
	store := runtime.NewStore(app.database)
	// 使用应用实际装配的 Supervisor 与诊断注册表，直接调用调度入口以同步等待处理完成。
	api := stewardapi.New(identity.NewGuardWithSameHost(app.database), store, newInstanceSecrets(app.dataDirectory), nil, base.logger).
		WithSupervisor(app.app.steward)
	f := &diagnosisScheduleFixture{
		issueReportFixture: base,
		writer:             curation.NewWriter(app.database, app.dataDirectory, base.logger),
	}

	f.scheduler = diagnosisScheduler{reports: base.service, writer: f.writer, conversations: store, background: api}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var request stewardAPIModelRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("读取模型请求失败：%v", err)
			http.Error(w, "invalid mock request", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.requests = append(f.requests, request)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"合成调查结束\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":13,\"completion_tokens\":7}}\n\ndata: [DONE]\n\n")
	}))
	f.endpoint = server.URL
	t.Cleanup(server.Close)
	return f
}

func (f *diagnosisScheduleFixture) configureModel(t *testing.T) {
	t.Helper()
	settings := map[string]string{
		"endpoint": f.endpoint, "protocol": "openai", "model": "synthetic-report-model",
		"search_source": "searxng", "searxng_url": f.endpoint,
	}
	requireStewardAPIStatus(t, f.app.request(t, http.MethodPut, stewardBase+"/settings", settings, &f.admin, nil), http.StatusOK)
}

func (f *diagnosisScheduleFixture) investigate(t *testing.T, event, conversation string) diagnostics.LogRecord {
	t.Helper()
	f.logger.ErrorContext(t.Context(), "合成扫描错误", "event", event, "module", "scanner", "error_code", "io", "conversation_id", conversation)
	var record diagnostics.LogRecord
	select {
	case record = <-f.service.Logs.Errors():
	default:
		t.Fatal("诊断环没有旁路合成 ERROR")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	requireCurationOK(t, f.scheduler.investigate(ctx, record))
	return record
}

func (f *diagnosisScheduleFixture) modelRequests() []stewardAPIModelRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *diagnosisScheduleFixture) requireActivity(t *testing.T, want int) {
	t.Helper()
	b3RequireCount(t, f.app, want, "SELECT count(*) FROM steward_reports WHERE origin='background'")
	b3RequireCount(t, f.app, want, "SELECT count(*) FROM steward_conversations WHERE kind='diagnosis'")
	if got := len(f.modelRequests()); got != want {
		t.Errorf("模型收到 %d 次请求，期望 %d 次", got, want)
	}
}

func TestPostgreSQLStewardReportScheduling(t *testing.T) {
	f := newDiagnosisScheduleFixture(t)
	f.configureModel(t)
	_, err := f.writer.SetSettings(t.Context(), f.admin.id, true)
	requireCurationOK(t, err)

	const first = "report.test.first"
	record := f.investigate(t, first, "")
	f.requireActivity(t, 1)
	var id string
	err = f.app.database.QueryRowContext(t.Context(), "SELECT id::text FROM steward_reports WHERE signature=$1",
		reports.Signature(record)).Scan(&id)
	requireCurationOK(t, err)
	incomplete := f.reportHTTP(t, f.admin, http.MethodGet, id)
	if incomplete.State != "ready" || incomplete.Verdict != "undetermined" || incomplete.Report == nil || incomplete.Report.Title != "调查未完成" {
		t.Fatalf("没有调用报告工具时应补齐未完成结论：%+v", incomplete)
	}

	f.investigate(t, first, "")
	f.requireActivity(t, 1)
	f.investigate(t, "report.test.inside-investigation", incomplete.ConversationID)
	f.requireActivity(t, 1)
	if got := f.reportHTTP(t, f.admin, http.MethodPost, id+"/close"); got.State != "closed" {
		t.Fatalf("报告未关闭：%+v", got)
	}
	f.investigate(t, first, "")
	f.requireActivity(t, 1)
	f.investigate(t, "report.test.second", "")
	f.investigate(t, "report.test.third", "")
	f.requireActivity(t, 3)
	f.investigate(t, "report.test.fourth", "")
	f.requireActivity(t, 3)

	requests := f.modelRequests()
	if len(requests) == 0 {
		t.Fatal("后台调查没有发出模型请求")
	}
	wantTools := []string{
		"api_get", "fetch_page", "file_issue_report", "get_runtime_environment", "get_runtime_snapshot",
		"get_scan_status", "get_system_status", "list_api_routes", "list_files", "list_recent_logs", "list_scans",
		"read_file", "search_files", "search_project_issues", "web_search",
	}
	// 夹具未配置诊断只读数据库连接。
	excludedTools := []string{"call_api", "api_request", "api_set_source_order", "query_database"}
	for _, req := range requests {
		names := make([]string, 0, len(req.Tools))
		for _, definition := range req.Tools {
			names = append(names, definition.Function.Name)
		}
		for _, name := range wantTools {
			if !slices.Contains(names, name) {
				t.Errorf("后台调查模型缺少工具 %s", name)
			}
		}
		for _, name := range excludedTools {
			if slices.Contains(names, name) {
				t.Errorf("后台调查模型包含应排除的工具 %s", name)
			}
		}
		if req.Model != "synthetic-report-model" {
			t.Errorf("后台调查使用模型 %q，期望开启者配置的模型", req.Model)
		}
	}
	usage, err := f.writer.TodayUsage(t.Context(), time.Now())
	requireCurationOK(t, err)
	if usage.InputTokens != 39 || usage.OutputTokens != 21 {
		t.Errorf("三次调查的整理用量 = %+v，期望输入 39、输出 21", usage)
	}
}

func TestPostgreSQLStewardReportSchedulingGuards(t *testing.T) {
	f := newDiagnosisScheduleFixture(t)

	t.Run("没配模型", func(t *testing.T) {
		_, err := f.writer.SetSettings(t.Context(), f.admin.id, true)
		requireCurationOK(t, err)
		f.investigate(t, "report.test.missing-model", "")
		f.requireActivity(t, 0)
	})
	f.configureModel(t)
	t.Run("自动整理关闭", func(t *testing.T) {
		_, err := f.writer.SetSettings(t.Context(), f.admin.id, false)
		requireCurationOK(t, err)
		f.investigate(t, "report.test.disabled", "")
		f.requireActivity(t, 0)
	})
	t.Run("自动整理暂停", func(t *testing.T) {
		_, err := f.writer.SetSettings(t.Context(), f.admin.id, true)
		requireCurationOK(t, err)
		_, err = f.writer.SetPaused(t.Context(), f.admin.id, true)
		requireCurationOK(t, err)
		f.investigate(t, "report.test.paused", "")
		f.requireActivity(t, 0)
	})
	t.Run("整理每日用量已用尽", func(t *testing.T) {
		paused := false
		limit := int64(20)
		_, err := f.writer.UpdateModelSettings(t.Context(), f.admin.id, nil, &paused,
			curation.ModelSettingsPatch{SetDailyTokenLimit: true, DailyTokenLimit: &limit})
		requireCurationOK(t, err)
		requireCurationOK(t, f.writer.AddModelUsage(t.Context(), time.Now(), 13, 7, 0, 0))
		f.investigate(t, "report.test.exhausted", "")
		f.requireActivity(t, 0)
	})
}

func TestPostgreSQLStewardReportRecovery(t *testing.T) {
	f := newIssueReportFixture(t)
	first := f.reserve(t, "restart-first")
	second := f.reserve(t, "restart-second")
	b3RequireCount(t, f.app, 2, "SELECT count(*) FROM steward_reports WHERE state='investigating'")

	f.app.shutdown()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	requireCurationOK(t, f.app.app.WaitForScanScheduler(ctx))
	requireCurationOK(t, f.app.app.WaitForScans(ctx))
	requireCurationOK(t, f.app.app.WaitForCurationProgram(ctx))
	requireCurationOK(t, f.app.app.WaitForCatalogMaintenance(ctx))

	lifecycle, stop := context.WithCancel(t.Context())
	restarted := New(lifecycle, config.Server{DataDirectory: f.app.dataDirectory}, f.app.database, testFrontend(), f.logger, func(opts *options) {
		opts.disableProgram = true
		opts.disableModel = true
		opts.pauseCatalogMaintenance = true
	})
	t.Cleanup(func() {
		stop()
		wait, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		requireCurationOK(t, restarted.WaitForScanScheduler(wait))
		requireCurationOK(t, restarted.WaitForScans(wait))
		requireCurationOK(t, restarted.WaitForCurationProgram(wait))
		requireCurationOK(t, restarted.WaitForCatalogMaintenance(wait))
	})
	f.app.handler = restarted.Handler()
	for _, conversation := range []string{first, second} {
		var id string
		err := f.app.database.QueryRowContext(t.Context(), "SELECT id::text FROM steward_reports WHERE conversation_id=$1", conversation).Scan(&id)
		requireCurationOK(t, err)
		finished := f.reportHTTP(t, f.admin, http.MethodGet, id)
		if finished.ConversationID != conversation || finished.State != "ready" || finished.Verdict != "undetermined" ||
			finished.Report == nil || finished.Report.Title != "调查未完成" {
			t.Errorf("重启未收尾调查 %s：%+v", conversation, finished)
		}
	}
}
