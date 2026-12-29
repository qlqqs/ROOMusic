package app

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const stewardReportsPath = "/api/v1/admin/steward/reports/"

type issueReportResource struct {
	ID               string
	ConversationID   string `json:"conversation_id"`
	Origin           string
	State            string
	Verdict          string
	Report           *reports.Body
	RecheckedAt      *time.Time `json:"rechecked_at"`
	ClosedAt         *time.Time `json:"closed_at"`
	OpenedOnGitHubAt *time.Time `json:"opened_on_github_at"`
}

type issueReportFixture struct {
	app      *integrationTestApplication
	admin    integrationTestUser
	service  *reports.Service
	registry *tool.Registry
	logger   *slog.Logger
}

func newIssueReportFixture(t *testing.T) *issueReportFixture {
	t.Helper()
	const origin = "https://report-instance.example.test:8443"
	logs := diagnostics.NewLogRing()
	logger := slog.New(diagnostics.NewHandler(slog.NewJSONHandler(io.Discard, nil), logs))
	app := newIntegrationTestApplicationWithLogger(t, logger, WithDiagnostics(logs, time.Now()), WithIndexRefreshGap(0))
	service := newIssueReports(app.database, config.Server{PublicURL: origin}, &diagnostics.Service{Logs: logs})
	registry := tool.NewRegistry()
	for _, definition := range service.Tools() {
		requireCurationOK(t, registry.Register(definition))
	}
	return &issueReportFixture{app, app.createUser(t, "admin"), service, registry, logger}
}

func (f *issueReportFixture) chat(t *testing.T, user integrationTestUser) string {
	t.Helper()
	conversation, err := runtime.NewStore(f.app.database).CreateConversation(t.Context(), user.id, "合成聊天", "", "assistant")
	requireCurationOK(t, err)
	return conversation.ID
}

func (f *issueReportFixture) reserve(t *testing.T, signature string) string {
	t.Helper()
	now := time.Now()
	conversation, err := f.service.Reserve(t.Context(), f.admin.id, "dev", signature, now.Add(-time.Hour), now.Add(time.Hour))
	requireCurationOK(t, err)
	if conversation == "" {
		t.Fatal("没有预留调查会话")
	}
	return conversation
}

func issueReportCaller(user integrationTestUser, role, source, conversation string) tool.Caller {
	return tool.Caller{User: identity.User{ID: user.id, Role: role}, Source: source, ConversationID: conversation}
}

func issueReportInput(verdict string) map[string]any {
	return map[string]any{"title": "合成扫描故障", "what_happened": "扫描未完成。", "verdict": verdict}
}

func (f *issueReportFixture) invoke(t *testing.T, caller tool.Caller, input map[string]any) (tool.Result, error) {
	t.Helper()
	raw, err := json.Marshal(input)
	requireCurationOK(t, err)
	return f.registry.Invoke(t.Context(), caller, "file_issue_report", raw)
}

func (f *issueReportFixture) file(t *testing.T, caller tool.Caller, input map[string]any) issueReportResource {
	t.Helper()
	result, err := f.invoke(t, caller, input)
	requireCurationOK(t, err)
	report := decodeIssueReport(t, result.Output)
	if report.ID == "" || report.ConversationID != caller.ConversationID || report.Report == nil {
		t.Fatalf("工具返回了不完整的报告：%s", result.Output)
	}
	return report
}

func decodeIssueReport(t *testing.T, raw []byte) issueReportResource {
	t.Helper()
	var report issueReportResource
	requireCurationOK(t, json.Unmarshal(raw, &report))
	return report
}

func (f *issueReportFixture) reportHTTP(t *testing.T, user integrationTestUser, method, suffix string) issueReportResource {
	t.Helper()
	response := f.app.request(t, method, stewardReportsPath+suffix, nil, &user, nil)
	requireStewardAPIStatus(t, response, http.StatusOK)
	return decodeIssueReport(t, response.Body.Bytes())
}

