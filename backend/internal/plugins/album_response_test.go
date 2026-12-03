package plugins

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPluginAlbumResponseValidation(t *testing.T) {
	const search = `{"total":3,"items":[
		{"external_id":"a","title":"潮线以北","artists":["纸屿"],"source_url":"https://fixture.invalid/a","release_date":"2024-06"},
		{"external_id":"bad","title":"潮线以北","artists":["纸屿"],"source_url":"https://fixture.invalid/bad","release_date":"June 2024"},
		{"external_id":"b","title":"潮线以北","artists":["纸屿"],"source_url":"https://fixture.invalid/b","release_date":"2025"}
	]}`
	const badPage = `{"album_id":"a","total_discs":1,"total_tracks":2,"complete":true,"source_url":"https://fixture.invalid/a",
		"media":[{"position":1,"track_count":2,"tracks":[
			{"external_id":"1","track_number":1,"title":"潮汐信箱","artists":["纸屿"]},
			{"external_id":"2","track_number":2,"title":"","artists":["纸屿"]}
		]}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/plugins/validation/main/search":
			if r.URL.Query().Get("title") == "顶层无效" {
				io.WriteString(w, `{"total":1,"items":{}}`)
				return
			}
			io.WriteString(w, search)
		case "/plugins/validation/main/tracks":
			io.WriteString(w, badPage)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	p := fixtureSource(t, "testdata/album_response.go", server.URL, sources.AlbumSearch, sources.AlbumTracks)
	ctx := t.Context()

	got, err := p.SearchAlbums(ctx, sources.AlbumQuery{Title: "潮线以北"})
	if err != nil || got.Total != 3 || len(got.Items) != 2 || got.Items[0].ExternalID != "a" ||
		got.Items[0].ReleaseDate != "2024-06" || got.Items[1].ExternalID != "b" || got.Items[1].ReleaseDate != "2025" {
		t.Fatalf("日期错误应只丢弃一条并保留顺序，实际 %+v，错误 %v", got, err)
	}
	wantDropped := DroppedItems{Count: 1, FirstReason: "/items/1/release_date 字段无效"}
	if dropped := p.droppedItems.Load(); dropped == nil || *dropped != wantDropped {
		t.Fatalf("丢弃统计为 %+v，预期 %+v", dropped, wantDropped)
	}
	if result, err := p.SearchAlbums(ctx, sources.AlbumQuery{Title: "顶层无效"}); !errors.Is(err, sources.ErrInvalidResponse) || !reflect.DeepEqual(result, sources.AlbumSearchResult{}) {
		t.Fatalf("顶层无效应使整次搜索失败，实际 %+v，错误 %v", result, err)
	}
	if dropped := p.droppedItems.Load(); dropped == nil || *dropped != wantDropped {
		t.Errorf("顶层无效后应保留最近一次成功搜索的统计，实际 %+v", dropped)
	}
	if page, err := p.AlbumTracks(ctx, "a", ""); !errors.Is(err, sources.ErrInvalidResponse) || !reflect.DeepEqual(page, sources.AlbumTracksPage{}) {
		t.Errorf("一行无效应使整页作废，实际 %+v，错误 %v", page, err)
	}
}
