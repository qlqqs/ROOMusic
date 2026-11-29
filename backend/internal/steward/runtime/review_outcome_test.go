package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestC7ReviewIncludesOutcomeAndExcludesBasis(t *testing.T) {
	const toolName = "review_release_issue"
	const backgroundLine = "\n这是后台整理的提案。审查未批准时结束该项，记为未采用的建议。"
	const keep = `{"kind":"keep","current":"合成现值","other":"合成外部值","source":"MusicBrainz","field":"署名"}`
	const step = `{"kind":"step","step":"上传合成资料","then":"重新核对"}`
	const basis = `{"source":"local","note":"合成展示依据"}`
	changes := []tool.Change{{Field: "artist", Before: "待核对", After: "已核对"}}

	for _, tc := range []struct {
		name       string
		background bool
	}{
		{name: "对话"},
		{name: "后台", background: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			inputs := []string{
				`{"action":"review","basis":` + basis + `,"outcome":{"kind":"keep"}}`,
				`{"action":"review","outcome":` + step + `}`,
				`{"action":"review","basis":` + basis + `}`,
				`{"action":"review","issue":"旧方案输入标记"}`,
				`{"action":"review","outcome":null}`,
			}
			items := make([]PlanItem, 0, len(inputs))
			for i, input := range inputs {
				item := PlanItem{Tool: toolName, Revertible: true, Input: json.RawMessage(input), Position: i}
				if i == 0 {
					if err := json.Unmarshal([]byte(keep), &item.Preview.Outcome); err != nil {
						t.Fatal(err)
					}
				}
				projectItem(&item)
				items = append(items, item)
			}

			store := &backgroundRunStore{}
			params := runParams(nil)
			params.Background = tc.background
			params.Caller.User.Role = "admin"
			params.ReviewModel = "review-model"
			plan, err := store.CreatePlan(ctx, params.Caller.User.ID, params.ConversationID, items, tc.background)
			if err != nil {
				t.Fatal(err)
			}

			var executed, suggestions []string
			params.Escalate = func(_ context.Context, item PlanItem, _ Review, result ReviewItem) (string, error) {
				if result.Decision == "approved" {
					t.Errorf("批准项被记为未采用建议：%+v", result)
				}
				suggestions = append(suggestions, item.ID)
				return "synthetic-suggestion-" + item.ID, nil
			}
			registry := tool.NewRegistry()
			if err := registry.Register(tool.Definition{
				Name: toolName, MinRole: tool.RoleAdmin, Scope: tool.ScopeShared, Revertible: true,
				Input: json.RawMessage(`{"type":"object"}`), Output: json.RawMessage(`{"type":"object"}`),
				Handler: func(_ context.Context, caller tool.Caller, input json.RawMessage) (json.RawMessage, error) {
					if caller.ReviewID == "" || caller.ReviewDecision != "approved" {
						t.Errorf("执行未绑定独立审查：%+v", caller)
					}
					executed = append(executed, string(input))
					return json.RawMessage(`{}`), nil
				},
				Preview: func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
					return tool.Preview{Changes: changes}, nil
				},
			}); err != nil {
				t.Fatal(err)
			}

			reviewCalls := 0
			params.Provider = c7ProviderFunc(func(_ context.Context, request provider.Request) (provider.Stream, error) {
				reviewCalls++
				wantPrompt := ReviewSystemPrompt
				if tc.background {
					wantPrompt += backgroundLine
				}
				if request.Model != "review-model" || request.ForceTool != "submit_review" || request.System != wantPrompt {
					t.Errorf("送审模型、强制工具或系统提示词错误：%+v", request)
				}
				if len(request.Messages) != 1 || request.Messages[0].Role != provider.RoleUser ||
					len(request.Messages[0].Content) != 1 || request.Messages[0].Content[0].Type != provider.BlockText {
					t.Fatalf("送审消息结构错误：%+v", request.Messages)
				}
				payload := request.Messages[0].Content[0].Text
				for _, excluded := range []string{`"input"`, `"basis"`, `"action"`, "合成展示依据", "旧方案输入标记"} {
					if strings.Contains(payload, excluded) {
						t.Errorf("送审消息包含 %q：%s", excluded, payload)
					}
				}
				var got struct {
					Items    []map[string]any `json:"items"`
					Evidence []struct {
						ItemID  string `json:"item_id"`
						Preview struct {
							Source string        `json:"source"`
							Data   []tool.Change `json:"data"`
						} `json:"preview"`
					} `json:"evidence"`
				}
				if err := json.Unmarshal([]byte(payload), &got); err != nil {
					t.Fatal(err)
				}
				want := make([]map[string]any, 0, len(plan.Items))
				for i, raw := range []string{keep, step, "", "", ""} {
					var outcome any
					if raw != "" {
						var data map[string]any
						if err := json.Unmarshal([]byte(raw), &data); err != nil {
							t.Fatal(err)
						}
						kind := data["kind"]
						delete(data, "kind")
						key, source := "values", "backend_resolved"
						if kind == "step" {
							key, source = "instructions", "model_untrusted"
						}
						outcome = map[string]any{"kind": kind, key: map[string]any{"source": source, "data": data}}
					}
					want = append(want, map[string]any{"item_id": plan.Items[i].ID, "tool": toolName, "revertible": true, "outcome": outcome})
				}
				if !reflect.DeepEqual(got.Items, want) {
					t.Errorf("送审条目 = %+v，预期 %+v", got.Items, want)
				}
				for _, instruction := range []string{"上传合成资料", "重新核对"} {
					if strings.Count(payload, instruction) != 1 {
						t.Errorf("步骤文字 %q 应只出现在 outcome.instructions：%s", instruction, payload)
					}
				}
				if len(got.Evidence) != len(plan.Items) {
					t.Fatalf("送审证据数量错误：%s", payload)
				}
				for i, evidence := range got.Evidence {
					if evidence.ItemID != plan.Items[i].ID || evidence.Preview.Source != "backend_preview_untrusted_values" ||
						!reflect.DeepEqual(evidence.Preview.Data, changes) {
						t.Errorf("送审证据与后端预览不符：%+v", evidence)
					}
				}
				return &c7ReviewStream{events: []provider.Event{
					modelCall("submit_review", `{"items":[
						{"item_id":"item-1","decision":"approved","risk":"high","reasons":["行为风险高"]},
						{"item_id":"item-2","decision":"approved","risk":"low","reasons":["范围明确"]},
						{"item_id":"item-3","decision":"needs_human_confirmation","risk":"medium","reasons":["需要人工核对"]},
						{"item_id":"item-4","decision":"rejected","risk":"low","reasons":["已经越界"]},
						{"item_id":"item-5","decision":"rejected","risk":"low","reasons":["已经越界"]}
					]}`),
					modelDone(provider.FinishToolCalls),
				}}, nil
			})

			logger := slog.New(slog.DiscardHandler)
			runner := NewRunner(store, registry, logger).WithReviewEvidence(func(context.Context, tool.Caller, PlanItem) (ReviewEvidenceFacts, error) {
				return ReviewEvidenceFacts{Targets: json.RawMessage(`[]`)}, nil
			})
			state := runState{Runner: runner, params: params, logger: logger, sink: func(Event) {}}
			_, end, err := state.reviewPlan(ctx, plan)
			got := store.detail.Plans[0]
			if err != nil || reviewCalls != 1 || got.Review == nil || got.Review.Status != "completed" ||
				got.Review.PolicyVersion != 12 || len(got.Review.Items) != len(items) {
				t.Fatalf("审查结果 = %+v，调用次数 = %d，结束原因 = %s，错误 = %v", got.Review, reviewCalls, end, err)
			}

			high := got.Review.Items[0]
			if high.ItemID != plan.Items[0].ID || high.Decision != "needs_human_confirmation" || high.Risk != "high" || high.Source != "policy" {
				t.Errorf("高风险批准应由策略转人工：%+v", high)
			}
			wantStep := ReviewItem{
				ItemID: plan.Items[1].ID, Decision: "approved", Risk: "low", Source: "model", Reasons: []string{"范围明确"},
			}
			if !reflect.DeepEqual(got.Review.Items[1], wantStep) || got.Items[1].Decision != "accepted" ||
				!reflect.DeepEqual(executed, []string{inputs[1]}) {
				t.Errorf("step 的低风险批准应按现有批准流程执行，结论 = %+v，方案决定 = %s，工具输入 = %v",
					got.Review.Items[1], got.Items[1].Decision, executed)
			}
			if tc.background {
				want := []string{plan.Items[0].ID, plan.Items[2].ID, plan.Items[3].ID, plan.Items[4].ID}
				if end != "" || got.Status != "resolved" || !reflect.DeepEqual(suggestions, want) || got.Items[0].Decision != "rejected_by_review" {
					t.Errorf("后台未批准项应结项并保存建议，结束原因 = %s，方案状态 = %s，高风险项状态 = %s，建议 = %v",
						end, got.Status, got.Items[0].Decision, suggestions)
				}
			} else if end != EndAwaitingConfirmation || got.Items[0].Decision != "pending" || len(suggestions) != 0 {
				t.Errorf("对话高风险项应等待人工确认，结束原因 = %s，方案决定 = %s，建议 = %v", end, got.Items[0].Decision, suggestions)
			}
		})
	}
}