const (
	reportPrivateHost = "report-instance.example.test"
	reportPublicNames = "专辑 Musical 与 musicbrainz 合集，艺人盐风二重奏"
	reportFakePat     = "ghp_" + "SyntheticTokenForRedaction1234567890"
	reportFakeKeyBody = "synthetic-private-key-line"
	reportFakeURL     = "https://url-account:url-synthetic-secret@auth.example.test/source"
)

func issueReportSensitiveLines() []string {
	return []string{
		reportPublicNames,
		"普通路径 /srv/roomusic/synthetic.flac",
		"中文标点，/srv/synthetic/zh.flac",
		"命令引用 `/srv/synthetic/tick.flac`",
		"用户qlqq的账号为 music",
		"地址 " + reportPrivateHost,
		"邮箱 synthetic-reader@example.test",
		"password=report-synthetic-secret",
		reportFakePat,
		reportFakeURL,
		"-----BEGIN " + "OPENSSH PRIVATE KEY-----\n" + reportFakeKeyBody + "\n-----END OPENSSH PRIVATE KEY-----",
	}
}

func TestPostgreSQLStewardReportRedaction(t *testing.T) {
	f := newIssueReportFixture(t)
	member := f.app.createUser(t, "user")
	_, err := f.app.database.ExecContext(t.Context(), "UPDATE users SET username=CASE WHEN id=$1 THEN 'qlqq' ELSE 'music' END WHERE id IN ($1,$2)", f.admin.id, member.id)
	requireCurationOK(t, err)

	const request = "synthetic-report-scan"
	lines := issueReportSensitiveLines()
	logLines := append([]string{lines[0]}, lines[2:]...)
	for _, line := range logLines {
		f.logger.WarnContext(t.Context(), "合成扫描日志", "event", "report.test.scan", "error_code", "test_io",
			"module", "scanner", "request_id", request, "reason", line)
	}
	f.logger.WarnContext(t.Context(), "无关扫描日志", "event", "report.test.unrelated", "request_id", "unrelated", "reason", "无关诊断日志")

	title := strings.Join([]string{lines[0], lines[2], lines[4], lines[7], lines[8]}, "\n")
	duplicate := strings.Join([]string{lines[0], lines[3], lines[5], lines[6], lines[9]}, "\n")
	text := strings.Join(lines, "\n") + "\nls -ld /music"
	caller := issueReportCaller(f.admin, "admin", tool.SourceChat, f.chat(t, f.admin))
	input := map[string]any{
		"verdict": "bug", "title": title, "what_happened": text, "steps": text, "environment": text, "request_id": request,
		"duplicates": []reports.Issue{{Number: 42, Title: duplicate, State: "open", URL: "https://wrong.example.test/issues/42"}},
	}
	for _, verdict := range []string{"bug", "environment", "undetermined", "environment复查为bug"} {
		t.Run(verdict, func(t *testing.T) {
			delete(input, "report_id")
			delete(input, "fix")
			if verdict == "environment复查为bug" {
				input["verdict"] = "environment"
				previous := f.file(t, caller, input)
				if !strings.Contains(previous.Report.WhatHappened, "用户qlqq的") {
					t.Fatalf("复查前环境报告缺少账号原文：%q", previous.Report.WhatHappened)
				}
				input["report_id"] = previous.ID
				input["verdict"] = "bug"
			} else {
				input["verdict"] = verdict
			}
			if verdict == "environment" {
				input["fix"] = reports.Fix{
					Kind: "on_server", Steps: []string{"用户qlqq的命令", "password=report-synthetic-secret", reportFakeKeyBodyWithDelimiters()},
					Commands: []string{"ls -ld /music", reportFakeURL, reportFakePat},
				}
			}
			row := f.file(t, caller, input)
			persisted := f.reportHTTP(t, f.admin, http.MethodGet, row.ID)
			if !reflect.DeepEqual(row, persisted) {
				t.Fatalf("工具输出与数据库读取结果不一致：%+v / %+v", row, persisted)
			}
			if row.Verdict != input["verdict"] || len(row.Report.Duplicates) != 1 {
				t.Fatalf("报告结论或重复项有误：%+v", row.Report)
			}
			body := row.Report
			fields := []struct{ name, value, original string }{
				{"标题", body.Title, title},
				{"正文", body.WhatHappened, text},
				{"步骤", body.Steps, text},
				{"环境", body.Environment, text},
				{"重复 issue 标题", body.Duplicates[0].Title, duplicate},
				{"诊断栏", body.Diagnostics, strings.Join(logLines, "\n")},
			}
			credentials := []string{"report-synthetic-secret", reportFakePat, "url-synthetic-secret", "url-account", reportFakeKeyBody, "BEGIN OPENSSH PRIVATE KEY"}
			private := []string{"/srv/roomusic/synthetic.flac", "/srv/synthetic/zh.flac", "/srv/synthetic/tick.flac",
				"qlqq", "账号为 music", reportPrivateHost, "synthetic-reader@example.test", "ls -ld /music"}
			for _, field := range fields {
				for _, secret := range credentials {
					if strings.Contains(field.value, secret) {
						t.Errorf("%s泄露凭据标记 %q：%s", field.name, secret, field.value)
					}
				}
				if !strings.Contains(field.value, reportPublicNames) {
					t.Errorf("%s改写了专辑名、艺人名或短用户名同前缀的普通词：%s", field.name, field.value)
				}
				for _, marked := range private {
					want := row.Verdict != "bug" && strings.Contains(field.original, marked)
					if strings.Contains(field.value, marked) != want {
						t.Errorf("%s包含 %q 的期望为 %t：%s", field.name, marked, want, field.value)
					}
				}
			}
			if !strings.Contains(body.Diagnostics, "report.test.scan") || strings.Contains(body.Diagnostics, "无关诊断日志") {
				t.Errorf("诊断栏日志匹配错误：%s", body.Diagnostics)
			}
			if body.Duplicates[0].URL != "https://github.com/qlqqs/ROOMusic/issues/42" {
				t.Errorf("重复项链接未按项目仓库和编号生成：%s", body.Duplicates[0].URL)
			}
			if verdict == "environment" {
				fix := body.Fix
				if fix == nil || len(fix.Commands) != 3 || fix.Commands[0] != "ls -ld /music" || len(fix.Steps) != 3 || fix.Steps[0] != "用户qlqq的命令" {
					t.Fatalf("修复步骤或命令被改写：%+v", fix)
				}
				for _, value := range append(fix.Steps, fix.Commands...) {
					for _, secret := range credentials {
						if strings.Contains(value, secret) {
							t.Errorf("修复内容泄露凭据标记 %q：%s", secret, value)
						}
					}
				}
			}
			if verdict == "environment复查为bug" && (row.ID != input["report_id"] || row.RecheckedAt == nil) {
				t.Errorf("变更结论未复查原报告：%+v", row)
			}
		})
	}
}

