package upstreammock

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardReportSearch(t *testing.T) {
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "report_search_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	var admin string
	err = db.QueryRowContext(t.Context(), "INSERT INTO users(id,username,password_hash,role) VALUES(gen_random_uuid(),'testscanadmin','synthetic','admin') RETURNING id::text").Scan(&admin)
	if err != nil {
		t.Fatal(err)
	}

	mock, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	localIssue := buildinfo.ProjectURL + "/issues/42"
	// 搜索响应由测试注册在 upstreammock，继续走它的请求记录和服务故障情景。
	mock.route("GET /github/search/issues", func(_ *http.Request, _ bool) response {
		return ok(object{"items": []object{
			{"number": 42, "title": "已知合成扫描故障", "state": "open", "html_url": localIssue},
			{"number": 43, "title": "外部网址", "state": "open", "html_url": "https://external.example.test/issues/43"},
			{"number": 44, "title": "同站其他项目", "state": "open", "html_url": "https://github.com/other/project/issues/44"},
			{"number": 45, "title": "拉取请求", "state": "open", "html_url": buildinfo.ProjectURL + "/pull/45"},
			{"number": 46, "title": "编号不同", "state": "open", "html_url": localIssue},
		}})
	})
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)
	service := reports.Service{
		DB: db, GitHubBase: server.URL + "/github",
		Egress: sources.NewMockHost(server.URL).EgressOptions(egress.Options{Timeout: 5 * time.Second}),
	}
	registry := tool.NewRegistry()
	for _, definition := range service.Tools() {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	caller := tool.Caller{User: identity.User{ID: admin, Role: "admin"}, Source: tool.SourceChat}
	invoke := func(t *testing.T, query string) (tool.Result, error) {
		t.Helper()
		raw, err := json.Marshal(map[string]string{"query": query})
		if err != nil {
			t.Fatal(err)
		}
		return registry.Invoke(t.Context(), caller, "search_project_issues", raw)
	}
	requests := func() []requestRecord {
		t.Helper()
		res := httptest.NewRecorder()
		mock.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/_mock/requests?service=github", nil))
		if res.Code != http.StatusOK {
			t.Fatalf("读取模拟请求记录：HTTP %d %s", res.Code, res.Body)
		}
		var got []requestRecord
		if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	const keywords = "扫描无法结束"
	result, err := invoke(t, keywords)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct{ Items []reports.Issue }
	if err := json.Unmarshal(result.Output, &payload); err != nil {
		t.Fatal(err)
	}
	want := reports.Issue{Number: 42, Title: "已知合成扫描故障", State: "open", URL: localIssue}
	if !result.Untrusted || len(payload.Items) != 1 || payload.Items[0] != want {
		t.Fatalf("搜索应只保留本项目 issue，并标记结果不可信：%+v", result)
	}
	log := requests()
	wantQuery := "repo:" + strings.TrimPrefix(buildinfo.ProjectURL, "https://github.com/") + " is:issue " + keywords
	if len(log) != 1 || log[0].Method != http.MethodGet || log[0].Path != "/github/search/issues" || log[0].Query.Get("q") != wantQuery {
		t.Fatalf("搜索请求 = %+v，期望 q=%q", log, wantQuery)
	}

	for _, tc := range []struct{ name, query string }{
		{"路径", "扫描 /music/synthetic.flac"},
		{"用户名", "用户testscanadmin的扫描"},
		{"冒号", "label:bug"},
		{"中间换行", "扫描\n结束"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := invoke(t, tc.query)
			var problem *tool.Error
			if !errors.As(err, &problem) || problem.Code != tool.CodeInvalidInput {
				t.Errorf("含%s的关键词错误 = %v，期望 %s", tc.name, err, tool.CodeInvalidInput)
			}
		})
	}
	if got := len(requests()); got != 1 {
		t.Errorf("拒绝无效关键词后，GitHub 请求数 = %d，期望仍为 1", got)
	}

	t.Run("尾随换行", func(t *testing.T) {
		if _, err := invoke(t, keywords+"\n"); err != nil {
			t.Fatalf("带尾随换行的关键词应正常搜索：%v", err)
		}
		log := requests()
		if len(log) != 2 {
			t.Fatalf("清理尾随换行后，GitHub 请求数 = %d，期望 2", len(log))
		}
		if got := log[0].Query.Get("q"); got != wantQuery {
			t.Errorf("GitHub 收到 q=%q，期望去除尾随空白后的 %q", got, wantQuery)
		}
	})

	scenario := defaultScenario()
	scenario.Name = "unavailable"
	if err := mock.setScenario("github", scenario); err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(t, keywords); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Errorf("上游 HTTP 503 时，搜索错误 = %v", err)
	}
	if log := requests(); len(log) != 3 || log[0].Status != http.StatusServiceUnavailable {
		t.Errorf("期望共 3 次请求，最后一次返回 HTTP 503，实际记录为 %+v", log)
	}
}
