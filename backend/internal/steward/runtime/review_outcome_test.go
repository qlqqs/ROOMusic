package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestC7ReviewExcludesOutcomeAndBasis(t *testing.T) {
	item := PlanItem{
		ID: "item-1", Tool: "review_release_issue", Revertible: true,
		Input:   json.RawMessage(`{"action":"review","basis":{"source":"local","note":"合成展示依据"},"outcome":{"kind":"keep","current":"合成展示现值"}}`),
		Basis:   &tool.Basis{Source: "local", Note: "合成展示依据"},
		Outcome: json.RawMessage(`{"kind":"keep","current":"合成展示现值"}`),
	}
	registry := tool.NewRegistry()
	if err := registry.Register(tool.Definition{
		Name: item.Tool, MinRole: tool.RoleAdmin, Scope: tool.ScopeShared, Revertible: item.Revertible,
		Input: json.RawMessage(`{"type":"object"}`), Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
			t.Fatal("准备审查证据时执行了写工具")
			return nil, nil
		},
		Preview: func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
			return tool.Preview{Changes: []tool.Change{{Field: "artist", Before: "待核对", After: "已核对"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	runner := NewRunner(&backgroundRunStore{}, registry, nil).WithReviewEvidence(func(context.Context, tool.Caller, PlanItem) (ReviewEvidenceFacts, error) {
		return ReviewEvidenceFacts{Targets: json.RawMessage(`[]`)}, nil
	})
	params := runParams(nil)
	params.Caller.User.Role = "admin"
	state := runState{Runner: runner, params: params}
	evidence, err := state.reviewEvidence(t.Context(), []PlanItem{item})
	if err != nil {
		t.Fatal(err)
	}
	model := c7ProviderFunc(func(_ context.Context, request provider.Request) (provider.Stream, error) {
		if len(request.Messages) != 1 || len(request.Messages[0].Content) != 1 {
			t.Fatalf("送审消息结构错误：%+v", request.Messages)
		}
		payload := request.Messages[0].Content[0].Text
		for _, excluded := range []string{`"basis"`, `"outcome"`, "合成展示依据", "合成展示现值"} {
			if strings.Contains(payload, excluded) {
				t.Errorf("送审消息包含 %q：%s", excluded, payload)
			}
		}
		var got struct {
			Items    []map[string]any             `json:"items"`
			Evidence []map[string]json.RawMessage `json:"evidence"`
		}
		if err := json.Unmarshal([]byte(payload), &got); err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{{"item_id": item.ID, "tool": item.Tool, "revertible": true}}
		if !reflect.DeepEqual(got.Items, want) || len(got.Evidence) != 1 || !strings.Contains(string(got.Evidence[0]["preview"]), "已核对") {
			t.Errorf("送审条目或后端预览错误：%s", payload)
		}
		return &c7ReviewStream{events: []provider.Event{
			modelCall("submit_review", `{"items":[{"item_id":"item-1","decision":"approved","risk":"low","reasons":["合成后端证据充分"]}]}`),
			modelDone(provider.FinishToolCalls),
		}}, nil
	})
	if _, _, err := callReview(t.Context(), model, "review-model", []PlanItem{item}, evidence); err != nil {
		t.Fatal(err)
	}
}

func TestC7ReviewKeepsCurrentLocalValueRule(t *testing.T) {
	if got := ReviewPolicyVersion; got != 9 {
		t.Errorf("审查策略版本 = %d，预期 9", got)
	}
	for _, clause := range []string{
		"review_release_issue 将字段问题标为已核对（action=review，preview.data 中该项的 after 为“已核对”）表示保留现值",
		"比较 data.layers 中已有且有效的扫描、模型、人工值",
		"本地各层一致时，外部即使多列或少列 CV（声优）、企划名或团体名，或仅在分隔符、顺序、罗马字、大小写上有别，也选 approved",
		"该项仅在本地各层实质矛盾，或现值明显有错（乱码、占位文字、明显拼错、比其他本地层缺人或多人）时选 needs_human_confirmation",
		"现值明显错误且外部值明显正确时，可选 rejected",
		"其余情况（含取消核对）按通则判断",
	} {
		if !strings.Contains(ReviewSystemPrompt, clause) {
			t.Errorf("系统提示词缺少 %q", clause)
		}
	}
}

func TestC7ReviewSnapshotRejectsVersionEight(t *testing.T) {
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
		Model: "review-model", Status: "completed", PolicyVersion: 9, ExpiresAt: time.Now().Add(15 * time.Minute),
		Items: []ReviewItem{{ItemID: "item-1", Decision: "approved", Risk: "low", Source: "model", Reasons: []string{"合成证据充分"}}},
	}
	store := &backgroundRunStore{}
	state := runState{Runner: NewRunner(store, nil, nil)}
	for _, tc := range []struct {
		name                     string
		memoryVersion, dbVersion int
		wantErr                  error
	}{
		{"version_nine", 9, 9, nil},
		{"old_approval", 8, 8, ErrReviewUnavailable},
		{"old_persisted_snapshot", 9, 8, ErrReviewUnavailable},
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
