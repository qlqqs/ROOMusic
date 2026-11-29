package stewardtools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardReviewMusicBrainzNameAdoption(t *testing.T) {
	db, _, release, _, _ := catalogToolFixture(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	const toolName = "api_adopt_musicbrainz_name"
	const scanned, modeled, shown, matched = "合成专辑", "合成模型专辑名", "合成人工专辑名", "合成 MusicBrainz 专辑名"
	actor, matchOperation, rematchOperation, correction := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	link, external := uuid.New(), uuid.New()
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'synthetic-name-reviewer','synthetic','admin')`, actor)
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,origin)
		VALUES($1,$2,'external_link','release',$3,$1,'fixture',1,2,'{}','{}','{}','fixture','{}'),
		      ($4,$2,'release_correction','release',$3,$4,'fixture',2,3,'{}','{}','{}','fixture','{}'),
		      ($5,$2,'external_link','release',$3,$5,'fixture',3,4,'{}','{}','{}','fixture','{}')`, matchOperation, actor, release, correction, rematchOperation)
	exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
		VALUES($1,'musicbrainz','release',$2,$3,'tag_id','certain',$4)`, link, release, external, matchOperation)
	exec(`INSERT INTO curation_match_names(release_id,target_type,target_id,field,mb_value,external_id,basis_link_id,basis_operation_id)
		VALUES($1,'release',$1,'title',$2,$3,$4,$5)`, release, matched, external, link, matchOperation)
	exec(`INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates)
		VALUES($1,'title',to_jsonb($2::text),'tag','high','auto_apply','synthetic',jsonb_build_array($2::text))`, release, scanned)
	exec(`INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'title','library_evidence','set',to_jsonb($3::text),$2,to_jsonb($4::text),1)`, release, correction, modeled, scanned)
	exec(`INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'title','musicbrainz','set',to_jsonb($3::text),$2,to_jsonb($4::text),4)`, release, matchOperation, matched, scanned)
	exec(`INSERT INTO release_corrections(release_id,field,mode,value,operation_id)
		VALUES($1,'title','set',to_jsonb($3::text),$2)`, release, correction, shown)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := governance.RefreshFieldLayers(ctx, tx, []string{release}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.DiscardHandler)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("等待人工或依据失效时调用了写接口：%s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	})
	registry := tool.NewRegistry()
	for _, definition := range apitools.Definitions(mux, logger, NameAdoptionPreview(catalog.NewStore(db)), nil) {
		if definition.Name == toolName || definition.Name == "call_api" {
			if err := registry.Register(definition); err != nil {
				t.Fatal(err)
			}
		}
	}

	runtimeStore := runtime.NewStore(db)
	conversation, err := runtimeStore.CreateConversation(ctx, actor, "合成名称采用审查", "synthetic-steward", "steward")
	if err != nil {
		t.Fatal(err)
	}
	runner := runtime.NewRunner(runtimeStore, registry, logger).WithReviewEvidence(func(ctx context.Context, _ tool.Caller, item runtime.PlanItem) (runtime.ReviewEvidenceFacts, error) {
		if !SupportsReviewEvidence(item.Tool) {
			return runtime.ReviewEvidenceFacts{}, runtime.ErrReviewEvidenceUnsupported
		}
		targets, err := ReadReviewTargets(ctx, catalog.NewStore(db), governance.NewStore(db), item.Input)
		if err != nil {
			return runtime.ReviewEvidenceFacts{}, err
		}
		raw, err := json.Marshal(targets)
		return runtime.ReviewEvidenceFacts{Targets: raw}, err
	})

	input := json.RawMessage(fmt.Sprintf(`{"id":%q,"target_id":%q,"field":"title","basis_operation_id":%q,"expected_revision":1}`, release, release, matchOperation))
	modelInput := outcomeJSON(t, map[string]any{"tool": toolName, "input": input})
	reviewCalls := 0
	var itemID string
	params := runtime.RunParams{
		Caller:         tool.Caller{User: identity.User{ID: actor, Role: "admin"}, Source: tool.SourceChat},
		ConversationID: conversation.ID,
		Text:           "采用合成发行的 MusicBrainz 名称",
		Model:          "synthetic-steward",
		ReviewModel:    "synthetic-reviewer",
		Provider: nameReviewProvider(func(_ context.Context, request provider.Request) (provider.Stream, error) {
			if request.Model == "synthetic-steward" && reviewCalls == 0 {
				return outcomeToolCall("call_api", modelInput), nil
			}
			reviewCalls++
			if reviewCalls != 1 || request.Model != "synthetic-reviewer" || request.ForceTool != "submit_review" ||
				len(request.Messages) != 1 || len(request.Messages[0].Content) != 1 {
				t.Fatalf("意外的模型请求，审查调用次数 = %d，请求 = %+v", reviewCalls, request)
			}
			wire := []byte(request.Messages[0].Content[0].Text)
			assertSafeCatalogOutput(t, wire)
			for _, excluded := range []string{`"input"`, `"basis_operation_id"`, `"expected_revision"`, `"target_id"`, matchOperation} {
				if strings.Contains(string(wire), excluded) {
					t.Errorf("名称采用请求包含原始参数 %q：%s", excluded, wire)
				}
			}
			itemID = assertNameAdoptionReview(t, wire, toolName, release, scanned, modeled, shown, matched)
			return outcomeToolCall("submit_review", json.RawMessage(fmt.Sprintf(
				`{"items":[{"item_id":%q,"decision":"needs_human_confirmation","risk":"low","reasons":["预览会改掉人工名称"]}]}`, itemID))), nil
		}),
	}

	run := func(params runtime.RunParams, want runtime.EndReason) runtime.Plan {
		t.Helper()
		var end runtime.EndReason
		if err := runner.Run(ctx, params, func(e runtime.Event) {
			if e.Type == runtime.EventDone {
				end = e.End.Reason
			}
		}); err != nil || end != want {
			t.Fatalf("结束原因 = %q，预期 %q，错误 = %v", end, want, err)
		}
		detail, err := runtimeStore.GetConversation(ctx, actor, conversation.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(detail.Plans) != 1 || len(detail.Plans[0].Items) != 1 || detail.Plans[0].Review == nil {
			t.Fatalf("应保存单项方案与审查：%+v", detail.Plans)
		}
		return detail.Plans[0]
	}
	plan := run(params, runtime.EndAwaitingConfirmation)
	current, next := shown, matched
	assertResolvedOutcome(t, plan.Items[0].Preview.Outcome, "adopt", tool.OutcomeValues{
		Field: "标题", Current: &current, Next: &next, Source: "MusicBrainz",
	})
	if reviewCalls != 1 || plan.Items[0].ID != itemID || plan.Items[0].Decision != "pending" || plan.Review.Status != "completed" ||
		len(plan.Review.Items) != 1 || plan.Review.Items[0].Decision != "needs_human_confirmation" {
		t.Fatalf("生效依据应送审并保留人工确认，调用次数 = %d，方案 = %+v，审查 = %+v", reviewCalls, plan, plan.Review)
	}

	// 保留同一目标和字段的有效名称对应，但替换它的依据操作。
	exec(`WITH updated_link AS (
		UPDATE external_links SET operation_id=$2 WHERE id=$1 RETURNING id
	)
	UPDATE curation_match_names SET basis_operation_id=$2
	WHERE basis_link_id IN (SELECT id FROM updated_link)`, link, rematchOperation)
	names, err := catalog.NewStore(db).MatchNames(ctx, release)
	if err != nil || len(names) != 1 || names[0].BasisOperationID != rematchOperation {
		t.Fatalf("替换依据后应仍有生效的名称对应：%+v，错误 = %v", names, err)
	}
	params.ReviewPlanID = plan.ID
	params.Provider = nameReviewProvider(func(context.Context, provider.Request) (provider.Stream, error) {
		reviewCalls++
		t.Fatal("名称依据失效后仍向模型发出了请求")
		return nil, nil
	})
	stale := run(params, runtime.EndReviewUnavailable)
	if reviewCalls != 1 || stale.Status != "pending" || stale.Items[0].Decision != "pending" ||
		stale.Review.Status != "unavailable" || len(stale.Review.Items) != 0 {
		t.Fatalf("失效依据应保留待定项且没有审查结论，调用次数 = %d，方案 = %+v，审查 = %+v", reviewCalls, stale, stale.Review)
	}
}

func assertNameAdoptionReview(t *testing.T, wire []byte, toolName, release, scanned, modeled, shown, matched string) string {
	t.Helper()
	type layer struct {
		Field          string `json:"field"`
		Layer          string `json:"layer"`
		Value          string `json:"value"`
		Source         string `json:"source"`
		Shown          bool   `json:"shown"`
		Valid          bool   `json:"valid"`
		ExternalSource string `json:"external_source"`
	}
	var got struct {
		Items    []map[string]any `json:"items"`
		Evidence []struct {
			ItemID string `json:"item_id"`
			Facts  struct {
				Targets []struct {
					Type, ID, Source string
					Revision         int64
					Data             struct {
						Change tool.Change `json:"musicbrainz_name_change"`
						Layers []layer     `json:"layers"`
					}
				} `json:"targets"`
			} `json:"facts"`
			Preview struct {
				Source string        `json:"source"`
				Data   []tool.Change `json:"data"`
			} `json:"preview"`
		} `json:"evidence"`
	}
	if err := json.Unmarshal(wire, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || len(got.Evidence) != 1 || len(got.Evidence[0].Facts.Targets) != 1 {
		t.Fatalf("名称采用应送审单项和单个发行目标：%s", wire)
	}
	itemID, ok := got.Items[0]["item_id"].(string)
	wantItem := map[string]any{"item_id": itemID, "tool": toolName, "revertible": true, "outcome": map[string]any{"kind": "adopt", "values": map[string]any{"source": "backend_resolved", "data": map[string]any{"current": shown, "next": matched, "source": "MusicBrainz", "field": "标题"}}}}
	if !ok || itemID == "" || !reflect.DeepEqual(got.Items[0], wantItem) {
		t.Errorf("名称采用方案项 = %+v，预期 %+v", got.Items[0], wantItem)
	}
	evidence := got.Evidence[0]
	target := evidence.Facts.Targets[0]
	if evidence.ItemID != itemID || target.Type != "release" || target.ID != release || target.Source != "catalog_read_summary" || target.Revision != 1 {
		t.Errorf("证据目标或版本不匹配：%s", wire)
	}
	change := tool.Change{Field: "title", Before: shown, After: matched}
	if target.Data.Change != change || evidence.Preview.Source != "backend_preview_untrusted_values" ||
		!reflect.DeepEqual(evidence.Preview.Data, []tool.Change{change}) {
		t.Errorf("目录名称变化与送审预览应为当前显示名到 MusicBrainz 对应名：%s", wire)
	}
	wantLayers := map[string]layer{
		"scan":     {Field: "title", Layer: "scan", Value: scanned, Source: "catalog_scan_untrusted", Valid: true},
		"model":    {Field: "title", Layer: "model", Value: modeled, Source: "catalog_model_untrusted", Valid: true},
		"manual":   {Field: "title", Layer: "manual", Value: shown, Source: "catalog_manual_untrusted", Valid: true, Shown: true},
		"external": {Field: "title", Layer: "external", Value: matched, Source: "catalog_external_untrusted", Valid: true, ExternalSource: "musicbrainz"},
	}
	for _, row := range target.Data.Layers {
		if want, ok := wantLayers[row.Layer]; !ok || row != want {
			t.Errorf("字段层 %s = %+v，预期 %+v", row.Layer, row, want)
		}
		delete(wantLayers, row.Layer)
	}
	if len(wantLayers) != 0 {
		t.Errorf("名称证据缺少字段层：%+v", wantLayers)
	}
	return itemID
}

func TestPostgreSQLStewardReviewArtistNameSource(t *testing.T) {
	db, _, _, _, artist := catalogToolFixture(t)
	ctx := t.Context()
	input := json.RawMessage(fmt.Sprintf(`{"artist_id":%q}`, artist))
	check := func(want string) {
		t.Helper()
		targets, err := ReadReviewTargets(ctx, catalog.NewStore(db), governance.NewStore(db), input)
		if err != nil || len(targets) != 1 || targets[0].Type != "artist" || targets[0].ID != artist {
			t.Fatalf("艺人审查目标 = %+v，错误 = %v", targets, err)
		}
		wire, err := json.Marshal(targets[0].Data)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			NameSource string `json:"name_source"`
		}
		if err := json.Unmarshal(wire, &got); err != nil {
			t.Fatal(err)
		}
		if got.NameSource != want {
			t.Errorf("艺人 name_source = %q，预期 %q，摘要 = %s", got.NameSource, want, wire)
		}
	}
	check("auto")
	if _, err := db.ExecContext(ctx, `INSERT INTO artist_overrides(artist_id,display_name) VALUES($1,'合成人工主名')`, artist); err != nil {
		t.Fatal(err)
	}
	check("manual")
}

type nameReviewProvider func(context.Context, provider.Request) (provider.Stream, error)

func (p nameReviewProvider) Stream(ctx context.Context, request provider.Request) (provider.Stream, error) {
	return p(ctx, request)
}

type nameReviewStream struct {
	events []provider.Event
}

func (s *nameReviewStream) Next() (provider.Event, error) {
	if len(s.events) == 0 {
		return provider.Event{}, io.EOF
	}
	event := s.events[0]
	s.events = s.events[1:]
	return event, nil
}

func (s *nameReviewStream) Close() error { return nil }
