package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardHTTPPlanOutcome(t *testing.T) {
	f := &c6API{apiFixture: newAPIFixture(t)}
	f.store.WithOperationLookup(c6OperationLookup)
	if err := maintenance.Initialize(t.Context(), f.db); err != nil {
		t.Fatal(err)
	}
	for _, d := range governancetools.StewardTools(f.db, nil) {
		if d.Name == "correct_release" {
			if err := f.registry.Register(d); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	root, group, release, medium := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	c6SQL(t, f, `INSERT INTO library_roots(id,path) VALUES($1,'/synthetic-outcome')`, root)
	c6SQL(t, f, `INSERT INTO release_groups(id) VALUES($1)`, group)
	c6SQL(t, f, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind) VALUES($1,$2,'原名','合成艺人',$3,'sample',$1::uuid::text,'ordinary_directory')`, release, group, root)
	c6SQL(t, f, `INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, medium, release)
	c6SQL(t, f, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind) VALUES($1,$2,1,'合成曲目','合成艺人',1,$3,'sample/track.wav','present',now(),'physical')`, uuid.New(), medium, root)

	// 合成发行只插入了基础行，预览里的当前有效标题为空。
	outcome := map[string]any{"kind": "set", "field": "标题", "current": "", "next": "执行标题"}
	withOutcome := c6Correct(release, 1, "执行标题")
	withOutcome.input["outcome"] = map[string]any{"kind": "set"}
	withoutOutcome := c6Correct(release, 1, "未选中的标题")
	withInvalidOutcome := c6Correct(release, 1, "不合法的标题")
	withInvalidOutcome.input["outcome"] = nil
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if requests.Add(1) == 1 {
			io.WriteString(w, c7Calls("openai", []c6Call{withOutcome, withoutOutcome, withInvalidOutcome}, ""))
			return
		}
		io.WriteString(w, apiModelResponse("openai", 3, false))
	}))
	t.Cleanup(server.Close)
	f.allowEndpoint(t, server.URL)
	f.configure(t, "admin", server.URL, "openai")
	id := f.conversation(t, "admin")

	event := f.request("admin", "POST", c6Path(id)+"/messages", map[string]string{"text": "整理合成发行"})
	assertDone(t, event, runtime.EndAwaitingConfirmation)
	var plan *runtime.Plan
	var invalidCode string
	for _, e := range c7Events(t, event) {
		if e.Plan != nil {
			plan = e.Plan
		}
		if e.Type == runtime.EventToolFinished && e.ToolFinished != nil && e.ToolFinished.CallID == "c7-2" {
			invalidCode = e.ToolFinished.ErrorCode
		}
	}
	if plan == nil {
		t.Fatalf("缺少 plan 事件：%s", event.Body)
	}
	if invalidCode != string(tool.CodeInvalidInput) {
		t.Errorf("显式 null 的工具结果错误码 = %q，预期 validation_failed", invalidCode)
	}
	second := map[string]any{"kind": "set", "field": "标题", "current": "", "next": "未选中的标题"}
	assertPlanOutcomes(t, *plan, outcome, second)
	assertConversationOutcomes(t, f, id, plan.ID, outcome, second)

	user := f.users["admin"]
	beforeExecution, err := f.store.GetConversation(t.Context(), user, id)
	if err != nil {
		t.Fatal(err)
	}
	item := beforeExecution.Plans[0].Items[0]
	assertDone(t, f.decision("admin", id, *plan, []string{item.ID}, nil), runtime.EndCompleted)
	afterExecution, err := f.store.GetConversation(t.Context(), user, id)
	if err != nil {
		t.Fatal(err)
	}
	executed := afterExecution.Plans[0].Items[0]
	if executed.Decision != "accepted" || executed.OperationID == nil || len(executed.Result) == 0 {
		t.Fatalf("缺少已确认项的执行结果：%+v", executed)
	}
	if title := f.title(t, release); title != "执行标题" {
		t.Errorf("执行后的标题 = %q，预期业务输入的执行标题", title)
	}

	withOutcome.input["outcome"] = map[string]any{"kind": "step", "step": "先核对标题"}
	retryInput := json.RawMessage(c7JSON(withOutcome.input))
	retry, err := f.registry.Invoke(t.Context(), tool.Caller{
		User: identity.User{ID: user, Role: "admin"}, Source: tool.SourceChat,
		ConversationID: id, PlanID: plan.ID, Mode: "assistant", SharedExecution: true,
		IdempotencyKey: item.IdempotencyKey,
	}, withOutcome.name, retryInput)
	if err != nil {
		t.Fatalf("只修改改法后用原幂等键重试失败：%v", err)
	}
	var original, replayed map[string]any
	if err := json.Unmarshal(executed.Result, &original); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(retry.Output, &replayed); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, replayed) || f.count(t) != 1 {
		t.Fatalf("同键重试应复用一次业务写入及原收据，初次 %s，重试 %s", executed.Result, retry.Output)
	}

	t.Run("legacy", func(t *testing.T) {
		legacyID := f.conversation(t, "admin")
		input := json.RawMessage(c7JSON(withoutOutcome.input))
		content := provider.Message{Role: provider.RoleAssistant, Content: []provider.ContentBlock{{
			Type:     provider.BlockToolCall,
			ToolCall: &provider.ToolCall{ID: "legacy-call", Name: withoutOutcome.name, Arguments: input},
		}}}
		message, err := f.store.AppendMessage(t.Context(), user, legacyID, runtime.MessageInput{
			Role: "assistant", Content: json.RawMessage(c7JSON(content)),
			ToolCalls: []runtime.ToolCallInput{{Name: withoutOutcome.name, Input: input, Untrusted: true}},
		})
		if err != nil {
			t.Fatal(err)
		}
		// 旧记录只有原始业务输入和展示依据，未保存 outcome。
		legacy, err := f.store.CreatePlan(t.Context(), user, legacyID, []runtime.PlanItem{{
			Tool: withoutOutcome.name, ToolCallID: message.ToolCalls[0].ID, Input: input, Revertible: true,
		}})
		if err != nil {
			t.Fatal(err)
		}
		assertConversationOutcomes(t, f, legacyID, legacy.ID, nil)
	})
}

func assertConversationOutcomes(t *testing.T, f *c6API, id, planID string, want ...map[string]any) {
	t.Helper()
	response := f.request("admin", "GET", c6Path(id), nil)
	apiStatus(t, response, http.StatusOK, "")
	var detail struct {
		Plans       []runtime.Plan `json:"plans"`
		PendingPlan *runtime.Plan  `json:"pending_plan"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Plans) != 1 || detail.Plans[0].ID != planID || detail.PendingPlan == nil || detail.PendingPlan.ID != planID {
		t.Fatalf("会话详情缺少方案 %s：%s", planID, response.Body)
	}
	assertPlanOutcomes(t, detail.Plans[0], want...)
	assertPlanOutcomes(t, *detail.PendingPlan, want...)
}

func assertPlanOutcomes(t *testing.T, plan runtime.Plan, want ...map[string]any) {
	t.Helper()
	if len(plan.Items) != len(want) {
		t.Fatalf("方案项数量 = %d，预期 %d", len(plan.Items), len(want))
	}
	for i, expected := range want {
		raw, err := json.Marshal(plan.Items[i].Outcome)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Errorf("第 %d 项改法缺失或无法解码 %q：%v", i, raw, err)
		} else if !reflect.DeepEqual(got, expected) {
			t.Errorf("第 %d 项改法 = %s，预期 %s", i, raw, c7JSON(expected))
		}
	}
}
