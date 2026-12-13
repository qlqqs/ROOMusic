package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardFirstTurnEstimate(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin, member := app.createUser(t, "admin"), app.createUser(t, "user")
	store := runtime.NewStore(app.database)
	requireCurationOK(t, store.SetMembersEnabled(t.Context(), true))
	var fail atomic.Bool
	var posts atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"id":"synthetic-model","context_length":32768}]}`)
			return
		}
		posts.Add(1)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"synthetic-call\",\"function\":{\"name\":\"roomusic_probe\",\"arguments\":\"{}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer endpoint.Close()

	const path = stewardBase + "/settings"
	required := func(w *httptest.ResponseRecorder, status int) *int64 {
		t.Helper()
		requireStewardAPIStatus(t, w, status)
		var body struct {
			Required *int64 `json:"required_context"`
		}
		requireCurationOK(t, json.Unmarshal(w.Body.Bytes(), &body))
		if body.Required == nil && strings.Contains(w.Body.String(), `"required_context"`) {
			t.Fatalf("required_context 应省略：%s", w.Body)
		}
		return body.Required
	}
	if got := required(app.request(t, http.MethodGet, path, nil, &admin, nil), 200); got != nil {
		t.Fatalf("未配置协议时返回了 required_context = %d", *got)
	}
	input := runtime.UserSettingsInput{Endpoint: endpoint.URL, Protocol: "openai", Model: "synthetic-model"}
	_, err := store.SaveUserSettings(t.Context(), member.id, input)
	requireCurationOK(t, err)
	patch := map[string]string{"endpoint": input.Endpoint, "protocol": input.Protocol, "model": input.Model}
	if got := required(app.request(t, http.MethodPut, path, patch, &admin, nil), 200); got != nil {
		t.Fatalf("PUT 返回了 required_context = %d", *got)
	}
	adminRequired := required(app.request(t, http.MethodGet, path, nil, &admin, nil), 200)
	memberRequired := required(app.request(t, http.MethodGet, path, nil, &member, nil), 200)
	if adminRequired == nil || memberRequired == nil || *memberRequired <= 0 || *memberRequired >= *adminRequired {
		t.Fatal("完整应用的管理员首轮所需窗口应大于普通成员")
	}
	conversation, err := store.CreateConversation(t.Context(), admin.id, "合成估算校验", input.Model)
	requireCurationOK(t, err)
	capture := make(firstTurnCapture, 1)
	run, err := app.app.steward.Start(t.Context(), runtime.RunParams{
		Caller: tool.Caller{User: identity.User{ID: admin.id, Role: "admin"}, Source: tool.SourceChat},
		Locale: i18n.ZhCN, ConversationID: conversation.ID, Text: "你好", Model: input.Model,
		Protocol: provider.ProtocolOpenAI, Endpoint: endpoint.URL, Provider: capture,
	})
	requireCurationOK(t, err)
	done, err := run.Wait(t.Context())
	requireCurationOK(t, err)
	if done.Reason != runtime.EndCompleted || len(capture) != 1 {
		t.Fatalf("首轮基准结束原因 %s，发出的模型请求 %d", done.Reason, len(capture))
	}
	request := <-capture
	estimated, err := provider.RequestTokens(provider.ProtocolOpenAI, endpoint.URL, request)
	requireCurationOK(t, err)
	// 用实际首步的提示与工具复测设置接口对空输入的估算。
	request.PromptCacheKey = ""
	request.Messages[0].Content[0].Text = ""
	emptyInput, err := provider.RequestTokens(provider.ProtocolOpenAI, endpoint.URL, request)
	requireCurationOK(t, err)
	wantWindow := (emptyInput + min(int64(8192), emptyInput/7) + 1023) / 1024 * 1024
	if *adminRequired != wantWindow {
		t.Fatalf("设置所需窗口 %d，实际首步请求反推 %d", *adminRequired, wantWindow)
	}
	t.Logf("管理员首轮 %d 个工具，输入 %d token；首轮所需窗口管理员 %d、成员 %d", len(request.Tools), estimated, *adminRequired, *memberRequired)
	probe := required(app.request(t, http.MethodPost, path+"/probe", map[string]string{}, &admin, nil), 200)
	after := required(app.request(t, http.MethodGet, path, nil, &admin, nil), 200)
	if probe == nil || after == nil || *probe != *after {
		t.Fatal("探测成功的首轮窗口应与随后 GET 相同")
	}

	for _, tc := range []struct {
		account, request, message string
	}{
		{"zh-CN", "en", "模型上下文长度为 32768 token，管家至少需要约 %d token。"},
		{"en", "zh-CN", "The model's context length is 32768 tokens. The steward needs at least about %d tokens."},
	} {
		t.Run(tc.account, func(t *testing.T) {
			mustExec(t, app, `UPDATE users SET locale=$2 WHERE id=$1`, admin.id, tc.account)
			need := required(app.request(t, http.MethodGet, path, nil, &admin, nil), 200)
			if need == nil {
				t.Fatal("缺少当前账号的首轮窗口")
			}
			conversation, err := store.CreateConversation(t.Context(), admin.id, "合成首轮", input.Model)
			requireCurationOK(t, err)
			before := posts.Load()
			w := app.request(t, http.MethodPost, stewardBase+"/conversations/"+conversation.ID+"/messages",
				map[string]string{"text": "你好"}, &admin, map[string]string{"X-ROOMusic-Locale": tc.request})
			requireStewardAPIStatus(t, w, 200)
			end := stewardDoneSample(t, w, runtime.EndContextTooSmall)
			if posts.Load() != before || !strings.HasPrefix(end.End.Message, fmt.Sprintf(tc.message, *need)) {
				t.Fatalf("结束说明 %q，新增模型请求 %d，所需窗口 %d", end.End.Message, posts.Load()-before, *need)
			}
		})
	}
	fail.Store(true)
	if got := required(app.request(t, http.MethodPost, path+"/probe", map[string]string{}, &admin, nil), 503); got != nil {
		t.Fatalf("探测失败返回了 required_context = %d", *got)
	}
}

type firstTurnCapture chan provider.Request

func (c firstTurnCapture) Stream(ctx context.Context, request provider.Request) (provider.Stream, error) {
	select {
	case c <- request:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &c10SampleStream{events: []provider.Event{{Type: provider.EventDone, Finish: &provider.Finish{Reason: provider.FinishNormal}}}}, nil
}
