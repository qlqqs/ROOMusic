package catalog

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/libraryfilter"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLLibraryFilterAlbumNumbersAndPagination(t *testing.T) {
	f := newPlacementFixture(t)
	add := func(title, number, barcode, status string) placementRelease {
		release := f.release(title)
		f.track(release, "合成曲目", status, 120)
		f.exec(`UPDATE releases SET catalog_number=$2,barcode=nullif($3,'') WHERE id=$1`, release.releaseID, number, barcode)
		return release
	}
	representative := add("A Keyword", "A-edition", "", "present")
	member := add("A Keyword alternate", "123456789012", "", "present")
	f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, representative.groupID, member.releaseID)
	f.exec(`UPDATE release_groups SET default_release_id=$2 WHERE id=$1`, representative.groupID, representative.releaseID)
	second := add("B Keyword", "1234567890123", "", "present")
	outsideQuery := add("C Other", "987654321098", "", "present")
	split := add("D Keyword", "123456789012", "1234567890123", "present")
	wrongNumber := add("D Keyword alternate", "12345678901", "", "present")
	f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, split.groupID, wrongNumber.releaseID)
	add("E Keyword", "12345678901234", "", "present")
	add("F Keyword", "123456789012", "", "missing")
	testsupport.RefreshFieldLayers(t, f.database)
	where := json.RawMessage(`{"all":[{"field":"album.catalog_number","op":"regex","value":"^\\d{12,13}$"},{"field":"album.barcode","op":"empty"}]}`)

	page, err := f.store.FilterReleaseGroups(t.Context(), ListParams{Page: 1, PageSize: 20}, where, false)
	if err != nil || page.Total != 3 || len(page.Items) != 3 {
		t.Fatalf("按编号和空条码筛选，期望 3 项，实际 %+v，错误 %v", page, err)
	}
	want := []struct{ group, representative, matched, number string }{
		{representative.groupID, representative.releaseID, member.releaseID, "123456789012"},
		{second.groupID, second.releaseID, second.releaseID, "1234567890123"},
		{outsideQuery.groupID, outsideQuery.releaseID, outsideQuery.releaseID, "987654321098"},
	}
	for i, item := range page.Items {
		match := want[i]
		if item.ID != match.group || item.Representative.ID != match.representative || item.MatchedReleaseID != match.matched {
			t.Errorf("第 %d 项的组、代表版本或命中版本不符，期望 %+v，实际 %+v", i, match, item)
		}
		assertLibraryFilterMatched(t, item.Matched, map[string]string{"album.catalog_number": match.number, "album.barcode": ""})
	}

	for pageNumber, groupID := range []string{representative.groupID, second.groupID, ""} {
		params := ListParams{Search: "kEyWoRd", Page: pageNumber + 1, PageSize: 1}
		page, err := f.store.FilterReleaseGroups(t.Context(), params, where, false)
		if err != nil || page.Total != 2 {
			t.Fatalf("关键词与条件的交集，第 %d 页期望总数 2，实际 %+v，错误 %v", params.Page, page, err)
		}
		if groupID == "" {
			if len(page.Items) != 0 {
				t.Fatalf("第 %d 页应为空，实际 %+v", params.Page, page.Items)
			}
		} else if len(page.Items) != 1 || page.Items[0].ID != groupID {
			t.Fatalf("第 %d 页期望专辑组 %s，实际 %+v", params.Page, groupID, page.Items)
		}
	}
}

