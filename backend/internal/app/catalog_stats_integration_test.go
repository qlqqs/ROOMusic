package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

func TestPostgreSQLCatalogStats(t *testing.T) {
	fixture := newArtistSamples(t)
	release := fixture.releases[0]
	fixture.identity(12, "仅发行署名")
	fixture.identity(13, "仅曲目署名")
	fixture.identity(14, "仅缺失曲目署名")
	mustExec(t, fixture.app, `UPDATE releases SET album_artist='仅发行署名' WHERE id=$1`, release.releaseID)
	mustExec(t, fixture.app, `INSERT INTO track_credits(track_id,role,name,position) VALUES
		($1,'performer','仅曲目署名',2),($2,'composer','仅缺失曲目署名',1)`, release.trackIDs[0], release.trackIDs[2])
	refreshFixtureLayers(t, fixture.app, release.releaseID)
	fixture.publish()
	// 在已发布的署名上设置重定向，覆盖仍有在场署名的旧身份。
	mustExec(t, fixture.app, `INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, fixture.alias, fixture.primary)

	call := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		return fixture.app.request(t, http.MethodGet, path, nil, &fixture.admin, nil)
	}
	readStats := func() catalog.CatalogStats {
		t.Helper()
		response := call("/api/v1/catalog/stats")
		if response.Code != http.StatusOK {
			t.Fatalf("get catalog stats: HTTP %d: %s", response.Code, response.Body.String())
		}
		var stats catalog.CatalogStats
		if err := json.Unmarshal(response.Body.Bytes(), &stats); err != nil {
			t.Fatalf("decode catalog stats: %v", err)
		}
		return stats
	}
	readTotal := func(path string) int64 {
		t.Helper()
		response := call(path)
		if response.Code != http.StatusOK {
			t.Fatalf("get %s: HTTP %d: %s", path, response.Code, response.Body.String())
		}
		var result struct {
			Pagination struct {
				Total int64 `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatalf("decode %s pagination: %v", path, err)
		}
		return result.Pagination.Total
	}

	if got := fixture.app.request(t, http.MethodGet, "/api/v1/catalog/stats", nil, nil, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated catalog stats: HTTP %d: %s", got.Code, got.Body.String())
	}

	stats := readStats()
	if stats.Artists == nil || stats.Composers == nil {
		t.Fatalf("ready artist catalog returned null counts: %+v", stats)
	}
	if stats.Albums != readTotal("/api/v1/releases") {
		t.Fatalf("album count differs from release list total: stats=%d", stats.Albums)
	}
	var presentTracks int64
	if err := fixture.app.database.QueryRow(`SELECT count(*) FROM tracks WHERE source_status='present'`).Scan(&presentTracks); err != nil {
		t.Fatalf("count present tracks: %v", err)
	}
	if stats.Tracks != presentTracks {
		t.Fatalf("track count differs from present tracks: stats=%d present=%d", stats.Tracks, presentTracks)
	}
	if *stats.Artists != readTotal("/api/v1/artists") {
		t.Fatalf("artist count differs from artist list total: stats=%d", *stats.Artists)
	}
	if *stats.Composers != readTotal("/api/v1/artists?role=composer") {
		t.Fatalf("composer count differs from composer list total: stats=%d", *stats.Composers)
	}
	if stats.Albums != 4 || stats.Tracks != 5 {
		t.Fatalf("可见专辑和在场曲目应分别为 4 和 5，实际 %+v", stats)
	}
	store := catalog.NewStore(fixture.app.database)
	for _, tc := range []struct {
		role string
		want []string
	}{
		{"", []string{fixture.primary, fixture.same, fixture.id(5), fixture.id(6), fixture.id(7), fixture.id(8), fixture.id(12), fixture.id(13)}},
		{"composer", []string{fixture.id(5)}},
	} {
		page, err := store.ListArtists(t.Context(), catalog.ArtistListParams{Role: tc.role, Page: 1, PageSize: 50})
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(page.Items))
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		slices.Sort(ids)
		if !slices.Equal(ids, tc.want) || page.Pagination.Total != int64(len(tc.want)) {
			t.Fatalf("角色 %q 的艺人 ID 为 %v，总数 %d，期望 %v", tc.role, ids, page.Pagination.Total, tc.want)
		}
	}

	mustExec(t, fixture.app, `UPDATE catalog_projection_state SET target_generation=target_generation+1,build_id=gen_random_uuid(),status='preparing',manifest_sealed=FALSE,catalog_epoch=catalog_epoch+1`)
	preparing := readStats()
	if preparing.Artists != nil || preparing.Composers != nil {
		t.Fatalf("preparing artist catalog returned counts: %+v", preparing)
	}
	if preparing.Albums != stats.Albums || preparing.Tracks != stats.Tracks {
		t.Fatalf("preparing artist catalog lost album/track counts: %+v", preparing)
	}
}
