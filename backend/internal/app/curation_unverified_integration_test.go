package app

import (
	"net/http"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLModelUnverifiedReviewActions(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	batch := f.batch(t, "model")
	const suggested = "模型建议专辑"
	const scanned = "扫描专辑"
	releases := make(map[string]string)
	for _, action := range []string{"保留", "改正", "撤回"} {
		release, _ := seedCorrectionRelease(t, app, f.rootID, "合成"+action, scanned)
		releases[action] = release
		projectCorrections(t, app, release)
		run, item := claimCorrection(t, f.writer)
		bad := correctionPathAlbum(item.Releases[0])
		bad.Value, bad.Source.Quote = suggested, "不存在的引文"
		completeCorrection(t, f, run, batch, item, bad)
		testsupport.PendingArtworkFixture(t, app.database, release)
		testsupport.CompleteAttentionFixture(t, app.database, release)
	}
	assertList := func(status string, open, reviewed int64, want ...string) {
		t.Helper()
		var list struct {
			Items      []governance.IssueListItem
			Summary    governance.IssueSummary
			Pagination struct{ Total int }
		}
		getJSON(t, app, &f.admin, "/api/v1/release-issues?category=model_unverified&status="+status, &list)
		if list.Pagination.Total != len(want) || len(list.Items) != len(want) ||
			list.Summary.Open.ModelUnverified != open || list.Summary.Reviewed.ModelUnverified != reviewed {
			t.Fatalf("待核实筛选 %s 得到 %+v，期望待处理 %d、已核对 %d、命中 %v", status, list, open, reviewed, want)
		}
		for _, item := range list.Items {
			if !slices.Contains(want, item.Release.ID) ||
				(status == "open" && (item.Open.ModelUnverified != 1 || item.Release.AttentionCount != 1)) ||
				(status == "reviewed" && (item.Reviewed.ModelUnverified != 1 || item.Release.AttentionCount != 0)) {
				t.Errorf("待核实列表计数有误：%+v", item)
			}
		}
	}
	assertTitle := func(release, display, evidence string) {
		t.Helper()
		var detail catalog.ReleaseDetail
		getJSON(t, app, &f.ordinary, "/api/v1/releases/"+release, &detail)
		got, err := catalog.LoadCurationEvidence(t.Context(), app.database, []string{release})
		requireCurationOK(t, err)
		if detail.Title != display || got[release].Title != evidence {
			t.Errorf("发行 %s 显示标题 %q、识别证据 %q，期望 %q、%q", release, detail.Title, got[release].Title, display, evidence)
		}
	}
	keep, correct, withdraw := releases["保留"], releases["改正"], releases["撤回"]
	assertList("open", 3, 0, keep, correct, withdraw)
	for _, release := range []string{keep, correct, withdraw} {
		assertTitle(release, suggested, scanned)
	}
	detail := func(release string) governance.ReleaseIssues {
		t.Helper()
		var issues governance.ReleaseIssues
		getJSON(t, app, &f.admin, "/api/v1/releases/"+release+"/issues", &issues)
		return issues
	}
	issues := detail(keep)
	if len(issues.Fields) != 1 {
		t.Fatalf("待核实详情 %+v", issues)
	}
	field := issues.Fields[0]
	if field.Issue != "model_unverified:title" || !field.Reviewable || field.Basis == nil ||
		field.ReasonCode == nil || *field.ReasonCode != "quote_not_found" {
		t.Fatalf("保留待核实所需的依据或拒绝原因缺失：%+v", field)
	}
	kept := app.request(t, http.MethodPost, issueReviewPath(keep), reviewBody(issues.Revision, field.Issue, *field.Basis), &f.admin, idempotencyHeader(uuid.New()))
	if kept.Code != http.StatusOK {
		t.Fatalf("保留待核实值返回 HTTP %d：%s", kept.Code, kept.Body)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='album' AND NOT unverified`, keep)
	assertTitle(keep, suggested, suggested)
	// 核实后排入识别复查。待识别结束后重新投影已核对关注项。
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND needs_work`, keep)
	testsupport.PendingArtworkFixture(t, app.database, keep)
	testsupport.CompleteAttentionFixture(t, app.database, keep)
	assertList("open", 2, 1, correct, withdraw)
	assertList("reviewed", 2, 1, keep)

	const corrected = "人工改正专辑"
	f.correct(t, correct, int(detail(correct).Revision), map[string]any{"title": setChange(corrected)})
	assertTitle(correct, corrected, corrected)
	assertList("open", 1, 1, withdraw)

	response := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "release", "release_id": withdraw}))
	if response["reverted"] != float64(1) {
		t.Fatalf("应撤回一条待核实修正，实际 %v", response)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='album' AND withdrawn_by IS NOT NULL`, withdraw)
	assertTitle(withdraw, scanned, scanned)
	assertList("open", 0, 1)
	assertList("reviewed", 0, 1, keep)
}
