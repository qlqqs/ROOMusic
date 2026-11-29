package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const chainedReviewReleaseTitle = "合成核对专辑"

type chainedReviewIssue struct {
	key, target string
}

func newChainedIssueReviewAPI(t *testing.T, mode string, discs int) (*c7API, string, []chainedReviewIssue) {
	t.Helper()
	base := &c6API{apiFixture: newAPIFixture(t)}
	f := &c7API{c6API: base, protocol: "openai", risk: "low", decisions: []string{"approved"}}
	f.store.WithOperationLookup(c6OperationLookup)
	for _, definition := range governancetools.StewardTools(f.db, nil) {
		if definition.Name != "review_release_issue" {
			continue
		}
		handler := definition.Handler
		definition.Handler = func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			if caller.ReviewID != "" {
				ctx = operations.WithReviewOrigin(ctx, caller.ReviewID, caller.ReviewDecision)
			}
			return handler(ctx, caller, raw)
		}
		if err := f.registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}

	root, group, release := uuid.New(), uuid.New(), uuid.New()
	f.groups, f.releases = []string{group}, []string{release}
	c6SQL(t, base, `INSERT INTO library_roots(id,path) VALUES($1,'/synthetic-plan-reviews')`, root)
	c6SQL(t, base, `INSERT INTO release_groups(id) VALUES($1)`, group)
	c6SQL(t, base, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		VALUES($1,$2,$3,'合成艺人',$4,'album','album','ordinary_directory')`, release, group, chainedReviewReleaseTitle, root)
	c6SQL(t, base, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id)
		VALUES($1,'title',to_jsonb($2::text),'tag','high','auto_apply','synthetic')`, release, chainedReviewReleaseTitle)
	const tracks = 6
	var issues []chainedReviewIssue
	for disc := 1; disc <= discs; disc++ {
		medium := uuid.New()
		c6SQL(t, base, `INSERT INTO media(id,release_id,position) VALUES($1,$2,$3)`, medium, release, disc)
		for position := 1; position <= tracks/discs; position++ {
			trackID := uuid.New()
			trackTitle := fmt.Sprintf("合成曲目%d", len(issues)+1)
			c6SQL(t, base, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
				VALUES($1,$2,$3,$4,'合成艺人',$5,$6,$7,'present',now(),'physical')`,
				trackID, medium, position, trackTitle, disc, root, fmt.Sprintf("album/%d-%d.flac", disc, position))
			number := fmt.Sprint(position)
			if discs > 1 {
				number = fmt.Sprintf("%d-%d", disc, position)
			}
			issues = append(issues, chainedReviewIssue{
				key:    "model_external_mismatch:" + trackID + ":title",
				target: chainedReviewReleaseTitle + " · " + number + " " + trackTitle,
			})
		}
	}
	ctx := t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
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
	// 预置扫描后的待核对投影，令牌、状态和操作记录由真实读写路径生成。
	c6SQL(t, base, `INSERT INTO catalog_attention_items(release_id,track_id,field,kind,basis)
		SELECT m.release_id,t.id,'title','model_external_mismatch',jsonb_build_object('reason','model_external_mismatch','shown',t.title)
		FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1`, release)
	detail, err := governance.NewStore(f.db).LoadReleaseIssues(ctx, release)
	if err != nil || detail.Release.Title != chainedReviewReleaseTitle || detail.Release.MediumCount != int64(discs) ||
		detail.Revision != 1 || len(detail.Fields) != tracks {
		t.Fatalf("合成发行的初始问题不符，详情=%+v，错误=%v", detail, err)
	}
	fields := make(map[string]governance.FieldIssue, tracks)
	for _, field := range detail.Fields {
		fields[field.Issue] = field
	}
	for _, issue := range issues {
		field := fields[issue.key]
		if field.Status != governance.IssueStatusOpen || field.Basis == nil || *field.Basis == "" {
			t.Fatalf("问题 %s 缺少待核对依据，详情=%+v", issue.key, field)
		}
		f.calls = append(f.calls, c6Call{"review_release_issue", map[string]any{
			"release_id": release, "expected_revision": detail.Revision, "issue": issue.key,
			"action": "review", "basis_token": *field.Basis,
		}})
	}

	c7Round2Endpoint(t, f, f.serveModel)
	w := f.request("admin", "POST", "me/steward/conversations", map[string]string{"mode": mode})
	apiStatus(t, w, 201, "")
	var conversation conversationResponse
	if err := json.Unmarshal(w.Body.Bytes(), &conversation); err != nil {
		t.Fatal(err)
	}
	return f, conversation.ID, issues
}

func TestPostgreSQLStewardHTTPChainedIssueReviews(t *testing.T) {
	for _, tc := range []struct {
		name, mode    string
		discs         int
		externalWrite bool
	}{
		{name: "assistant", mode: "assistant", discs: 1},
		{name: "steward", mode: "steward", discs: 2},
		{name: "external_write", mode: "assistant", discs: 1, externalWrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, conversation, issues := newChainedIssueReviewAPI(t, tc.mode, tc.discs)
			ctx := t.Context()
			release := f.releases[0]
			store := &c7MutateReviewStore{Store: f.store}
			wantSucceeded, wantRevision := len(issues), int64(1+len(issues))
			const externalRequestID = "external-issue-review"
			if tc.externalWrite {
				wantSucceeded, wantRevision = 1, 3
				// 首项提交后用独立的治理操作取消该核对，制造版本 2→3 的外部写入。
				store.afterItem = func(item runtime.PlanItem) error {
					if item.Position != 0 {
						return nil
					}
					request := governance.IssueReviewRequest{
						ReleaseID: release, ExpectedRevision: 2, Issue: issues[0].key, Action: governance.IssueUnreview,
					}
					_, err := operations.Run(ctx, f.db, operations.Spec{
						ActorID: f.users["admin"], Type: operations.TypeReleaseIssueReview, Key: uuid.New(),
						Fingerprint: request.Fingerprint(), RequestID: externalRequestID,
					}, governance.IssueReviewExecutor(request))
					return err
				}
			}
			runner := runtime.NewRunner(store, f.registry, f.api.logger).WithReviewEvidence(
				func(ctx context.Context, _ tool.Caller, item runtime.PlanItem) (runtime.ReviewEvidenceFacts, error) {
					targets, err := catalogtools.ReadReviewTargets(ctx, catalog.NewStore(f.db), governance.NewStore(f.db), item.Input)
					if err != nil {
						return runtime.ReviewEvidenceFacts{}, err
					}
					page, err := operations.List(ctx, f.db, operations.ListParams{
						Targets: []operations.Target{{Type: operations.TargetRelease, ID: release}}, Page: 1, PageSize: 20,
					})
					if err != nil {
						return runtime.ReviewEvidenceFacts{}, err
					}
					raw, err := json.Marshal(targets)
					return runtime.ReviewEvidenceFacts{Targets: raw, RecentOperationCount: len(page.Items)}, err
				})
			f.replaceRunner(runner)

			if tc.mode == "steward" {
				w := f.send("admin", conversation)
				assertDone(t, w, runtime.EndCompleted)
				f.assertReviewWire(t, 1, "synthetic-model")
			} else {
				plan := f.plan(t, "admin", conversation)
				assertChainedIssuePreviews(t, plan, issues)
				if got := f.count(t); got != 0 {
					t.Fatalf("批准前操作数 = %d，期望 0", got)
				}
				var accepted []string
				for _, item := range plan.Items {
					accepted = append(accepted, item.ID)
				}
				w := f.decision("admin", conversation, plan, accepted, nil)
				assertDone(t, w, runtime.EndCompleted)
			}

			plan := f.latest(t, "admin", conversation)
			assertChainedIssuePreviews(t, plan, issues)
			if plan.Status != "applied" {
				t.Errorf("方案状态 = %s，期望 applied", plan.Status)
			}
			wantOrigin := operations.Origin{Source: tool.SourceChat, ConversationID: conversation, PlanID: plan.ID, Mode: tc.mode}
			if tc.mode == "steward" {
				if plan.Review == nil || plan.Review.Status != "completed" || len(plan.Review.Items) != len(issues) {
					t.Fatalf("审查未完成，结果=%+v", plan.Review)
				}
				wantOrigin.ReviewID, wantOrigin.ReviewDecision = plan.Review.ID, "approved"
				for _, item := range plan.Review.Items {
					if item.Decision != "approved" {
						t.Errorf("审查项 %s 的结论 = %s，期望 approved", item.ItemID, item.Decision)
					}
				}
			}
			for position, item := range plan.Items {
				var input governanceIssueReviewInput
				if err := json.Unmarshal(item.Input, &input); err != nil || input.ExpectedRevision != 1 ||
					input.ReleaseID != release || input.Issue != issues[position].key ||
					input.Action != "review" || input.BasisToken != f.calls[position].input["basis_token"] {
					t.Errorf("第 %d 项持久化输入 = %s，错误=%v", position, item.Input, err)
				}
				if position < wantSucceeded {
					assertChainedIssueOperation(t, f, item, release, issues[position].key, int64(1+position), wantOrigin)
					continue
				}
				var failure struct {
					Code string `json:"code"`
				}
				if err := json.Unmarshal(item.Result, &failure); err != nil || failure.Code != "revision_conflict" || item.OperationID != nil {
					t.Errorf("第 %d 项应冲突且无操作记录，实际结果=%s，操作=%v，错误=%v", position, item.Result, item.OperationID, err)
				}
			}
			wantTotal := wantSucceeded
			if tc.externalWrite {
				wantTotal++
				var externalOperationID string
				if err := f.db.QueryRowContext(ctx, `SELECT id::text FROM operations WHERE request_id=$1 AND origin->>'plan_id' IS NULL`, externalRequestID).Scan(&externalOperationID); err != nil {
					t.Fatalf("读取外部操作 ID：%v", err)
				}
				record, err := operations.Load(ctx, f.db, externalOperationID)
				if err != nil || record.ExpectedRevision != 2 || record.ResultRevision != 3 || record.TargetID != release {
					t.Errorf("外部操作记录 = %+v，错误=%v", record, err)
				}
			}
			if got := f.count(t); got != wantTotal {
				t.Errorf("操作总数 = %d，期望 %d", got, wantTotal)
			}
			detail, err := governance.NewStore(f.db).LoadReleaseIssues(ctx, release)
			if err != nil || detail.Revision != wantRevision || len(detail.Fields) != len(issues) {
				t.Fatalf("最终发行版本 = %d，期望 %d，问题数=%d，错误=%v", detail.Revision, wantRevision, len(detail.Fields), err)
			}
			reviewIDs := make(map[string]string, len(detail.Fields))
			for _, field := range detail.Fields {
				if field.Status == governance.IssueStatusReviewed && field.Review != nil {
					reviewIDs[field.Issue] = field.Review.OperationID
				}
			}
			if tc.externalWrite && len(reviewIDs) != 0 {
				t.Errorf("外部取消核对后仍有已核对问题，核对记录=%v", reviewIDs)
			}
			if !tc.externalWrite {
				for position, item := range plan.Items {
					if item.OperationID != nil && reviewIDs[issues[position].key] != *item.OperationID {
						t.Errorf("第 %d 项的核对记录 = %q，期望 %q", position, reviewIDs[issues[position].key], *item.OperationID)
					}
				}
			}
		})
	}
}

type governanceIssueReviewInput struct {
	ReleaseID        string `json:"release_id"`
	Issue            string `json:"issue"`
	ExpectedRevision int64  `json:"expected_revision"`
	Action           string `json:"action"`
	BasisToken       string `json:"basis_token"`
}

func assertChainedIssuePreviews(t *testing.T, plan runtime.Plan, issues []chainedReviewIssue) {
	t.Helper()
	if len(plan.Items) != len(issues) {
		t.Fatalf("方案项数 = %d，期望 %d，方案=%+v", len(plan.Items), len(issues), plan)
	}
	for i, item := range plan.Items {
		if item.Tool != "review_release_issue" || item.Target != issues[i].target || len(item.Changes) != 1 {
			t.Errorf("第 %d 项预览 = %s %q %v，期望 review_release_issue %q 和一项变更", i, item.Tool, item.Target, item.Changes, issues[i].target)
			continue
		}
		change := item.Changes[0]
		if change.Field != issues[i].key || change.Before != "未核对" || change.After != "已核对" {
			t.Errorf("第 %d 项预览变更 = %+v，期望 %s 从未核对到已核对", i, change, issues[i].key)
		}
	}
}

func assertChainedIssueOperation(t *testing.T, f *c7API, item runtime.PlanItem, release, issue string, before int64, wantOrigin operations.Origin) {
	t.Helper()
	var result governance.IssueReviewResult
	if err := json.Unmarshal(item.Result, &result); err != nil || item.Decision != "accepted" || item.OperationID == nil ||
		result.OperationID != *item.OperationID || result.ReleaseID != release || result.Issue != issue ||
		!result.Reviewed || result.Revision != before+1 {
		t.Errorf("第 %d 项应核对成功并递增至版本 %d，实际决定=%s，结果=%s，错误=%v", item.Position, before+1, item.Decision, item.Result, err)
		return
	}
	record, err := operations.Load(t.Context(), f.db, result.OperationID)
	if err != nil {
		t.Errorf("第 %d 项读取操作记录失败：%v", item.Position, err)
		return
	}
	var origin operations.Origin
	if err := json.Unmarshal(record.Origin, &origin); err != nil || origin != wantOrigin ||
		record.Type != operations.TypeReleaseIssueReview || record.TargetType != operations.TargetRelease ||
		record.TargetID != release || record.ActorID != f.users["admin"] ||
		record.ExpectedRevision != before || record.ResultRevision != before+1 {
		t.Errorf("第 %d 项操作记录 = %+v，来源=%+v，期望版本 %d→%d、来源 %+v，错误=%v", item.Position, record, origin, before, before+1, wantOrigin, err)
	}
}
