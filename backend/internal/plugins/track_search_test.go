package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPluginTrackSearchBoundary(t *testing.T) {
	p := fixtureSource(t, "testdata/track_response.go", "", sources.TrackSearch)
	item := func(extra map[string]any) map[string]any {
		v := map[string]any{"external_id": "42", "title": "潮汐信箱", "artists": []string{"纸屿"}, "source_url": "https://fixture.invalid/42"}
		for k, val := range extra {
			v[k] = val
		}
		return v
	}
	result := func(items ...map[string]any) string {
		return string(fixtureJSON(t, map[string]any{"total": len(items), "items": items}))
	}
	t.Run("raw_and_repeated_items", func(t *testing.T) {
		v := item(map[string]any{"raw": map[string]any{"note": nil}})
		got, err := p.SearchTracks(t.Context(), sources.TrackSearchQuery{Title: "默认条数", Album: result(v, v)})
		if err != nil || len(got.Items) != 2 || got.Items[0].Source != "plugin:validation" || got.Items[0].ExternalID != got.Items[1].ExternalID || got.TotalKnown != nil || string(got.Items[0].Raw) != `{"note":null}` {
			t.Fatalf("重复项、来源或可选资料有误：%+v，错误 %v", got, err)
		}
	})
	t.Run("first_rejected_item", func(t *testing.T) {
		raw := result(item(map[string]any{"release_date": "06/2024"}), item(nil), item(map[string]any{"title": ""}))
		got, err := p.SearchTracks(t.Context(), sources.TrackSearchQuery{Title: "查询", Album: raw})
		if err != nil || got.Total != 3 || len(got.Items) != 1 || got.Items[0].ExternalID != "42" {
			t.Fatalf("搜索应只保留有效候选，实际 %+v，错误 %v", got, err)
		}
		want := DroppedItems{Count: 2, FirstReason: "/items/0/release_date 字段无效"}
		if dropped := p.droppedItems.Load(); dropped == nil || *dropped != want {
			t.Fatalf("应记录第一条丢弃原因，实际 %+v，预期 %+v", dropped, want)
		}
	})
	t.Run("multibyte_ids", func(t *testing.T) {
		for _, length := range []int{100, 128} {
			trackID, albumID, lyricID := strings.Repeat("曲", length), strings.Repeat("辑", length), strings.Repeat("词", length)
			v := item(map[string]any{
				"external_id": trackID,
				"album_id":    albumID,
				"lyric_refs":  []any{map[string]string{"external_id": lyricID, "source_url": "https://fixture.invalid/lyrics/7"}},
			})
			got, err := p.SearchTracks(t.Context(), sources.TrackSearchQuery{Title: "查询", Album: result(v)})
			if err != nil || len(got.Items) != 1 {
				t.Fatalf("%d 字符编号应接受，实际 %d 项，错误 %v", length, len(got.Items), err)
			}
			candidate := got.Items[0]
			if candidate.ExternalID != trackID || candidate.AlbumID != albumID || len(candidate.LyricRefs) != 1 || candidate.LyricRefs[0].ExternalID != lyricID {
				t.Errorf("%d 字符的条目、专辑、歌词引用编号未完整保留：%+v", length, candidate)
			}
		}
	})
	for _, tc := range []struct {
		name  string
		extra map[string]any
	}{
		{"missing_title", map[string]any{"title": " "}},
		{"host_owned_source", map[string]any{"source": "other"}},
		{"unknown_item_field", map[string]any{"extra": "value"}},
		{"unknown_nested_field", map[string]any{"recording": map[string]any{"extra": true}}},
		{"null_known_field", map[string]any{"recording": map[string]any{"live": nil}}},
		{"wrong_duration_type", map[string]any{"duration_ms": "180427"}},
		{"misaligned_artists", map[string]any{"artist_ids": []string{"a", "b"}}},
		{"outside_artwork_base", map[string]any{"artwork": []any{map[string]any{"scope": "release", "kind": "front", "url": "https://fixture.invalid/outside/photo.png"}}}},
		{"large_raw", map[string]any{"raw": map[string]string{"entry": strings.Repeat("a", 8<<10)}}},
		{"track_id_too_long", map[string]any{"external_id": strings.Repeat("曲", 129)}},
		{"album_id_too_long", map[string]any{"album_id": strings.Repeat("辑", 129)}},
		{"nested_external_id_runes", map[string]any{"lyric_refs": []any{map[string]any{"external_id": strings.Repeat("曲", 129), "source_url": "https://fixture.invalid/lyrics/7"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := p.SearchTracks(t.Context(), sources.TrackSearchQuery{Title: "查询", Album: result(item(nil), item(tc.extra))})
			if err != nil || len(got.Items) != 1 || got.Items[0].ExternalID != "42" {
				t.Fatalf("应保留有效候选，实际 %d 项，错误 %v", len(got.Items), err)
			}
		})
	}
	zero, one, above := 0, 1, 51
	for _, tc := range []struct {
		name string
		q    sources.TrackSearchQuery
		want error
	}{
		{"blank", sources.TrackSearchQuery{Title: "  "}, sources.ErrNotFound},
		{"zero_limit", sources.TrackSearchQuery{Title: "查询", Limit: &zero}, sources.ErrInvalidQuery},
		{"high_limit", sources.TrackSearchQuery{Title: "查询", Limit: &above}, sources.ErrInvalidQuery},
		{"negative_duration", sources.TrackSearchQuery{Title: "查询", DurationSeconds: -1}, sources.ErrInvalidQuery},
		{"result_count", sources.TrackSearchQuery{Title: "查询", Limit: &one, Album: result(item(nil), item(nil))}, sources.ErrInvalidResponse},
		{"unknown_result_field", sources.TrackSearchQuery{Title: "查询", Album: string(fixtureJSON(t, map[string]any{"total": 1, "items": []any{item(nil)}, "extra": true}))}, sources.ErrInvalidResponse},
		{"no_match", sources.TrackSearchQuery{Title: "无匹配"}, sources.ErrNotFound},
		{"retry", sources.TrackSearchQuery{Title: "稍后再试"}, sources.ErrTryLater},
		{"guest_error", sources.TrackSearchQuery{Title: "调用失败"}, sources.ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := p.SearchTracks(t.Context(), tc.q)
			if !errors.Is(err, tc.want) || len(got.Items) != 0 {
				t.Fatalf("读取 %d 项，错误 %v，预期 %v", len(got.Items), err, tc.want)
			}
		})
	}
}

func TestTrackSearchDocumentedResponse(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/plugins/track-search.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var want sources.TrackSearchResult
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	p := Source{
		Metadata:  Metadata{Manifest: Manifest{ID: "catalog"}},
		upstreams: map[string]*endpoint{"main": {Upstream: Upstream{BaseURL: "https://catalog.example.org"}}},
	}
	for i := range want.Items {
		want.Items[i].Source = "plugin:catalog"
	}
	if got, ok := p.decodeTrackSearch(raw, 10); !ok || !reflect.DeepEqual(got, want) {
		t.Fatal("文档中的候选及其嵌套资料应能完整读回")
	}
}

func TestTrackSearchExamplesBlankTitle(t *testing.T) {
	engine, dir := pluginTestEngine(t)
	for _, id := range []string{"track-flat-demo", "track-nested-demo"} {
		t.Run(id, func(t *testing.T) {
			example := filepath.Join("../../plugins/examples", id)
			wasm := runtimetest.Build(t, dir, example, example)
			got, err := engine.Call(t.Context(), id, func(context.Context) ([]byte, error) { return wasm, nil }, "track_search", []byte(`{"title":"  "}`), func(context.Context, []byte) []byte {
				t.Error("空标题仍请求了上游")
				return nil
			})
			if err != nil || got.Code != 1 {
				t.Errorf("空标题应返回无匹配，退出码 %d，错误 %v", got.Code, err)
			}
		})
	}
}