func reportFakeKeyBodyWithDelimiters() string {
	return "-----BEGIN " + "OPENSSH PRIVATE KEY-----\n" + reportFakeKeyBody + "\n-----END OPENSSH PRIVATE KEY-----"
}

func TestPostgreSQLStewardReportValidation(t *testing.T) {
	f := newIssueReportFixture(t)
	chat := issueReportCaller(f.admin, "admin", tool.SourceChat, f.chat(t, f.admin))
	diagnosis := issueReportCaller(f.admin, "admin", tool.SourceDiagnosis, f.reserve(t, "validation"))
	previous := f.file(t, diagnosis, issueReportInput("environment"))
	member := f.app.createUser(t, "user")
	memberChat := issueReportCaller(member, "user", tool.SourceChat, f.chat(t, member))
	cases := []struct {
		name   string
		caller tool.Caller
		input  map[string]any
		code   tool.ErrorCode
	}{
		{"bug 附修复", chat, map[string]any{"verdict": "bug", "fix": reports.Fix{Kind: "on_server", Steps: []string{"检查挂载"}}}, tool.CodeInvalidInput},
		{"in_app 无 tools", chat, map[string]any{"fix": reports.Fix{Kind: "in_app", Changes: []string{"启用整理"}}}, tool.CodeInvalidInput},
		{"in_app 无 changes", chat, map[string]any{"fix": reports.Fix{Kind: "in_app", Tools: []string{"api_update_curation_settings"}}}, tool.CodeInvalidInput},
		{"in_app 附 steps", chat, map[string]any{"fix": reports.Fix{Kind: "in_app", Tools: []string{"api_update_curation_settings"}, Changes: []string{"启用整理"}, Steps: []string{"检查挂载"}}}, tool.CodeInvalidInput},
		{"on_server 无 steps", chat, map[string]any{"fix": reports.Fix{Kind: "on_server", Commands: []string{"ls -ld /music"}}}, tool.CodeInvalidInput},
		{"后台关闭", diagnosis, map[string]any{"report_id": previous.ID, "state": "closed"}, tool.CodeInvalidInput},
		{"跨会话复查", chat, map[string]any{"report_id": previous.ID}, tool.CodeInvalidInput},
		{"普通成员", memberChat, nil, tool.CodePermissionDenied},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := issueReportInput("environment")
			for key, value := range tc.input {
				input[key] = value
			}
			_, err := f.invoke(t, tc.caller, input)
			var problem *tool.Error
			if !errors.As(err, &problem) || problem.Code != tc.code {
				t.Fatalf("工具错误 = %v，期望 %s", err, tc.code)
			}
		})
	}
	persisted := f.reportHTTP(t, f.admin, http.MethodGet, previous.ID)
	if !reflect.DeepEqual(previous, persisted) || countRows(t, f.app, "SELECT count(*) FROM steward_reports") != 1 {
		t.Fatal("失败的工具调用改动了报告")
	}
}

