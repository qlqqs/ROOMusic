package governance

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// legacyListIssues 是汇总与当前页合成一条语句之前（提交 12bcf97c 的父提交）的原文，两条语句各聚合一次 issue_counts。
func (s *Store) legacyListIssues(ctx context.Context, params IssueListParams) (IssuePage, error) {
	page := IssuePage{Items: []IssueListItem{}}
	summaryQuery := `WITH ` + issueCountsCTE + ` SELECT
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, "") + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryFields) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryUncertain) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryModelRejected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryModelUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryPluginUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryUnidentified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryArtworkUnselected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryArtworkMissing) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryCorrectionShelved) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryGrouping) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryMissingTracks) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, "") + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryFields) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryUncertain) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryModelRejected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryModelUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryPluginUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryUnidentified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryArtworkUnselected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryArtworkMissing) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryCorrectionShelved) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryGrouping) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryMissingTracks) + `), COUNT(*) FILTER (WHERE processing)
		FROM issue_counts`
	open, reviewed := &page.Summary.Open, &page.Summary.Reviewed
	if err := s.database.QueryRowContext(ctx, summaryQuery).Scan(&open.All, &open.Fields, &open.Uncertain, &open.ModelRejected, &open.ModelUnverified, &open.PluginUnverified, &open.Unidentified, &open.ArtworkUnselected, &open.ArtworkMissing, &open.CorrectionShelved, &open.Grouping, &open.MissingTracks,
		&reviewed.All, &reviewed.Fields, &reviewed.Uncertain, &reviewed.ModelRejected, &reviewed.ModelUnverified, &reviewed.PluginUnverified, &reviewed.Unidentified, &reviewed.ArtworkUnselected, &reviewed.ArtworkMissing, &reviewed.CorrectionShelved, &reviewed.Grouping, &reviewed.MissingTracks, &page.Summary.Processing); err != nil {
		return IssuePage{}, fmt.Errorf("%w: count issues: %w", catalog.ErrQuery, err)
	}
	counts := page.Summary.Open
	if params.Status == IssueStatusReviewed {
		counts = page.Summary.Reviewed
	}
	switch params.Category {
	case IssueCategoryFields:
		page.Total = counts.Fields
	case IssueCategoryUncertain:
		page.Total = counts.Uncertain
	case IssueCategoryModelRejected:
		page.Total = counts.ModelRejected
	case IssueCategoryModelUnverified:
		page.Total = counts.ModelUnverified
	case IssueCategoryPluginUnverified:
		page.Total = counts.PluginUnverified
	case IssueCategoryUnidentified:
		page.Total = counts.Unidentified
	case IssueCategoryArtworkUnselected:
		page.Total = counts.ArtworkUnselected
	case IssueCategoryArtworkMissing:
		page.Total = counts.ArtworkMissing
	case IssueCategoryCorrectionShelved:
		page.Total = counts.CorrectionShelved
	case IssueCategoryGrouping:
		page.Total = counts.Grouping
	case IssueCategoryMissingTracks:
		page.Total = counts.MissingTracks
	default:
		page.Total = counts.All
	}

	rows, err := s.database.QueryContext(ctx, `WITH `+issueCountsCTE+` SELECT `+releasesql.ReleaseSummaryProjection+`,
			releases.group_id::text,
          (SELECT coalesce(jsonb_agg(jsonb_build_object('kind',a.kind,'issue',a.issue,'field',a.field,
           'track_id',a.track_id,'reviewed',a.reviewed,'shown_value',coalesce(a.basis->'shown',a.basis->'value'),
           'candidates',a.basis->'candidates','reason',a.basis->'reason',
           'basis',CASE WHEN a.kind='missing' THEN jsonb_build_object('last_seen_at',to_timestamp((a.basis->>'seen_at')::numeric/1000000))
             ELSE a.basis-ARRAY['source_refs','layers','decisions','candidates','value','shown','reason'] END,
           'track_title',t.title) || CASE WHEN a.kind='plugin_unverified' THEN jsonb_build_object('plugin',`+issuePluginSQL("$5")+`) ELSE '{}'::jsonb END
           ORDER BY a.kind,a.field,a.track_id),'[]') FROM catalog_attention_reviews a LEFT JOIN track_effective t ON t.id=a.track_id
           WHERE a.release_id=releases.id AND a.reviewed=$3 AND ($4='' OR a.kind=$4 OR
           ($4='fields' AND a.`+fieldIssueKindsSQL+`)
           OR ($4='missing_tracks' AND a.kind='missing'))) AS issues,
            issue_counts.open_fields, issue_counts.open_uncertain, issue_counts.open_model_rejected, issue_counts.open_model_unverified, issue_counts.open_plugin_unverified,
			issue_counts.open_unidentified, issue_counts.open_artwork_unselected, issue_counts.open_artwork_missing, issue_counts.open_correction_shelved, issue_counts.open_grouping, issue_counts.open_missing,
			issue_counts.reviewed_fields, issue_counts.reviewed_uncertain, issue_counts.reviewed_model_rejected, issue_counts.reviewed_model_unverified, issue_counts.reviewed_plugin_unverified,
			issue_counts.reviewed_unidentified, issue_counts.reviewed_artwork_unselected, issue_counts.reviewed_artwork_missing, issue_counts.reviewed_correction_shelved, issue_counts.reviewed_grouping, issue_counts.reviewed_missing
		FROM issue_counts JOIN `+releasesql.ReleaseSource+` ON releases.id = issue_counts.id`+releasesql.ReleaseSummaryArtworkJoin+`
		WHERE `+issueFilter(params.Status, params.Category)+`
		ORDER BY LOWER(releases.title), LOWER(releases.artist), releases.id
		LIMIT $1 OFFSET $2`, params.PageSize, (params.Page-1)*params.PageSize, params.Status == IssueStatusReviewed, params.Category, removedPluginName.In(i18n.FromContext(ctx)))
	if err != nil {
		return IssuePage{}, fmt.Errorf("%w: list issues: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var columns catalog.ReleaseSummaryColumns
		var item IssueListItem
		if err := rows.Scan(append(columns.ScanTargets(), &item.GroupID, &item.Issues,
			&item.Open.Fields, &item.Open.Uncertain, &item.Open.ModelRejected, &item.Open.ModelUnverified, &item.Open.PluginUnverified, &item.Open.Unidentified, &item.Open.ArtworkUnselected, &item.Open.ArtworkMissing, &item.Open.CorrectionShelved, &item.Open.Grouping, &item.Open.MissingTracks,
			&item.Reviewed.Fields, &item.Reviewed.Uncertain, &item.Reviewed.ModelRejected, &item.Reviewed.ModelUnverified, &item.Reviewed.PluginUnverified, &item.Reviewed.Unidentified, &item.Reviewed.ArtworkUnselected, &item.Reviewed.ArtworkMissing, &item.Reviewed.CorrectionShelved, &item.Reviewed.Grouping, &item.Reviewed.MissingTracks)...); err != nil {
			return IssuePage{}, err
		}
		if item.Release, err = columns.MetadataSummary(); err != nil {
			return IssuePage{}, err
		}
		item.Edition = item.Release.Edition
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

// attentionItem 直接写入一条关注项，reviewed 时一并写入依据相同的核对。编号与依据都是合成的。
func (fixture *correctionFixture) attentionItem(release placementRelease, track, field, kind, basis string, reviewed bool) {
	fixture.t.Helper()
	fixture.exec(`INSERT INTO catalog_attention_items(release_id,track_id,field,kind,basis) VALUES($1,NULLIF($2,'')::uuid,$3,$4,$5::jsonb)`, release.releaseID, track, field, kind, basis)
	if reviewed {
		fixture.exec(`INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id)
 SELECT release_id,issue,CASE WHEN kind='missing' THEN jsonb_build_object('tracks',jsonb_build_object(track_id,basis->'seen_at')) ELSE basis END,$4
 FROM catalog_attention_reviews WHERE release_id=$1 AND kind=$2 AND field=$3`, release.releaseID, kind, field, fixture.operation(release.releaseID))
	}
}

// everyIssue 给一张发行写入每一种关注项各一条。
func (fixture *correctionFixture) everyIssue(release placementRelease, track string, reviewed bool) {
	fixture.t.Helper()
	for _, item := range []struct{ track, field, kind, basis string }{
		{"", "title", "uncertain", `{"value":"标题","candidates":["标题","另一标题"],"reason":"inconsistent_candidates"}`},
		{track, "title", "model_rejected", `{"value":"曲名","shown":"显示曲名","reason":"synthetic"}`},
		{"", "label", "model_unverified", `{"value":"厂牌"}`},
		{"", "artwork", "plugin_unverified", `{"source":"plugin:removed","external_id":"7"}`},
		{"", "unidentified", "unidentified", `{"mode":"synthetic"}`},
		{"", "artwork", "artwork_unselected", `{"reason":"synthetic"}`},
		{"", "artwork", "artwork_missing", `{"reason":"synthetic"}`},
		{"", "correction_shelved", "correction_shelved", `{"scopes":[]}`},
		{"", "grouping", "grouping", `{"source_refs":["a/01.flac"],"reason":"same_directory_conflict"}`},
		{track, "missing_tracks", "missing", `{"seen_at":1767225600000000}`},
	} {
		fixture.attentionItem(release, item.track, item.field, item.kind, item.basis, reviewed)
	}
}

// 汇总与当前页合成一条语句后，各状态、类别、页码的结果与两条语句的旧写法相同，全库只聚合一次。
func TestPostgreSQLIssueListMatchesSeparateQueries(t *testing.T) {
	fixture := newCorrectionFixture(t)
	database, tracer := (&artistFixture{effectiveFixture: fixture.effectiveFixture}).traced()
	store := NewStore(database)
	compare := func(step string, windows ...[2]int) {
		t.Helper()
		for _, locale := range []i18n.Locale{i18n.ZhCN, i18n.En} {
			ctx := i18n.WithLocale(t.Context(), locale)
			for _, status := range []string{IssueStatusOpen, IssueStatusReviewed} {
				categories := append([]string{""}, apicontract.IssueListCategories()...)
				if locale == i18n.En {
					// 语言只影响已移除插件的名字，不分类别的一页已经包含它。
					categories = categories[:1]
				}
				for _, category := range categories {
					for _, window := range windows {
						params := IssueListParams{Status: status, Category: category, Page: window[0], PageSize: window[1]}
						got, err := store.ListIssues(ctx, params)
						if err != nil {
							t.Fatalf("%s %+v：%v", step, params, err)
						}
						want, err := fixture.governance.legacyListIssues(ctx, params)
						if err != nil {
							t.Fatalf("%s %+v，旧写法：%v", step, params, err)
						}
						now, _ := json.Marshal(got)
						old, _ := json.Marshal(want)
						if string(now) != string(old) {
							t.Fatalf("%s %+v 与旧写法不同：\n现 %s\n旧 %s", step, params, now, old)
						}
					}
				}
			}
		}
	}
	// 空库也要有全零的汇总和非空的列表。
	compare("空库", [2]int{1, 50})

	var releases []placementRelease
	var tracks []string
	// 前两张标题、艺人相同，次序只由编号决定。
	for _, title := range []string{"同名专辑", "同名专辑", "Bravo", "alpha", "等待识别", "没有问题"} {
		release := fixture.release(title)
		releases, tracks = append(releases, release), append(tracks, fixture.track(release, "曲目", "present", 100.0))
	}
	hidden := fixture.release("看不见")
	hiddenTrack := fixture.track(hidden, "曲目", "missing", 100.0)
	fixture.exec(`INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
 SELECT 'release',id,1,'fixture','unmatched' FROM releases WHERE title<>'等待识别'`)
	fixture.exec(`DELETE FROM catalog_attention_items`)
	compare("没有问题", [2]int{1, 50})

	fixture.everyIssue(releases[0], tracks[0], false)
	fixture.everyIssue(releases[1], tracks[1], true)
	fixture.attentionItem(releases[2], "", "title", "uncertain", `{"value":"B"}`, false)
	fixture.attentionItem(releases[2], "", "label", "model_unverified", `{"value":"L"}`, true)
	fixture.attentionItem(releases[3], "", "grouping", "grouping", `{"source_refs":[]}`, false)
	fixture.attentionItem(releases[4], "", "title", "uncertain", `{"value":"W"}`, false)
	fixture.everyIssue(hidden, hiddenTrack, false)
	compare("各类问题", [2]int{1, 50}, [2]int{1, 2}, [2]int{2, 2}, [2]int{9, 50})

	// 样本确实覆盖每个类别的两种状态，旧写法与现写法不会同时漏掉同一类。
	page := fixture.listIssues(IssueStatusOpen, "", 1, 50)
	var summary struct{ Open, Reviewed map[string]int64 }
	raw, _ := json.Marshal(page.Summary)
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatal(err)
	}
	for _, category := range append([]string{"all"}, apicontract.IssueListCategories()...) {
		if summary.Open[category] == 0 || summary.Reviewed[category] == 0 {
			t.Errorf("样本的 %s 有 %d 张待处理、%d 张已核对，期望都不为零", category, summary.Open[category], summary.Reviewed[category])
		}
	}
	if page.Summary.Processing != 1 || page.Total != 4 {
		t.Errorf("样本有 %d 张处理中、%d 张待处理，期望 1、4", page.Summary.Processing, page.Total)
	}

	before := len(tracer.matching("issue_counts"))
	if _, err := store.ListIssues(t.Context(), IssueListParams{Status: IssueStatusOpen, Page: 1, PageSize: 50}); err != nil {
		t.Fatal(err)
	}
	statements := tracer.matching("issue_counts")[before:]
	if len(statements) != 1 {
		t.Fatalf("一次读取执行了 %d 条聚合问题的语句，期望 1 条", len(statements))
	}
	// 驱动会在参数前面加结果格式选项，语句自己的参数是最后五个。
	args := statements[0].Args[len(statements[0].Args)-5:]
	var plan []byte
	if err := fixture.database.QueryRow(`EXPLAIN (FORMAT JSON) `+statements[0].SQL, args...).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	aggregated, referenced := strings.Count(string(plan), `"Subplan Name": "CTE issue_counts"`), strings.Count(string(plan), `"CTE Name": "issue_counts"`)
	if aggregated != 1 || referenced != 2 {
		t.Errorf("计划里 issue_counts 聚合 %d 次、被引用 %d 次，期望聚合 1 次、引用 2 次：\n%s", aggregated, referenced, plan)
	}
}
