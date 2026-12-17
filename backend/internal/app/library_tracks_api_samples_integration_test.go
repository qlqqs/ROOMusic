package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

const libraryTracksSampleScope = "library-tracks"

func TestPostgreSQLLibraryTracksAPISamples(t *testing.T) {
	app := newIntegrationTestApplication(t)
	member := app.createUser(t, "user")
	samples := newAPISampleRecorder(t, app)
	samples.scope = libraryTracksSampleScope
	samples.forbid(member.token)

	root := searchRoot(t, app)
	const originalTrack = "a0000000-0000-4000-8000-000000000001"
	const remasterTrack = "a0000000-0000-4000-8000-000000000002"
	original, group := insertGroupedRelease(t, app, root, groupedRelease{
		title: "Harbor at Dawn", artist: "Sample Ensemble", createdAt: "2025-01-01T00:00:00Z",
		tracks: []string{"present"}, trackIDs: []string{originalTrack},
	})
	remaster, _ := insertGroupedRelease(t, app, root, groupedRelease{
		groupID: group, title: "Harbor at Dawn", artist: "Sample Ensemble", createdAt: "2026-01-01T00:00:00Z",
		tracks: []string{"present"}, trackIDs: []string{remasterTrack},
	})
	const edition = "2026 Remaster"
	mustExec(t, app, `UPDATE releases SET edition=$1 WHERE id=$2::uuid`, edition, remaster)
	mustExec(t, app, `UPDATE release_groups SET default_release_id=$1::uuid WHERE id=$2::uuid`, original, group)
	mustExec(t, app, `UPDATE tracks SET title='First Light',duration_seconds=180,codec='flac',channels=2 WHERE id=ANY($1::uuid[])`, []string{originalTrack, remasterTrack})
	refreshFixtureLayers(t, app, original, remaster)

	// 每份样本使用同一 UUID 映射，便于在跨页和队列的解码测试中核对曲目归属。
	ids := []string{originalTrack, remasterTrack, original, remaster, group}
	for _, tc := range []struct {
		name    string
		page    int
		track   string
		edition string
	}{
		{"list", 1, remasterTrack, edition},
		{"list-page-2", 2, originalTrack, ""},
	} {
		path := fmt.Sprintf("/api/v1/tracks?sort=added_at_desc&page_size=1&page=%d", tc.page)
		w := app.request(t, http.MethodGet, path, nil, &member, nil)
		samples.record("tracks/"+tc.name, w, http.StatusOK, ids...)
		var page struct {
			Items      []catalog.TrackSummary `json:"items"`
			Pagination struct {
				Page     int `json:"page"`
				PageSize int `json:"page_size"`
				Total    int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Pagination.Page != tc.page || page.Pagination.PageSize != 1 || page.Pagination.Total != 2 ||
			len(page.Items) != 1 || page.Items[0].TrackID != tc.track || page.Items[0].GroupID != group {
			t.Fatalf("第 %d 页的样本内容错误，实际为 %s", tc.page, w.Body.String())
		}
		if got := page.Items[0].Release.Edition; (tc.edition == "" && got != nil) ||
			(tc.edition != "" && (got == nil || *got != tc.edition)) {
			t.Errorf("第 %d 页的版本说明错误，实际为 %s", tc.page, w.Body.String())
		}
	}

	const seed = "b0000000-0000-4000-8000-000000000003"
	for _, order := range []string{"list", "random"} {
		path := "/api/v1/tracks/queue?sort=added_at_desc&order=" + order
		if order == "random" {
			path += "&seed=" + seed
		}
		w := app.request(t, http.MethodGet, path, nil, &member, nil)
		samples.record("tracks/queue-"+order, w, http.StatusOK, append(ids, seed)...)
		var queue catalog.LibraryQueue
		if err := json.Unmarshal(w.Body.Bytes(), &queue); err != nil {
			t.Fatal(err)
		}
		if queue.Order != order || queue.Total != 2 || queue.Returned != 2 || queue.Limit != 10000 || queue.Truncated || len(queue.Items) != 2 {
			t.Fatalf("队列的样本内容错误，实际为 %s", w.Body.String())
		}
		if (order == "list" && (queue.Seed != nil || queue.Items[0].TrackID != remasterTrack)) ||
			(order == "random" && (queue.Seed == nil || *queue.Seed != seed || queue.Items[0].TrackID != originalTrack)) {
			t.Errorf("队列顺序或 seed 错误，实际为 %s", w.Body.String())
		}
	}
	samples.finish()
}