func TestPostgreSQLStewardReportRecheck(t *testing.T) {
	f := newIssueReportFixture(t)
	conversation := f.reserve(t, "recheck")
	initial := f.file(t, issueReportCaller(f.admin, "admin", tool.SourceDiagnosis, conversation), issueReportInput("environment"))
	if initial.State != "ready" || initial.RecheckedAt != nil || initial.ClosedAt != nil {
		t.Fatalf("初始报告状态有误：%+v", initial)
	}

	interactive := issueReportCaller(f.admin, "admin", tool.SourceChat, conversation)
	input := issueReportInput("environment")
	input["report_id"] = initial.ID
	input["title"] = "复查时问题仍在"
	ready := f.file(t, interactive, input)
	if ready.ID != initial.ID || ready.State != "ready" || ready.RecheckedAt == nil || ready.ClosedAt != nil || ready.Report.Title != input["title"] {
		t.Fatalf("复查应更新原报告并保持 ready：%+v", ready)
	}
	input["state"] = "closed"
	input["title"] = "复查确认已解决"
	closed := f.file(t, interactive, input)
	if closed.ID != initial.ID || closed.State != "closed" || closed.ClosedAt == nil || closed.RecheckedAt == nil ||
		closed.RecheckedAt.Before(*ready.RecheckedAt) || !closed.RecheckedAt.Equal(*closed.ClosedAt) {
		t.Fatalf("复查关闭未同步记录两个时间：%+v", closed)
	}
	input["state"] = "ready"
	if _, err := f.invoke(t, interactive, input); err == nil {
		t.Error("已关闭的报告可以改回 ready")
	}
	if got := f.reportHTTP(t, f.admin, http.MethodGet, initial.ID); !reflect.DeepEqual(got, closed) {
		t.Errorf("拒绝重开后报告发生变化：%+v", got)
	}
}