func TestPostgreSQLLibraryFilterAlbumMatchLayerAndNestedGroups(t *testing.T) {
	f := newPlacementFixture(t)
	add := func(title, addedAt, layer string) placementRelease {
		release := f.release(title)
		f.track(release, "合成曲目", "present", 120)
		f.exec(`UPDATE releases SET created_at=$2 WHERE id=$1`, release.releaseID, addedAt)
		if layer != "" {
			f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
				VALUES($1,'musicbrainz',$2,$3,$4,'tag','exact')`, uuid.New(), layer, release.releaseID, uuid.New())
		}
		return release
	}
	groupMatch := add("A Group match", "2026-01-02T00:00:00Z", "release_group_match")
	oldMatch := add("B Old group match", "2025-12-31T00:00:00Z", "release_group_match")
	add("C Exact release match", "2026-01-03T00:00:00Z", "release")
	add("D Unmatched", "2026-01-03T00:00:00Z", "")
	testsupport.RefreshFieldLayers(t, f.database)

	const added = `{"field":"album.added_at","op":"gt","value":"2026-01-01T00:00:00Z"}`
	const group = `{"field":"album.mb_match","op":"eq","value":"release_group"}`
	params := ListParams{Page: 1, PageSize: 20}
	page, err := f.store.FilterReleaseGroups(t.Context(), params, json.RawMessage(`{"all":[`+added+`,`+group+`]}`), true)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].MatchedReleaseID != groupMatch.releaseID {
		t.Fatalf("按入库时间及匹配层级筛选，期望版本 %s，实际 %+v，错误 %v", groupMatch.releaseID, page, err)
	}
	var matched map[string]string
	if err := json.Unmarshal(page.Items[0].Matched, &matched); err != nil {
		t.Fatal(err)
	}
	addedAt, err := time.Parse(time.RFC3339, matched["album.added_at"])
	if err != nil || !addedAt.Equal(time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC)) || matched["album.mb_match"] != "release_group" || len(matched) != 2 {
		t.Fatalf("入库时间及匹配层级的当前值不符，实际 %v，错误 %v", matched, err)
	}

	where := json.RawMessage(`{"any":[{"all":[` + added + `,` + group + `]},{"field":"album.title","op":"eq","value":"B Old group match"}]}`)
	page, err = f.store.FilterReleaseGroups(t.Context(), params, where, true)
	if err != nil || page.Total != 2 || len(page.Items) != 2 || page.Items[0].ID != groupMatch.groupID || page.Items[1].ID != oldMatch.groupID {
		t.Fatalf("任一满足及两层组合，期望新旧两个组匹配，实际 %+v，错误 %v", page, err)
	}
	invalidRegex := json.RawMessage(`{"all":[{"field":"album.title","op":"regex","value":"["}]}`)
	_, err = f.store.FilterReleaseGroups(t.Context(), params, invalidRegex, false)
	var invalid *libraryfilter.Error
	if !errors.As(err, &invalid) || !strings.Contains(invalid.Message, "album.title 正则无效") || !strings.Contains(invalid.Message, "bracket") {
		t.Fatalf("期望非法正则错误包含字段和 PostgreSQL 原因，实际 %v", err)
	}
}

func TestPostgreSQLLibraryFilterTracksByModelTitle(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("Visible album")
	first := f.track(release, "Scan first", "present", 120)
	second := f.track(release, "Scan second", "present", 120)
	f.track(release, "Keyword scan only", "present", 120)
	missing := f.track(release, "Scan missing", "missing", 120)
	hidden := f.release("Invisible album")
	hiddenTrack := f.track(hidden, "Scan hidden", "missing", 120)
	testsupport.RefreshFieldLayers(t, f.database)
	// 保留扫描标题和显示层历史，给选中的曲目填入测试用模型显示值。
	for _, model := range []struct{ track, release, title string }{
		{first, release.releaseID, "Keyword model first"},
		{second, release.releaseID, "Model second"},
		{missing, release.releaseID, "Keyword model missing"},
		{hiddenTrack, hidden.releaseID, "Keyword model hidden"},
	} {
		f.exec(`UPDATE catalog_field_layers SET shown=false WHERE track_id=$1 AND field='title' AND shown`, model.track)
		f.exec(`INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
			VALUES($1,$2,'title','model','synthetic',1,to_jsonb($3::text),true,true)`, model.release, model.track, model.title)
	}
	where := json.RawMessage(`{"all":[{"field":"track.source.title","op":"eq","value":"model"}]}`)

	for i, tc := range []struct{ track, title string }{{first, "Keyword model first"}, {second, "Model second"}, {"", ""}} {
		params := SearchParams{Type: "tracks", Page: i + 1, PageSize: 1}
		result, err := f.store.SearchFiltered(t.Context(), params, where, true)
		if err != nil {
			t.Fatal(err)
		}
		want := SearchPagination{Page: params.Page, PageSize: 1, Total: 2, TotalRelation: "eq", HasMore: i == 0}
		if result.Query != "" || result.Type != "tracks" || result.Pagination != want {
			t.Fatalf("无关键词曲目筛选，第 %d 页期望 %+v，实际 %+v", params.Page, want, result)
		}
		items := result.Items.([]FilteredTrack)
		if tc.track == "" {
			if len(items) != 0 {
				t.Fatalf("超出结果范围的曲目页应为空，实际 %+v", items)
			}
			continue
		}
		if len(items) != 1 || items[0].TrackID != tc.track || items[0].Title != tc.title || !items[0].Present {
			t.Fatalf("第 %d 页期望现存曲目 %s，显示曲名 %q，实际 %+v", params.Page, tc.track, tc.title, items)
		}
		assertLibraryFilterMatched(t, items[0].Matched, map[string]string{"track.source.title": "model"})
	}
	result, err := f.store.SearchFiltered(t.Context(), SearchParams{Type: "tracks", Query: "keyword", Page: 1, PageSize: 10}, where, true)
	if err != nil || result.Pagination.Total != 1 {
		t.Fatalf("曲目关键词与条件交集应有 1 项，实际 %+v，错误 %v", result, err)
	}
	items := result.Items.([]FilteredTrack)
	if len(items) != 1 || items[0].TrackID != first {
		t.Fatalf("曲目关键词与条件交集应仅命中 %s，实际 %+v", first, items)
	}
}

func assertLibraryFilterMatched(t *testing.T, raw json.RawMessage, want map[string]string) {
	t.Helper()
	var got map[string]string
	if err := json.Unmarshal(raw, &got); err != nil || !maps.Equal(got, want) {
		t.Fatalf("matched 期望 %v，实际 %s，错误 %v", want, raw, err)
	}
}