func TestC7ReviewChecksBehavior(t *testing.T) {
	if got := ReviewPolicyVersion; got != 12 {
		t.Errorf("审查策略版本 = %d，预期 12", got)
	}
	for _, clause := range []string{
		"不判断哪个值更好或本地与外部谁对",
		"按 item_id 对照工具、facts.targets 中的目标及后端 preview.data",
		"实际改动的对象和字段都在该项范围内",
		"只核对 kind 与同一对象的预览是否相符",
		"后端在生成方案时填入的可信字段和值",
		"keep：预览不改该字段",
		"adopt：预览的新值等于后端提供的外部值 next",
		"set：预览的新值等于 next",
		"step：该项需要用户先操作，选 needs_human_confirmation",
		"预览若改掉人工层的值，转人工",
	} {
		if !strings.Contains(ReviewSystemPrompt, clause) {
			t.Errorf("系统提示词缺少 %q", clause)
		}
	}
	for _, removed := range []string{
		"review_release_issue",
		"本地各层一致时",
		"确切错字与繁简",
		"来源冲突或无法判断时选择 needs_human_confirmation",
	} {
		if strings.Contains(ReviewSystemPrompt, removed) {
			t.Errorf("系统提示词仍含旧内容裁决 %q", removed)
		}
	}
}

