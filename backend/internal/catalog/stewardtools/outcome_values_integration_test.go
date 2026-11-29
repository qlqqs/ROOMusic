package stewardtools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardReviewIssueLongOutcome(t *testing.T) {
	f := newOutcomeReviewFixture(t)
	var localCredits, externalCredits []string
	for _, kana := range "あいうえおかきくけこさしすせそたちつてとなにぬねのはひふ" {
		localCredits = append(localCredits, fmt.Sprintf("星宮%s (CV. 月野%s子)", string(kana), string(kana)))
		externalCredits = append(externalCredits, fmt.Sprintf("月城%s (CV. 雪野%s子)", string(kana), string(kana)))
	}
	current, other := strings.Join(localCredits, "、"), strings.Join(externalCredits, " / ")
	if len(localCredits) != 28 || utf8.RuneCountInString(current) <= 300 || utf8.RuneCountInString(other) <= 300 {
		t.Fatal("夹具应包含 28 组署名，两边的完整值均须超过 300 字")
	}
	f.exec(t, `UPDATE tracks SET artist=$2 WHERE id=$1`, f.track, current)
	f.exec(t, `INSERT INTO track_external_values(track_id,field,source,mode,value,operation_id,writer_level)
		VALUES($1,'artist','musicbrainz','set',to_jsonb($2::text),$3,4)`, f.track, other, f.operation)
	f.refresh(t)
	// 问题快照使用旧署名，以验证现值读取自当前显示层。
	input := f.issueInput(t, f.track, "artist", "合成问题快照中的旧署名")
	plan, wire := f.review(t, "review_release_issue", outcomeJSON(t, input))
	item := plan.Items[0]
	want := tool.OutcomeValues{Field: "曲目艺人", Current: &current, Other: &other, Source: "MusicBrainz"}
	assertResolvedOutcome(t, item.Preview.Outcome, "keep", want)
	wire.assertValues(t, item, "keep", want)
}

func TestPostgreSQLStewardReviewIssueOutcomeSource(t *testing.T) {
	f := newOutcomeReviewFixture(t)
	const releaseCurrent, trackCurrent = "合成人工专辑名", "合成人工曲目名"
	const releaseMB, trackMB = "合成 MusicBrainz 专辑名", "合成 MusicBrainz 曲目名"
	const releaseDiscogs, trackDiscogs = "合成 Discogs 专辑名", "合成 Discogs 曲目名"
	f.exec(t, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id)
		VALUES($1,'title','set',to_jsonb($2::text),$3)`, f.release, releaseCurrent, f.operation)
	f.exec(t, `INSERT INTO track_corrections(track_id,field,mode,value,operation_id)
		VALUES($1,'title','set',to_jsonb($2::text),$3)`, f.track, trackCurrent, f.operation)
	f.exec(t, `INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,writer_level)
		VALUES($1,'title','discogs','set',to_jsonb($2::text),$4,4),
		      ($1,'title','musicbrainz','set',to_jsonb($3::text),$4,4)`, f.release, releaseDiscogs, releaseMB, f.operation)
	f.exec(t, `INSERT INTO track_external_values(track_id,field,source,mode,value,operation_id,writer_level)
		VALUES($1,'title','discogs','set',to_jsonb($2::text),$4,4),
		      ($1,'title','musicbrainz','set',to_jsonb($3::text),$4,4)`, f.track, trackDiscogs, trackMB, f.operation)
	f.refresh(t)
	releaseInput := f.issueInput(t, "", "title", releaseCurrent)
	trackInput := f.issueInput(t, f.track, "title", trackCurrent)
	cases := []struct {
		name, field, current, other, source string
		input                               map[string]any
		choice                              string
	}{
		{"发行标题", "标题", releaseCurrent, releaseMB, "MusicBrainz", releaseInput, "mUsIcBrAiNz"},
		{"曲目标题", "曲目标题", trackCurrent, trackMB, "MusicBrainz", trackInput, "MUSICBRAINZ"},
		{"按默认顺序取曲目对照", "曲目标题", trackCurrent, trackDiscogs, "discogs", trackInput, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			delete(tc.input, "outcome")
			if tc.choice != "" {
				tc.input["outcome"] = map[string]string{"kind": "keep", "source": tc.choice}
			}
			preview, err := f.registry.PreviewCall(t.Context(), f.caller, "review_release_issue", outcomeJSON(t, tc.input))
			if err != nil {
				t.Fatal(err)
			}
			want := tool.OutcomeValues{Field: tc.field, Current: &tc.current, Other: &tc.other, Source: tc.source}
			assertResolvedOutcome(t, preview.Outcome, "keep", want)
		})
	}
	t.Run("所选来源不存在", func(t *testing.T) {
		trackInput["outcome"] = map[string]string{"kind": "keep", "source": "synthetic-missing"}
		preview, err := f.registry.PreviewCall(t.Context(), f.caller, "review_release_issue", outcomeJSON(t, trackInput))
		var invalid *tool.Error
		if !errors.As(err, &invalid) || invalid.Code != tool.CodeInvalidInput || preview.Outcome != nil {
			t.Fatalf("缺少所选外部来源时应拒绝预览，得到改法 %+v，错误 %v", preview.Outcome, err)
		}
	})
}

func TestPostgreSQLStewardCorrectReleaseOutcomeReview(t *testing.T) {
	f := newOutcomeReviewFixture(t)
	current, normalized, external := "合成人工标题", "合成 修正 标题", "合成外部标题"
	f.exec(t, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id)
		VALUES($1,'title','set',to_jsonb($2::text),$3)`, f.release, current, f.operation)
	f.exec(t, `INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,writer_level)
		VALUES($1,'title','musicbrainz','set',to_jsonb($2::text),$3,4)`, f.release, external, f.operation)
	f.refresh(t)
	correction := map[string]any{
		"release_id": f.release, "expected_revision": 1,
		"changes": map[string]any{"title": map[string]string{"mode": "set", "value": "  合成\t修正　标题  "}},
	}
	cases := []struct {
		kind string
		want tool.OutcomeValues
	}{
		{"set", tool.OutcomeValues{Field: "标题", Current: &current, Next: &normalized}},
		{"adopt", tool.OutcomeValues{Field: "标题", Current: &current, Next: &external, Source: "MusicBrainz"}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			if tc.kind == "adopt" {
				correction["outcome"] = map[string]string{"kind": "adopt", "source": "MusicBrainz"}
			}
			plan, wire := f.review(t, "correct_release", outcomeJSON(t, correction))
			item := plan.Items[0]
			assertResolvedOutcome(t, item.Preview.Outcome, tc.kind, tc.want)
			wire.assertValues(t, item, tc.kind, tc.want)
			wantChanges := []tool.Change{{Field: "title", Before: current, After: normalized}}
			evidence := wire.Evidence[0]
			if !reflect.DeepEqual(item.Preview.Changes, wantChanges) ||
				evidence.Preview.Source != "backend_preview_untrusted_values" ||
				!reflect.DeepEqual(evidence.Preview.Data, wantChanges) {
				t.Fatalf("方案预览或送审证据没有保留规范化后的实际写入值，预览 %+v，证据 %+v", item.Preview.Changes, evidence.Preview)
			}
		})
	}
}

