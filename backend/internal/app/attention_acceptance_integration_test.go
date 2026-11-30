package app

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLAttentionReaderParity(t *testing.T) {
	f := newIssueEnvironment(t)
	app := f.application
	clean, _ := seedCorrectionRelease(t, app, f.rootID, "clean", "合成无问题")
	processing, _ := seedCorrectionRelease(t, app, f.rootID, "processing", "合成整理中")
	mustExec(t, app, `UPDATE release_field_decisions SET field_key='title',selected_value='"Album A"',
		candidates='["Album A","Album A Alt"]',reason='inconsistent_candidates' WHERE release_id=$1`, f.a)
	mustExec(t, app, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason)
		VALUES($1,'title','"合成整理中"','tag','medium','uncertain_apply','majority_v1','["合成整理中","另一个标题"]','inconsistent_candidates')`, processing)
	mustExec(t, app, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,model,result,finished_at)
		VALUES('synthetic-reader',ARRAY[$1::uuid],'synthetic','done','synthetic-model',jsonb_build_array(jsonb_build_object(
		'target',$1::text,'field','album','value','未通过核对的专辑名','accepted',false,'reason','quote_not_found')),now())`, f.b)
	testsupport.CompleteAttentionFixture(t, app.database, clean, f.a, f.b)
	seedUnidentifiedMetadataIssue(t, app, f.a)
	seedShelvedMetadataIssue(t, app, f.b)
	refreshFixtureLayers(t, app, processing)

	registry := tool.NewRegistry()
	for _, definition := range catalogtools.StewardTools(catalog.NewStore(app.database), f.store) {
		requireCurationOK(t, registry.Register(definition))
	}
	caller := tool.Caller{User: identity.User{ID: f.admin.id, Role: "admin"}}
	invoke := func(name string, arguments map[string]string, target any) {
		t.Helper()
		input, err := json.Marshal(arguments)
		requireCurationOK(t, err)
		result, err := registry.Invoke(t.Context(), caller, name, input)
		requireCurationOK(t, err)
		requireCurationOK(t, json.Unmarshal(result.Output, target))
	}

	type list struct {
		Items      []governance.IssueListItem
		Summary    governance.IssueSummary
		Pagination struct {
			Total int64
		}
	}
	type counts struct{ open, reviewed governance.IssueCounts }
	assertReads := func(t *testing.T, want map[string]counts, processingCount int64) {
		t.Helper()
		summary := governance.IssueSummary{Processing: processingCount}
		for _, count := range want {
			for _, state := range []struct {
				issues governance.IssueCounts
				totals *governance.IssueSummaryCounts
			}{{count.open, &summary.Open}, {count.reviewed, &summary.Reviewed}} {
				if state.issues.Fields+state.issues.Grouping+state.issues.MissingTracks+state.issues.Unidentified+state.issues.CorrectionShelved > 0 {
					state.totals.All++
				}
				if state.issues.Fields > 0 {
					state.totals.Fields++
				}
				if state.issues.Uncertain > 0 {
					state.totals.Uncertain++
				}
				if state.issues.ModelRejected > 0 {
					state.totals.ModelRejected++
				}
				if state.issues.Grouping > 0 {
					state.totals.Grouping++
				}
				if state.issues.MissingTracks > 0 {
					state.totals.MissingTracks++
				}
				if state.issues.Unidentified > 0 {
					state.totals.Unidentified++
				}
				if state.issues.CorrectionShelved > 0 {
					state.totals.CorrectionShelved++
				}
			}
		}

		var summaries releaseListResponse
		getJSON(t, app, &f.admin, "/api/v1/releases", &summaries)
		attention := make(map[string]int64)
		for _, release := range summaries.Items {
			attention[release.ID] = release.AttentionCount
		}
		if len(attention) != len(want) {
			t.Errorf("发行列表显示 %d 个版本，期望 %d", len(attention), len(want))
		}
		var required releaseListResponse
		getJSON(t, app, &f.admin, "/api/v1/releases?attention=required", &required)
		if int64(len(required.Items)) != summary.Open.All || required.Pagination.Total != summary.Open.All {
			t.Errorf("需要关注筛选返回 %d/%d 个版本，期望 %d", len(required.Items), required.Pagination.Total, summary.Open.All)
		}
		for _, release := range required.Items {
			if count := attention[release.ID]; count == 0 || release.AttentionCount != count {
				t.Errorf("需要关注筛选中发行 %s 的计数为 %d，完整列表中为 %d", release.ID, release.AttentionCount, count)
			}
		}
		for id, count := range want {
			var httpDetail, stewardDetail governance.ReleaseIssues
			getJSON(t, app, &f.admin, "/api/v1/releases/"+id+"/issues", &httpDetail)
			invoke("get_release_issues", map[string]string{"id": id}, &stewardDetail)
			if stewardDetail.Unidentified != nil && stewardDetail.Unidentified.Review != nil &&
				stewardDetail.Unidentified.Review.Reviewer != (governance.Reviewer{}) {
				t.Errorf("管家输出泄露识别不了的核对人：%+v", stewardDetail.Unidentified.Review)
			}
			if stewardDetail.CorrectionShelved != nil && stewardDetail.CorrectionShelved.Review != nil &&
				stewardDetail.CorrectionShelved.Review.Reviewer != (governance.Reviewer{}) {
				t.Errorf("管家输出泄露修正搁置的核对人：%+v", stewardDetail.CorrectionShelved.Review)
			}
			for _, detail := range []*governance.ReleaseIssues{&httpDetail, &stewardDetail} {
				var got counts
				for i := range detail.Fields {
					field := &detail.Fields[i]
					state := &got.open
					if field.Status == governance.IssueStatusReviewed {
						state = &got.reviewed
					}
					state.Fields++
					switch field.Kind {
					case "uncertain":
						state.Uncertain++
					case "model_rejected":
						state.ModelRejected++
					default:
						t.Errorf("意外的字段关注项种类 %q", field.Kind)
					}
					// 两个入口都返回核对依据。管家依据中屏蔽来源目录；比较实际 JSON 内容。
					var evidence any
					requireCurationOK(t, json.Unmarshal(field.Evidence, &evidence))
					if detail == &httpDetail {
						tool.RedactPaths(evidence, "**.directory_key", "**.directory_id", "**.directory", "**.path", "**.cue")
					}
					raw, err := json.Marshal(evidence)
					requireCurationOK(t, err)
					field.Evidence = raw
					if field.Review != nil {
						field.Review.Reviewer = governance.Reviewer{}
					}
				}
				if group := detail.Grouping; group != nil {
					if group.Status == governance.IssueStatusOpen {
						got.open.Grouping++
					} else {
						got.reviewed.Grouping++
					}
					if group.Review != nil {
						group.Review.Reviewer = governance.Reviewer{}
					}
				}
				if missing := detail.MissingTracks; missing != nil {
					for _, track := range missing.Tracks {
						if track.Reviewed {
							got.reviewed.MissingTracks++
						} else {
							got.open.MissingTracks++
						}
					}
					if missing.Review != nil {
						missing.Review.Reviewer = governance.Reviewer{}
					}
				}
				if unidentified := detail.Unidentified; unidentified != nil {
					if unidentified.Status == governance.IssueStatusOpen {
						got.open.Unidentified++
					} else {
						got.reviewed.Unidentified++
					}
					if unidentified.Review != nil {
						unidentified.Review.Reviewer = governance.Reviewer{}
					}
				}
				if shelved := detail.CorrectionShelved; shelved != nil {
					if detail == &httpDetail {
						for i := range shelved.Scopes {
							shelved.Scopes[i].DirectoryKey = "[redacted]"
						}
					}
					if shelved.Status == governance.IssueStatusOpen {
						got.open.CorrectionShelved++
					} else {
						got.reviewed.CorrectionShelved++
					}
					if shelved.Review != nil {
						shelved.Review.Reviewer = governance.Reviewer{}
					}
				}
				total := count.open.Fields + count.open.Grouping + count.open.MissingTracks + count.open.Unidentified + count.open.CorrectionShelved
				if n, exists := attention[id]; !exists || n != total || detail.Release.AttentionCount != total || detail.ReleaseID != id || got != count {
					t.Errorf("发行 %s 列表 attention_count=%d，问题详情 %d / %+v，期望 %d / %+v", id, n, detail.Release.AttentionCount, got, total, count)
				}
			}
			if !reflect.DeepEqual(httpDetail, stewardDetail) {
				t.Errorf("发行 %s 的元数据详情和管家问题不一致：%+v / %+v", id, httpDetail, stewardDetail)
			}
		}

		for _, status := range []string{"open", "reviewed"} {
			for _, category := range []string{"", "fields", "grouping", "missing_tracks", "unidentified", "correction_shelved"} {
				path := "/api/v1/release-issues?status=" + status
				args := map[string]string{"status": status}
				if category != "" {
					path += "&category=" + category
					args["category"] = category
				}
				wantItems := make(map[string]counts)
				for id, count := range want {
					filter := count.open
					if status == "reviewed" {
						filter = count.reviewed
					}
					if category == "" && filter != (governance.IssueCounts{}) ||
						category == "fields" && filter.Fields > 0 ||
						category == "grouping" && filter.Grouping > 0 ||
						category == "missing_tracks" && filter.MissingTracks > 0 ||
						category == "unidentified" && filter.Unidentified > 0 ||
						category == "correction_shelved" && filter.CorrectionShelved > 0 {
						wantItems[id] = count
					}
				}

				var httpList, stewardList list
				getJSON(t, app, &f.admin, path, &httpList)
				invoke("list_release_issues", args, &stewardList)
				for _, item := range stewardList.Items {
					for _, directory := range []string{"synthetic-reader", "a-scope", "z-scope"} {
						if bytes.Contains(item.Issues, []byte(directory)) {
							t.Errorf("管家问题列表包含目录标识 %q", directory)
						}
					}
				}
				for _, result := range []list{httpList, stewardList} {
					items := make(map[string]counts)
					for _, item := range result.Items {
						id := item.Release.ID
						items[id] = counts{item.Open, item.Reviewed}
						if item.Release.AttentionCount != attention[id] {
							t.Errorf("%s/%s 的发行 %s 问题列表计数 %d，发行摘要计数 %d", status, category, id, item.Release.AttentionCount, attention[id])
						}
					}
					if result.Summary != summary || result.Pagination.Total != int64(len(wantItems)) ||
						len(result.Items) != len(wantItems) || !maps.Equal(items, wantItems) {
						t.Errorf("%s/%s 列表总数 %d、条目 %v、筛选计数 %+v，期望 %d、%v、%+v",
							status, category, result.Pagination.Total, items, result.Summary, len(wantItems), wantItems, summary)
					}
				}
			}
		}
	}

	want := map[string]counts{
		f.a:        {open: governance.IssueCounts{Fields: 1, Uncertain: 1, Grouping: 1, MissingTracks: 1, Unidentified: 1}},
		f.b:        {open: governance.IssueCounts{Fields: 3, Uncertain: 2, ModelRejected: 1, CorrectionShelved: 1}},
		clean:      {},
		processing: {},
	}
	t.Run("open_and_processing", func(t *testing.T) { assertReads(t, want, 1) })
	for _, review := range []struct{ id, issue string }{
		{f.a, "grouping"}, {f.a, "missing_tracks"}, {f.a, "unidentified"}, {f.b, "model_rejected:title"}, {f.b, "correction_shelved"},
	} {
		var detail governance.ReleaseIssues
		getJSON(t, app, &f.admin, "/api/v1/releases/"+review.id+"/issues", &detail)
		response := f.postReview(t, &f.admin, review.id, uuid.New(), reviewBody(detail.Revision, review.issue, f.token(t, review.id, review.issue)))
		if response.Code != http.StatusOK {
			t.Fatalf("核对 %s 返回 HTTP %d：%s", review.issue, response.Code, response.Body)
		}
	}
	want[f.a] = counts{open: governance.IssueCounts{Fields: 1, Uncertain: 1}, reviewed: governance.IssueCounts{Grouping: 1, MissingTracks: 1, Unidentified: 1}}
	want[f.b] = counts{open: governance.IssueCounts{Fields: 2, Uncertain: 2}, reviewed: governance.IssueCounts{Fields: 1, ModelRejected: 1, CorrectionShelved: 1}}
	testsupport.CompleteAttentionFixture(t, app.database, processing)
	want[processing] = counts{open: governance.IssueCounts{Fields: 1, Uncertain: 1}}
	t.Run("open_and_reviewed", func(t *testing.T) { assertReads(t, want, 0) })

	var detail governance.ReleaseIssues
	getJSON(t, app, &f.admin, "/api/v1/releases/"+f.a+"/issues", &detail)
	const titleIssue = "uncertain:title"
	response := f.postReview(t, &f.admin, f.a, uuid.New(), reviewBody(detail.Revision, titleIssue, f.token(t, f.a, titleIssue)))
	if response.Code != http.StatusOK {
		t.Fatalf("核对 %s 返回 HTTP %d：%s", titleIssue, response.Code, response.Body)
	}
	want[f.a] = counts{reviewed: governance.IssueCounts{Fields: 1, Uncertain: 1, Grouping: 1, MissingTracks: 1, Unidentified: 1}}
	t.Run("reviewed_only", func(t *testing.T) { assertReads(t, want, 0) })
}