func TestC7ReviewSnapshotRejectsVersionEleven(t *testing.T) {
	plan := Plan{
		ID: "plan-1", Status: "pending", ExpiresAt: time.Now().Add(time.Hour),
		Items: []PlanItem{{ID: "item-1", Tool: "review_release_issue", Input: json.RawMessage(`{"action":"review"}`), Decision: "pending", Revertible: true}},
	}
	var err error
	plan.Digest, err = planDigest(plan.Items)
	if err != nil {
		t.Fatal(err)
	}
	approved := Review{
		ID: "review-1", PlanID: plan.ID, PlanDigest: plan.Digest, EvidenceDigest: "synthetic-evidence",
		Model: "review-model", Status: "completed", PolicyVersion: 12, ExpiresAt: time.Now().Add(15 * time.Minute),
		Items: []ReviewItem{{ItemID: "item-1", Decision: "approved", Risk: "low", Source: "model", Reasons: []string{"合成证据充分"}}},
	}
	store := &backgroundRunStore{}
	state := runState{Runner: NewRunner(store, nil, nil)}
	for _, tc := range []struct {
		name                     string
		memoryVersion, dbVersion int
		wantErr                  error
	}{
		{"version_twelve", 12, 12, nil},
		{"old_approval", 11, 11, ErrReviewUnavailable},
		{"old_in_memory_snapshot", 11, 12, ErrReviewUnavailable},
		{"old_persisted_snapshot", 12, 11, ErrReviewUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inMemory, persisted := approved, approved
			inMemory.PolicyVersion, persisted.PolicyVersion = tc.memoryVersion, tc.dbVersion
			current := plan
			current.Review = &persisted
			store.detail.Plans = []Plan{current}
			if err := state.checkReviewSnapshot(t.Context(), plan, inMemory, nil, nil, nil); !errors.Is(err, tc.wantErr) {
				t.Fatalf("执行前快照检查得到 %v，预期 %v", err, tc.wantErr)
			}
		})
	}
}

func TestC7ReviewStopsExecutionWithVersionElevenSnapshot(t *testing.T) {
	ctx := t.Context()
	store := &backgroundRunStore{}
	registry := backgroundSharedRegistry(t)
	params := runParams(c7ProviderFunc(func(_ context.Context, request provider.Request) (provider.Stream, error) {
		if request.ForceTool != "submit_review" {
			t.Fatalf("预期独立审查请求，得到 %+v", request)
		}
		return &c7ReviewStream{events: []provider.Event{
			modelCall("submit_review", `{"items":[{"item_id":"item-1","decision":"approved","risk":"low","reasons":["合成证据充分"]}]}`),
			modelDone(provider.FinishToolCalls),
		}}, nil
	}))
	params.Caller.User.Role = "admin"
	plan, err := store.CreatePlan(ctx, params.Caller.User.ID, params.ConversationID, []PlanItem{
		{Tool: "synthetic_change", Input: json.RawMessage(`{}`), Revertible: true},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	runner := NewRunner(store, registry, logger).WithReviewEvidence(func(context.Context, tool.Caller, PlanItem) (ReviewEvidenceFacts, error) {
		return ReviewEvidenceFacts{Targets: json.RawMessage(`[]`)}, nil
	})
	state := runState{Runner: runner, params: params, logger: logger, sink: func(event Event) {
		if event.Type == EventReviewFinished {
			if event.Review == nil || event.Review.PolicyVersion != 12 {
				t.Fatalf("本次审查应使用策略 12，得到 %+v", event.Review)
			}
			// 模拟执行前重读到 v11 的审查记录，保留其余快照字段。
			store.detail.Plans[0].Review.PolicyVersion = 11
		}
	}}
	_, end, err := state.reviewPlan(ctx, plan)
	item := store.detail.Plans[0].Items[0]
	if err != nil || end != EndReviewUnavailable || item.Decision != "pending" || len(item.Result) != 0 {
		t.Fatalf("重读到 v11 审查后应停止执行并保留待定项，结束原因 %q，错误 %v，方案项 %+v", end, err, item)
	}
}