type outcomeReviewFixture struct {
	db                        *sql.DB
	release, track, operation string
	caller                    tool.Caller
	registry                  *tool.Registry
}

func newOutcomeReviewFixture(t *testing.T) outcomeReviewFixture {
	t.Helper()
	db, _, release, track, _ := catalogToolFixture(t)
	actor, operation := uuid.New(), uuid.New()
	f := outcomeReviewFixture{
		db: db, release: release, track: track, operation: operation, registry: tool.NewRegistry(),
		caller: tool.Caller{User: identity.User{ID: actor, Role: "admin"}, Source: tool.SourceChat},
	}
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'synthetic-outcome-reviewer','synthetic','admin')`, actor)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,origin)
		VALUES($1,$2,'external_link','release',$3,$1,'fixture',1,2,'{}','{}','{}','fixture','{}')`, operation, actor, release)
	for _, d := range governancetools.StewardTools(db, nil) {
		if d.Name == "review_release_issue" || d.Name == "correct_release" {
			if err := f.registry.Register(d); err != nil {
				t.Fatal(err)
			}
		}
	}
	return f
}

func (f outcomeReviewFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f outcomeReviewFixture) refresh(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := governance.RefreshFieldLayers(ctx, tx, []string{f.release}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func (f outcomeReviewFixture) issueInput(t *testing.T, track, field, shown string) map[string]any {
	t.Helper()
	f.exec(t, `INSERT INTO catalog_attention_items(release_id,track_id,field,kind,basis)
		VALUES($1,NULLIF($2,'')::uuid,$3,'model_external_mismatch',jsonb_build_object('shown',$4::text))`, f.release, track, field, shown)
	issues, err := governance.NewStore(f.db).LoadReleaseIssues(t.Context(), f.release)
	if err != nil {
		t.Fatal(err)
	}
	issueKey := "model_external_mismatch:" + field
	if track != "" {
		issueKey = "model_external_mismatch:" + track + ":" + field
	}
	for _, issue := range issues.Fields {
		if issue.Issue == issueKey && issue.Basis != nil && *issue.Basis != "" {
			return map[string]any{
				"release_id": f.release, "expected_revision": issues.Revision,
				"action": "review", "issue": issueKey, "basis_token": *issue.Basis,
			}
		}
	}
	t.Fatalf("合成问题 %s 缺少核对依据", issueKey)
	return nil
}

type outcomeReviewWire struct {
	Items []struct {
		ItemID  string `json:"item_id"`
		Tool    string `json:"tool"`
		Outcome struct {
			Kind   string `json:"kind"`
			Values struct {
				Source string             `json:"source"`
				Data   tool.OutcomeValues `json:"data"`
			} `json:"values"`
		} `json:"outcome"`
	} `json:"items"`
	Evidence []struct {
		ItemID  string `json:"item_id"`
		Preview struct {
			Source string        `json:"source"`
			Data   []tool.Change `json:"data"`
		} `json:"preview"`
	} `json:"evidence"`
}

func (f outcomeReviewFixture) review(t *testing.T, name string, input json.RawMessage) (runtime.Plan, outcomeReviewWire) {
	t.Helper()
	ctx := t.Context()
	store := runtime.NewStore(f.db)
	const model, reviewer = "synthetic-steward", "synthetic-reviewer"
	conversation, err := store.CreateConversation(ctx, f.caller.User.ID, "合成改法审查", model, "steward")
	if err != nil {
		t.Fatal(err)
	}
	runner := runtime.NewRunner(store, f.registry, slog.New(slog.DiscardHandler)).WithReviewEvidence(
		func(ctx context.Context, _ tool.Caller, item runtime.PlanItem) (runtime.ReviewEvidenceFacts, error) {
			targets, err := ReadReviewTargets(ctx, catalog.NewStore(f.db), governance.NewStore(f.db), item.Input)
			if err != nil {
				return runtime.ReviewEvidenceFacts{}, err
			}
			raw, err := json.Marshal(targets)
			return runtime.ReviewEvidenceFacts{Targets: raw}, err
		})
	var wire outcomeReviewWire
	modelCalls := 0
	params := runtime.RunParams{
		Caller: f.caller, ConversationID: conversation.ID, Text: "核对合成发行", Model: model, ReviewModel: reviewer,
		Provider: nameReviewProvider(func(_ context.Context, req provider.Request) (provider.Stream, error) {
			modelCalls++
			switch modelCalls {
			case 1:
				if req.Model != model {
					t.Fatalf("首次请求模型 = %s，预期 %s", req.Model, model)
				}
				return outcomeToolCall(name, input), nil
			case 2:
				if req.Model != reviewer || req.ForceTool != "submit_review" || len(req.Messages) != 1 || len(req.Messages[0].Content) != 1 {
					t.Fatalf("缺少独立审查请求：%+v", req)
				}
				payload := req.Messages[0].Content[0].Text
				if err := json.Unmarshal([]byte(payload), &wire); err != nil {
					t.Fatal(err)
				}
				if len(wire.Items) != 1 || len(wire.Evidence) != 1 || wire.Items[0].ItemID == "" {
					t.Fatalf("应送审单个方案项及其证据：%s", payload)
				}
				return outcomeToolCall("submit_review", json.RawMessage(fmt.Sprintf(
					`{"items":[{"item_id":%q,"decision":"needs_human_confirmation","risk":"low","reasons":["保留合成方案供断言"]}]}`, wire.Items[0].ItemID))), nil
			default:
				t.Fatalf("意外的第 %d 次模型请求", modelCalls)
				return nil, nil
			}
		}),
	}
	var end runtime.EndReason
	err = runner.Run(ctx, params, func(e runtime.Event) {
		if e.Type == runtime.EventDone {
			end = e.End.Reason
		}
	})
	if err != nil || end != runtime.EndAwaitingConfirmation || modelCalls != 2 {
		t.Fatalf("应生成方案并完成送审，结束原因 %q，模型请求 %d，错误 %v", end, modelCalls, err)
	}
	detail, err := store.GetConversation(ctx, f.caller.User.ID, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Plans) != 1 || len(detail.Plans[0].Items) != 1 {
		t.Fatalf("应保存单项方案，得到 %+v", detail.Plans)
	}
	return detail.Plans[0], wire
}

func outcomeToolCall(name string, input json.RawMessage) provider.Stream {
	return &nameReviewStream{events: []provider.Event{
		{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "call-" + name, Name: name, Arguments: input}},
		{Type: provider.EventDone, Finish: &provider.Finish{Reason: provider.FinishToolCalls}},
	}}
}

func outcomeJSON(t *testing.T, data any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertResolvedOutcome(t *testing.T, outcome *tool.Outcome, kind string, values tool.OutcomeValues) {
	t.Helper()
	want := &tool.Outcome{Kind: kind, OutcomeValues: values}
	if !reflect.DeepEqual(outcome, want) {
		t.Fatalf("后端预览改法 = %s，预期 %s", outcomeJSON(t, outcome), outcomeJSON(t, want))
	}
}

func (wire outcomeReviewWire) assertValues(t *testing.T, item runtime.PlanItem, kind string, values tool.OutcomeValues) {
	t.Helper()
	proposal := wire.Items[0]
	if proposal.ItemID != item.ID || wire.Evidence[0].ItemID != item.ID || proposal.Tool != item.Tool ||
		proposal.Outcome.Kind != kind || proposal.Outcome.Values.Source != "backend_resolved" ||
		!reflect.DeepEqual(proposal.Outcome.Values.Data, values) {
		t.Fatalf("送审方案项 = %s，预期方案项 %s 的 %s 改法及后端值 %s", outcomeJSON(t, proposal), item.ID, kind, outcomeJSON(t, values))
	}
}
