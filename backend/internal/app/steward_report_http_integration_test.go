package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardReportInbox(t *testing.T) {
	f := newIssueReportFixture(t)
	bug := f.file(t, issueReportCaller(f.admin, "admin", tool.SourceDiagnosis, f.reserve(t, "inbox-bug")), issueReportInput("bug"))
	environment := f.file(t, issueReportCaller(f.admin, "admin", tool.SourceDiagnosis, f.reserve(t, "inbox-environment")), issueReportInput("environment"))
	f.reserve(t, "inbox-investigating")
	chat := f.file(t, issueReportCaller(f.admin, "admin", tool.SourceChat, f.chat(t, f.admin)), issueReportInput("bug"))
	if chat.Origin != "chat" {
		t.Fatalf("聊天报告来源 = %q", chat.Origin)
	}

	assertInbox := func(want ...string) {
		t.Helper()
		page, response := readInbox(t, f.app, &f.admin, "?category=report")
		var payload struct {
			Items []struct {
				Report issueReportResource
			}
		}
		requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &payload))
		if page.Pagination.Total != len(want) || len(payload.Items) != len(want) {
			t.Fatalf("收件箱期望 %v，响应 %s", want, response.Body)
		}
		keys := make([]string, len(want))
		for i, id := range want {
			keys[i] = "report:" + id
			report := payload.Items[i].Report
			if report.ID != id || report.Origin != "background" || report.State != "ready" {
				t.Errorf("收件箱包含错误的报告：%+v", report)
			}
		}
		requireInboxKeys(t, page, keys...)
	}
	assertInbox(environment.ID, bug.ID)

	requireAPIError(t, f.app.request(t, http.MethodPost, stewardReportsPath+environment.ID+"/opened", nil, &f.admin, nil), 404, "not_found")
	if got := f.reportHTTP(t, f.admin, http.MethodGet, environment.ID); got.OpenedOnGitHubAt != nil {
		t.Errorf("环境报告有 GitHub 打开时间：%+v", got)
	}

	opened := f.reportHTTP(t, f.admin, http.MethodPost, bug.ID+"/opened")
	openedAgain := f.reportHTTP(t, f.admin, http.MethodPost, bug.ID+"/opened")
	if opened.State != "ready" || opened.ClosedAt != nil || opened.OpenedOnGitHubAt == nil ||
		openedAgain.OpenedOnGitHubAt == nil || !openedAgain.OpenedOnGitHubAt.Equal(*opened.OpenedOnGitHubAt) {
		t.Fatalf("重复 opened 应保留首次时间和 ready 状态：%+v / %+v", opened, openedAgain)
	}
	assertInbox(environment.ID, bug.ID)

	closed := f.reportHTTP(t, f.admin, http.MethodPost, bug.ID+"/close")
	closedAgain := f.reportHTTP(t, f.admin, http.MethodPost, bug.ID+"/close")
	if closed.State != "closed" || closed.ClosedAt == nil || closedAgain.ClosedAt == nil ||
		!closedAgain.ClosedAt.Equal(*closed.ClosedAt) || closedAgain.RecheckedAt != nil {
		t.Fatalf("重复 close 应保留首次关闭时间：%+v / %+v", closed, closedAgain)
	}
	assertInbox(environment.ID)
}

