package app

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func seedCurationListArtwork(t *testing.T, app *integrationTestApplication, releaseID string) catalog.ReleaseArtwork {
	t.Helper()
	artwork := catalog.ReleaseArtwork{ResourceID: "curation-cover.webp", MIME: "image/webp", Width: 320, Height: 240}
	mustExec(t, app, `INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
		VALUES($1,$2,$3,$4,$5,$6,'embedded')`, releaseID, strings.Repeat("c", 64), artwork.MIME, artwork.Width, artwork.Height, artwork.ResourceID)
	refreshFixtureLayers(t, app, releaseID)
	return artwork
}

func TestPostgreSQLCurationConflictCategories(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	const albumArtist = "合成专辑艺人"
	const directory = "合成专辑艺人/合成发行"
	mustExec(t, app, `UPDATE releases SET album_artist=$2,relative_directory=$3,barcode='123456789012' WHERE id=$1`, f.a, albumArtist, directory)
	mustExec(t, app, `UPDATE releases SET album_artist='',artist='合成扫描艺人',relative_directory='',catalog_number='SYN-002' WHERE id=$1`, f.b)
	wantArtwork := seedCurationListArtwork(t, app, f.a)
	const reasonOnlyDirectory = "合成歧义发行"
	reasonOnly, reasonOnlyGroup := insertGroupedRelease(t, app, f.rootID, groupedRelease{
		title: reasonOnlyDirectory, artist: "合成艺人", tracks: []string{"present"},
	})
	mustExec(t, app, `UPDATE releases SET catalog_number='SYN-003' WHERE id=$1`, reasonOnly)
	refreshFixtureLayers(t, app, f.b, reasonOnly)
	const unidentifiedTitle = "无版本标识的合成发行"
	unidentified, unidentifiedGroup := insertGroupedRelease(t, app, f.rootID, groupedRelease{
		title: unidentifiedTitle, artist: "合成艺人", tracks: []string{"present"},
	})
	wantLocations := map[string]struct{ group, directory string }{
		f.a:          {f.groupA, directory},
		f.b:          {f.groupB, ""},
		reasonOnly:   {reasonOnlyGroup, reasonOnlyDirectory},
		unidentified: {unidentifiedGroup, unidentifiedTitle},
	}
	checked := time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC)
	newest := checked.Add(time.Hour)
	earlier := checked.Add(-time.Hour)
	oldest := earlier.Add(-time.Hour)
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, f.a, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &checked,
		Conflicts: []string{"duration_mismatch", "position_conflict", "track_count"},
	}))
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, f.b, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &earlier,
		Conflicts: []string{"duration_soft", "request_limit", "insufficient_evidence", "insufficient_corroboration", "existing_link", "suppressed", "new_conflict_code"},
	}))
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, reasonOnly, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &oldest,
		Reason: "ambiguous_editions", Conflicts: []string{},
	}))
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, unidentified, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &newest,
		Conflicts: []string{"track_count", "duration_mismatch", "artist_mismatch", "barcode_mismatch", "ambiguous_editions", "insufficient_evidence"},
	}))
	const path = curationBase + "/conflicts"
	wantCounts := map[string]int{"structure": 2, "duration": 3, "text": 1, "identifier": 1, "grouping": 2, "other": 2}
	type conflictItem struct {
		ReleaseID  string                  `json:"release_id"`
		GroupID    string                  `json:"group_id"`
		Directory  *string                 `json:"directory"`
		Artist     string                  `json:"artist"`
		Reason     string                  `json:"reason"`
		Conflicts  []string                `json:"conflicts"`
		Categories []string                `json:"categories"`
		Artwork    *catalog.ReleaseArtwork `json:"artwork"`
	}
	check := func(query string, total int, wantIDs ...string) {
		t.Helper()
		var got struct {
			Items      []conflictItem
			Pagination struct{ Total int }
			Summary    struct {
				Total      int
				Categories map[string]int
			}
		}
		getJSON(t, app, &f.admin, path+query, &got)
		ids := make([]string, 0, len(got.Items))
		for _, item := range got.Items {
			ids = append(ids, item.ReleaseID)
		}
		if got.Items == nil || !slices.Equal(ids, wantIDs) || got.Pagination.Total != total {
			t.Fatalf("冲突列表 %q 的发行编号为 %v，总数 %d，期望 %v、%d", query, ids, got.Pagination.Total, wantIDs, total)
		}
		if got.Summary.Total != 4 || !maps.Equal(got.Summary.Categories, wantCounts) {
			t.Fatalf("冲突列表 %q 的统计为 %+v，期望总数 4、类别 %v", query, got.Summary, wantCounts)
		}
		for _, item := range got.Items {
			want := wantLocations[item.ReleaseID]
			if item.GroupID != want.group || item.Directory == nil || *item.Directory != want.directory {
				t.Fatalf("发行 %s 的专辑组或目录错误：%+v，期望 %+v", item.ReleaseID, item, want)
			}
			switch item.ReleaseID {
			case f.a:
				if item.Artist != albumArtist || item.Artwork == nil || *item.Artwork != wantArtwork ||
					!slices.Equal(item.Categories, []string{"structure", "duration"}) {
					t.Fatalf("跨类专辑艺人、封面或类别错误：%+v", item)
				}
			case f.b:
				if item.Artist != "合成扫描艺人" || item.Artwork != nil || !slices.Equal(item.Categories, []string{"duration", "other"}) {
					t.Fatalf("无封面专辑艺人、封面或类别错误：%+v", item)
				}
			case reasonOnly:
				if item.Reason != "ambiguous_editions" || item.Conflicts == nil || len(item.Conflicts) != 0 ||
					!slices.Equal(item.Categories, []string{"grouping"}) {
					t.Fatalf("只有歧义原因的发行应归入 grouping：%+v", item)
				}
			case unidentified:
				if !slices.Equal(item.Categories, []string{"structure", "duration", "text", "identifier", "grouping", "other"}) {
					t.Fatalf("无版本标识的发行缺少冲突类别：%+v", item)
				}
			}
		}
	}
	check("", 4, unidentified, f.a, f.b, reasonOnly)
	check("?page_size=1", 4, unidentified)
	check("?state=open&page_size=1", 4, unidentified)
	check("?state=open&page=2&page_size=1", 4, f.a)
	check("?state=open&page=3&page_size=1", 4, f.b)
	check("?state=open&page=4&page_size=1", 4, reasonOnly)
	check("?category=structure", 2, unidentified, f.a)
	check("?category=other", 2, unidentified, f.b)
	check("?category=grouping", 2, unidentified, reasonOnly)
	check("?category=duration&page=3&page_size=1", 3, f.b)
	check("?category=text", 1, unidentified)
	requireAPIError(t, app.request(t, http.MethodGet, path+"?category=unknown", nil, &f.admin, nil), http.StatusBadRequest, "invalid_input")
}
