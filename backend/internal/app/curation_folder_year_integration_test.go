package app

import (
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLFolderYearConflictAndMatchedYear(t *testing.T) {
	artist := metricArtist{ID: uuid.New(), Name: "合成艺人"}
	conflict := cMatchAlbum("合成冲突专辑", artist.Name, 5, artist.ID)
	consistent := cMatchAlbum("合成一致专辑", artist.Name, 5, artist.ID)
	conflict.External.Artists = []metricArtist{artist}
	conflict.Local.Directory = artist.Name + " - 2017 - " + conflict.Local.Album
	consistent.Local.Directory = artist.Name + " - 2020 - " + consistent.Local.Album
	for _, sample := range []*metricSample{&conflict, &consistent} {
		sample.External.Releases[0].Date = "2019-05-02"
		sample.Local.Tags = map[string]string{"DATE": "2020", "MUSICBRAINZ_ALBUMID": sample.External.Releases[0].ID}
	}

	clock := newProgramClock()
	app, _, _ := newCurationMockApplication(t, writeMetricCatalog(t, []metricSample{conflict, consistent}), clock)
	admin := app.createUser(t, "admin")
	b3Root(t, app)
	writeMetricSample(t, app.allowedRoot, conflict)
	writeMetricSample(t, app.allowedRoot, consistent)
	scanAndConfirmCuration(t, app, &admin)
	publishSearch(t, app)
	conflictID := metricScannedEntry(t, app, conflict).release
	consistentID := metricScannedEntry(t, app, consistent).release
	ctx := t.Context()
	store := catalog.NewStore(app.database)
	requireYear := func(id string, want int) {
		t.Helper()
		summary, err := store.LoadReleaseSummary(ctx, id)
		requireCurationOK(t, err)
		if summary.Year == nil {
			t.Fatalf("%s 展示年份缺失，期望 %d", summary.Title, want)
		}
		if *summary.Year != want {
			t.Errorf("%s 展示年份 = %d，期望 %d", summary.Title, *summary.Year, want)
		}
	}
	requireYear(conflictID, 2020)
	requireYear(consistentID, 2020)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_field_decisions WHERE release_id=$1 AND field_key='year'
		AND confidence='low' AND action='uncertain_apply' AND reason='inconsistent_candidates' AND candidates @> '["2017","2020"]'::jsonb`, conflictID)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_field_decisions WHERE release_id=$1 AND field_key='year'
		AND confidence='high' AND action='auto_apply' AND candidates='["2020"]'::jsonb`, consistentID)

	issues := governance.NewStore(app.database)
	page, err := issues.ListIssues(ctx, governance.IssueListParams{Status: governance.IssueStatusOpen, Category: governance.IssueCategoryFields, Page: 1, PageSize: 20})
	requireCurationOK(t, err)
	if slices.ContainsFunc(page.Items, func(item governance.IssueListItem) bool { return item.Release.ID == conflictID }) {
		t.Errorf("识别完成前待处理字段列表已列出年份冲突发行：%+v", page.Items)
	}
	checkYearIssue := func(id string, want bool) {
		t.Helper()
		detail, err := issues.LoadReleaseIssues(ctx, id)
		requireCurationOK(t, err)
		index := slices.IndexFunc(detail.Fields, func(issue governance.FieldIssue) bool { return issue.Field == "year" })
		if (index >= 0) != want {
			t.Errorf("发行 %s 有年份问题 = %t，期望 %t，字段问题 %+v", id, index >= 0, want, detail.Fields)
		}
		if index >= 0 && want {
			issue := detail.Fields[index]
			if issue.Status != governance.IssueStatusOpen || issue.Value == nil || *issue.Value != "2020" {
				t.Errorf("年份待处理条目 = %+v，期望待处理且值为 2020", issue)
			}
		}
	}
	checkYearIssue(conflictID, false)
	checkYearIssue(consistentID, false)

	b3Enable(t, app, admin)
	clock.advance(t, time.Minute)
	for _, id := range []string{conflictID, consistentID} {
		if state := b3WorkState(t, app, "release", id); state.Status != "matched" {
			t.Errorf("发行 %s 的匹配状态 = %+v，期望 matched", id, state)
		}
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`,
		conflictID, conflict.External.Releases[0].ID)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='year' AND year_value=2019`, conflictID)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='year' AND year_value=2019 AND NOT shown`, consistentID)
	requireYear(conflictID, 2020)
	requireYear(consistentID, 2020)
	checkYearIssue(conflictID, true)
}
