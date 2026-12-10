package app

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func seedUnidentifiedMetadataIssue(t *testing.T, app *integrationTestApplication, id string) {
	t.Helper()
	mustExec(t, app, `UPDATE curation_work_states SET status='done',
		result='{"mode":"album","method":"","conflicts":["insufficient_evidence"]}'
		WHERE subject='release' AND target_id=$1`, id)
}

func seedShelvedMetadataIssue(t *testing.T, app *integrationTestApplication, id string) {
	t.Helper()
	mustExec(t, app, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,last_error,attempts,model)
		VALUES ('z-scope',ARRAY[$1::uuid],'synthetic-z','shelved','missing_row',3,'synthetic-model'),
		       ('a-scope',ARRAY[$1::uuid],'synthetic-a','shelved',NULL,2,NULL)`, id)
}

func TestPostgreSQLMetadataIssueReviewAndFilters(t *testing.T) {
	e := newIssueEnvironment(t)
	app, id := e.application, e.a
	seedUnidentifiedMetadataIssue(t, app, id)
	seedShelvedMetadataIssue(t, app, id)
	mustExec(t, app, `UPDATE curation_settings SET model='synthetic-model' WHERE id=1`)
	mustExec(t, app, `SELECT catalog_refresh_attention_page()`)
	read := func() governance.ReleaseIssues {
		t.Helper()
		var detail governance.ReleaseIssues
		getJSON(t, app, &e.admin, "/api/v1/releases/"+id+"/issues", &detail)
		return detail
	}
	detail := read()
	if detail.Unidentified == nil || detail.Unidentified.Mode != "album" || detail.Unidentified.Method != "" ||
		detail.CorrectionShelved == nil || detail.Grouping == nil || detail.MissingTracks == nil ||
		len(detail.Fields) != 1 || detail.Release.AttentionCount != 5 || e.attention(t, id) != 5 {
		t.Fatalf("新问题应与原有字段、归组、缺失并存：%+v", detail)
	}
	scopes := detail.CorrectionShelved.Scopes
	if len(scopes) != 2 || scopes[0].DirectoryKey != "a-scope" || scopes[0].LastError != nil || scopes[0].Model != nil ||
		scopes[0].Attempts != 2 || scopes[1].DirectoryKey != "z-scope" || scopes[1].Attempts != 3 ||
		scopes[1].LastError == nil || *scopes[1].LastError != "missing_row" || scopes[1].Model == nil || *scopes[1].Model != "synthetic-model" {
		t.Fatalf("搁置范围的顺序或依据有误：%+v", scopes)
	}

	for _, issue := range []string{"unidentified", "correction_shelved"} {
		t.Run(issue, func(t *testing.T) {
			readReview := func() (governance.ReleaseIssueReview, int64) {
				t.Helper()
				d := read()
				if d.Unidentified == nil || d.CorrectionShelved == nil {
					t.Fatalf("详情缺少发行级问题：%+v", d)
				}
				if issue == "unidentified" {
					return d.Unidentified.ReleaseIssueReview, d.Revision
				}
				return d.CorrectionShelved.ReleaseIssueReview, d.Revision
			}
			list := func(status string, page int, wantTotal, wantAttention int64) {
				t.Helper()
				var result struct {
					Items      []governance.IssueListItem
					Pagination struct{ Total int64 }
					Summary    governance.IssueSummary
				}
				query := "?status=" + status + "&category=" + issue + "&page_size=1"
				if page == 2 {
					query += "&page=2"
				}
				getJSON(t, app, &e.admin, "/api/v1/release-issues"+query, &result)
				wantItems := 0
				if page == 1 && wantTotal > 0 {
					wantItems = 1
				}
				if result.Pagination.Total != wantTotal || len(result.Items) != wantItems ||
					result.Summary.Open.Fields != 1 || result.Summary.Reviewed.Fields != 0 {
					t.Fatalf("筛选 %s 页 %d：%+v", status, page, result)
				}
				open, reviewed := result.Summary.Open.Unidentified, result.Summary.Reviewed.Unidentified
				if issue == "correction_shelved" {
					open, reviewed = result.Summary.Open.CorrectionShelved, result.Summary.Reviewed.CorrectionShelved
				}
				if open+reviewed != 1 || (status == "open" && open != wantTotal) || (status == "reviewed" && reviewed != wantTotal) {
					t.Fatalf("筛选汇总与状态不符：%+v", result.Summary)
				}
				if wantItems == 1 {
					row := result.Items[0]
					if row.Release.ID != id || row.Release.AttentionCount != wantAttention || row.Open.Fields != 1 ||
						row.Open.Unidentified+row.Reviewed.Unidentified != 1 ||
						row.Open.CorrectionShelved+row.Reviewed.CorrectionShelved != 1 {
						t.Fatalf("发行计数与详情不符：%+v", row)
					}
				}
			}
			post := func(key string, body any) governance.IssueReviewResult {
				t.Helper()
				r := e.postReview(t, &e.admin, id, key, body)
				var result governance.IssueReviewResult
				if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil || r.Code != http.StatusOK || result.Issue != issue || result.OperationID == "" {
					t.Fatalf("核对响应 HTTP %d：%s，解析错误 %v", r.Code, r.Body, err)
				}
				return result
			}
			revert := func(op string) {
				t.Helper()
				r := app.request(t, http.MethodPost, revertPath(op), nil, &e.admin, idempotencyHeader(uuid.New()))
				if r.Code != http.StatusOK {
					t.Fatalf("撤销 HTTP %d：%s", r.Code, r.Body)
				}
			}
			change := func() {
				t.Helper()
				if issue == "unidentified" {
					mustExec(t, app, `UPDATE curation_work_states SET result=result||'{"method":"barcode"}'
						WHERE subject='release' AND target_id=$1`, id)
				} else {
					mustExec(t, app, `UPDATE curation_correction_scopes SET last_error='quote_not_found' WHERE directory_key='z-scope'`)
				}
			}

			list("open", 1, 1, 5)
			list("open", 2, 1, 5)
			before, rev := readReview()
			if before.Basis == "" || before.Status != "open" || before.Review != nil {
				t.Fatalf("核对前状态：%+v", before)
			}
			body, key := reviewBody(rev, issue, before.Basis), uuid.New()
			reviewed := post(key, body)
			if !reviewed.Reviewed || reviewed.Revision != rev+1 || post(key, body) != reviewed {
				t.Fatalf("核对或同键重放结果有误：%+v", reviewed)
			}
			requireAPIError(t, e.postReview(t, &e.admin, id, uuid.New(), body), http.StatusConflict, "revision_conflict")
			refreshFixtureLayers(t, app, id)
			after, rev := readReview()
			if after.Basis != before.Basis || after.Status != "reviewed" || after.Review == nil ||
				after.Review.OperationID != reviewed.OperationID || after.Review.Reviewer.ID != e.admin.id || e.attention(t, id) != 4 {
				t.Fatalf("同依据重算改变了核对状态：%+v", after)
			}
			list("open", 1, 0, 4)
			list("reviewed", 1, 1, 4)

			unreviewed := post(uuid.New(), unreviewBody(rev, issue))
			if current, _ := readReview(); unreviewed.Reviewed || current.Status != "open" || current.Review != nil {
				t.Fatalf("取消核对后应重新开放：%+v", current)
			}
			revert(unreviewed.OperationID)
			if restored, _ := readReview(); restored.Review == nil || restored.Review.OperationID != reviewed.OperationID {
				t.Fatalf("撤销取消核对未恢复原核对：%+v", restored)
			}
			change()
			changed, rev := readReview()
			if changed.Basis == before.Basis || changed.Status != "open" || e.attention(t, id) != 5 {
				t.Fatalf("原状态下更新依据应重新开放：%+v", changed)
			}
			requireAPIError(t, e.postReview(t, &e.admin, id, uuid.New(), reviewBody(rev, issue, before.Basis)),
				http.StatusConflict, "issue_changed")
			revert(post(uuid.New(), reviewBody(rev, issue, changed.Basis)).OperationID)
			if current, _ := readReview(); current.Status != "open" || current.Basis != changed.Basis {
				t.Fatalf("撤销新核对后应恢复过期依据：%+v", current)
			}
		})
	}

	beforeMode := read()
	effect := e.postReview(t, &e.admin, id, uuid.New(), reviewBody(beforeMode.Revision, "unidentified", beforeMode.Unidentified.Basis))
	if effect.Code != http.StatusOK {
		t.Fatalf("核对 HTTP %d：%s", effect.Code, effect.Body)
	}
	mustExec(t, app, `UPDATE curation_work_states SET result=result||'{"mode":"single"}'
		WHERE subject='release' AND target_id=$1`, id)
	if changed := read().Unidentified; changed == nil || changed.Mode != "single" ||
		changed.Status != "open" || changed.Basis == beforeMode.Unidentified.Basis {
		t.Fatalf("识别方式变化后应重新提醒：%+v", changed)
	}

	mustExec(t, app, `UPDATE curation_work_states SET result=result||'{"conflicts":["suppressed"]}'
		WHERE subject='release' AND target_id=$1`, id)
	if current := read(); current.Unidentified != nil || current.Grouping == nil || current.MissingTracks == nil || current.Release.AttentionCount != 4 {
		t.Fatalf("没有证据不足冲突的 done 应只移除识别不了：%+v", current)
	}
}

func TestPostgreSQLMetadataIssueCorrectionRetry(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	f.enable(t)
	id, _ := seedCorrectionRelease(t, app, f.rootID, "合成搁置重试目录", "合成搁置重试专辑")
	projectCorrections(t, app, id)
	testsupport.PendingArtworkFixture(t, app.database, id)
	testsupport.CompleteAttentionFixture(t, app.database, id)
	mustExec(t, app, `UPDATE curation_settings SET model='synthetic-model' WHERE id=1`)
	mustExec(t, app, `INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason)
		VALUES($1,'same_dir_split','organizer_v2','["synthetic/01.flac","synthetic/02.flac"]','same_directory_conflict')`, id)
	mustExec(t, app, `UPDATE curation_correction_scopes SET status='shelved',attempts=3,last_error='missing_row'
		WHERE release_ids @> ARRAY[$1::uuid]`, id)
	read := func(wantShelved, wantGrouping bool, wantCount int64) {
		t.Helper()
		var got governance.ReleaseIssues
		getJSON(t, app, &f.admin, "/api/v1/releases/"+id+"/issues", &got)
		if (got.CorrectionShelved != nil) != wantShelved || (got.Grouping != nil) != wantGrouping || got.Release.AttentionCount != wantCount {
			t.Fatalf("修正状态对应的问题和计数有误：%+v", got)
		}
	}
	read(true, true, 2)
	key := uuid.New()
	for range 2 {
		reply := correctionOK(t, correctionPost(t, f, curationBase+"/releases/"+id+"/correction", key, nil))
		if reply["count"] != float64(1) {
			t.Fatalf("搁置重试应排队一个范围：%v", reply)
		}
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid]
		AND status='waiting' AND attempts=0 AND last_error IS NULL`, id)
	read(false, false, 0)
	run, item := claimCorrection(t, f.writer)
	read(false, false, 0)
	batch := f.batch(t, "model")
	completeCorrection(t, f, run, batch, item)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid] AND status='done'`, id)
	read(false, true, 1)
}
