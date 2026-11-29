package runtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestC7ReviewSelectMatchUsesIrreversiblePolicy(t *testing.T) {
	const name = "api_select_match"
	const id = "00000000-0000-4000-8000-000000000001"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/admin/curation/releases/{id}/match-selection", func(w http.ResponseWriter, _ *http.Request) {
		t.Error("不可撤销的选择在确认前执行了接口")
		w.WriteHeader(http.StatusInternalServerError)
	})
	logger := slog.New(slog.DiscardHandler)
	registry := tool.NewRegistry()
	for _, definition := range apitools.Definitions(mux, logger, nil, nil) {
		if definition.Name == name || definition.Name == "call_api" {
			if err := registry.Register(definition); err != nil {
				t.Fatal(err)
			}
		}
	}
	store := &backgroundRunStore{}
	store.detail.Conversation.Mode = "steward"
	p := &fakeProvider{next: func(_ context.Context, n int, request provider.Request) ([]provider.Event, error) {
		if n != 1 || request.ForceTool != "" || request.Model != "synthetic-model" {
			t.Fatal("不可撤销的选择不应调用独立审查模型", request.Model, request.ForceTool)
		}
		return []provider.Event{
			modelCall("call_api", `{"tool":"api_select_match","input":{"id":"`+id+`","source":"musicbrainz","snapshot_id":"`+id+`","external_id":"`+id+`"}}`),
			modelDone(provider.FinishToolCalls),
		}, nil
	}}
	params := runParams(p)
	params.Caller.User.Role, params.ReviewModel = "admin", "synthetic-review"
	runner := NewRunner(store, registry, logger).WithReviewEvidence(func(context.Context, tool.Caller, PlanItem) (ReviewEvidenceFacts, error) {
		t.Error("不可撤销的选择应在读取证据前转人工")
		return ReviewEvidenceFacts{}, ErrReviewEvidenceUnsupported
	})
	var end *RunEnd
	if err := runner.Run(t.Context(), params, func(event Event) {
		if event.End != nil {
			end = event.End
		}
	}); err != nil {
		t.Fatal(err)
	}
	if end == nil || end.Reason != EndAwaitingConfirmation || len(store.detail.Plans) != 1 {
		t.Fatalf("期望一份待人工确认的方案，结束 %+v，方案 %+v", end, store.detail.Plans)
	}
	plan := store.detail.Plans[0]
	if len(plan.Items) != 1 || plan.Review == nil || plan.Review.Status != "completed" {
		t.Fatalf("未保存匹配选择的策略审查：%+v", plan)
	}
	item := plan.Items[0]
	want := []ReviewItem{{ItemID: item.ID, Decision: "needs_human_confirmation", Risk: "high", Source: "policy",
		Reasons: []string{"此项不可撤销，需要人工确认"}}}
	if item.Tool != name || item.Revertible || item.Decision != "pending" ||
		!reflect.DeepEqual(plan.Review.Items, want) {
		t.Fatalf("应以不可撤销理由转人工，方案项 %+v，审查 %+v，期望 %+v", item, plan.Review.Items, want)
	}
	// 路径编号仍保留在将来由人工确认的执行输入中。
	var input struct{ ID string }
	if err := json.Unmarshal(item.Input, &input); err != nil || input.ID != id {
		t.Fatalf("call_api 未保存路径编号：%s，解析错误 %v", item.Input, err)
	}
}