func TestPostgreSQLStewardReportPermissionsAndContinuation(t *testing.T) {
	f := newIssueReportFixture(t)
	owner := newStewardAPIFixture(t, f.app, f.admin)
	other := f.app.createUser(t, "admin")
	collaborator := newStewardAPIFixture(t, f.app, other)
	member := f.app.createUser(t, "user")
	chat := owner.conversation(t, "assistant")
	owner.askTool(t, chat, "file_issue_report", issueReportInput("bug"))
	chatReport := decodeIssueReport(t, owner.call(t, chat, "file_issue_report").Output)
	if chatReport.ID == "" {
		t.Fatal("所属管理员未能在聊天中生成报告")
	}
	if got := f.reportHTTP(t, f.admin, http.MethodGet, chatReport.ID); got.Origin != "chat" || got.State != "ready" {
		t.Fatalf("所属管理员的聊天报告有误：%+v", got)
	}

	diagnosis := f.reserve(t, "shared")
	report := f.file(t, issueReportCaller(f.admin, "admin", tool.SourceDiagnosis, diagnosis), issueReportInput("environment"))
	f.reserve(t, "quota-second")
	f.reserve(t, "quota-third")
	reportPath := stewardReportsPath + report.ID
	chatReportPath := stewardReportsPath + chatReport.ID
	chatPath := stewardAPIConversations + "/" + chat
	diagnosisPath := stewardAPIConversations + "/" + diagnosis
	message := map[string]string{"text": "检查合成故障"}
	cases := []struct {
		name, method, path string
		user               integrationTestUser
		body               any
		status             int
	}{
		{"其他管理员读取聊天报告", http.MethodGet, chatReportPath, other, nil, 404},
		{"其他管理员关闭聊天报告", http.MethodPost, chatReportPath + "/close", other, nil, 404},
		{"其他管理员续聊普通会话", http.MethodPost, chatPath + "/messages", other, message, 404},
		{"成员读取聊天报告", http.MethodGet, chatReportPath, member, nil, 403},
		{"成员关闭聊天报告", http.MethodPost, chatReportPath + "/close", member, nil, 403},
		{"成员读取调查报告", http.MethodGet, reportPath, member, nil, 403},
		{"成员关闭调查报告", http.MethodPost, reportPath + "/close", member, nil, 403},
		{"成员读取调查会话", http.MethodGet, diagnosisPath, member, nil, 404},
		{"成员续聊调查会话", http.MethodPost, diagnosisPath + "/messages", member, message, 404},
		{"其他管理员读取调查会话", http.MethodGet, diagnosisPath, other, nil, 200},
		{"所属管理员读取调查会话", http.MethodGet, diagnosisPath, f.admin, nil, 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireStewardAPIStatus(t, f.app.request(t, tc.method, tc.path, tc.body, &tc.user, nil), tc.status)
		})
	}
	if got := f.reportHTTP(t, other, http.MethodGet, report.ID); got.State != "ready" || got.ConversationID != diagnosis {
		t.Fatalf("共享调查报告有误：%+v", got)
	}
	if got := f.reportHTTP(t, f.admin, http.MethodPost, chatReport.ID+"/close"); got.State != "closed" {
		t.Errorf("所属管理员无法关闭聊天报告：%+v", got)
	}

	const followup = "我已处理合成挂载故障，请复查"
	input := issueReportInput("environment")
	input["report_id"] = report.ID
	input["title"] = "复查时挂载故障仍在"
	end := collaborator.askSteps(t, diagnosis, followup, stewardAPIStep{"file_issue_report", input})
	stewardAPIEvent(t, end, func(event runtime.Event) bool {
		return event.End != nil && event.End.Reason == runtime.EndCompleted
	})
	if got := f.reportHTTP(t, other, http.MethodGet, report.ID); got.Report == nil || got.Report.Title != input["title"] || got.RecheckedAt == nil || got.State != "ready" {
		t.Errorf("其他管理员的调查续聊没有复查原报告：%+v", got)
	}

	systemPrompt := func(wire []json.RawMessage) string {
		t.Helper()
		if len(wire) == 0 {
			t.Fatal("模型未收到请求")
		}
		var request stewardAPIModelRequest
		requireCurationOK(t, json.Unmarshal(wire[0], &request))
		for _, message := range request.Messages {
			if message.Role == "system" {
				var text string
				requireCurationOK(t, json.Unmarshal(message.Content, &text))
				return text
			}
		}
		t.Fatal("模型请求缺少 system 消息")
		return ""
	}
	suffix := strings.TrimSpace(diagnosisPrompt)
	if suffix == "" {
		t.Fatal("调查提示词为空")
	}
	if got := strings.TrimSpace(systemPrompt(collaborator.modelRequests())); !strings.HasSuffix(got, suffix) {
		t.Error("调查续聊的 system 消息缺少 diagnosis-prompt 后缀")
	}
	if strings.Contains(systemPrompt(owner.modelRequests()), suffix) {
		t.Error("普通对话带上了调查提示词")
	}

	detail, err := owner.store.GetConversation(t.Context(), f.admin.id, diagnosis)
	requireCurationOK(t, err)
	found := false
	for _, message := range detail.Messages {
		if message.Role != "user" {
			continue
		}
		var content struct {
			ActorID string `json:"actor_id"`
		}
		requireCurationOK(t, json.Unmarshal(message.Content, &content))
		if strings.Contains(string(message.Content), followup) {
			found = true
			if content.ActorID != other.id {
				t.Errorf("调查续聊消息 actor_id = %q，期望 %q", content.ActorID, other.id)
			}
		}
	}
	if !found {
		t.Error("调查续聊的用户消息没有保存")
	}
	if got := countRows(t, f.app, "SELECT count(*) FROM steward_reports WHERE origin='background'"); got != 3 {
		t.Errorf("续聊后后台报告有 %d 份，期望仍是 3 份", got)
	}
	if got := countRows(t, f.app, "SELECT count(*) FROM steward_conversations WHERE kind='diagnosis'"); got != 3 {
		t.Errorf("续聊后调查会话有 %d 个，期望仍是 3 个", got)
	}
	writer := curation.NewWriter(f.app.database, f.app.dataDirectory, nil)
	usage, err := writer.TodayUsage(t.Context(), time.Now())
	requireCurationOK(t, err)
	if usage.InputTokens != 0 || usage.OutputTokens != 0 {
		t.Errorf("互动续聊计入了整理每日用量：%+v", usage)
	}
	if got := f.reportHTTP(t, other, http.MethodPost, report.ID+"/close"); got.State != "closed" || got.ClosedAt == nil {
		t.Errorf("其他管理员无法关闭调查报告：%+v", got)
	}
}
