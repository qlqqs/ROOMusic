package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestMusicToolsProjectOnlyPublicFields(t *testing.T) {
	const item = `{"id":"rel","aliases":[{"name":"别名"}],"media":[{"position":1,"discs":[{"id":"disc-id"}],"tracks":[{"id":"track","number":"1","title":"曲目","recording":{"id":"rec","isrcs":["USABC2300001"]}}]}]}`
	const wantItem = `{"mbid":"rel","media":[{"position":1,"disc_ids":["disc-id"],"tracks":[{"mbid":"track","number":"1","title":"曲目","recording":{"isrcs":["USABC2300001"],"mbid":"rec"}}]}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/release") {
			io.WriteString(w, `{"releases":[`+item+`]}`)
		} else {
			io.WriteString(w, item)
		}
	}))
	defer server.Close()
	svc := New(nil, nil, nil, nil).WithMusic(musicbrainz.New(musicbrainz.Options{BaseURL: server.URL, Limiter: sources.NewLimiter(0, nil, nil), NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil }}))
	caller := tool.Caller{User: identity.User{ID: t.Name()}}
	for _, tc := range []struct{ name, input, want string }{
		{"search_music_metadata", `{"query":"合成","entity":"release"}`, `{"results":[` + wantItem + `]}`},
		{"get_music_metadata", `{"mbid":"11111111-1111-3111-8111-111111111111","entity":"release","include":["recordings"]}`, `{"metadata":` + wantItem + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, def := range svc.StewardTools() {
				if def.Name == tc.name {
					out, err := def.Handler(t.Context(), caller, []byte(tc.input))
					if err != nil || string(out) != tc.want {
						t.Fatalf("工具输出=%s %v，期望 %s", out, err, tc.want)
					}
					return
				}
			}
			t.Fatal("缺少工具定义")
		})
	}
}

func TestGetMusicMetadataChatPagesLargeReleaseFromFirstCall(t *testing.T) {
	const id = "11111111-1111-3111-8111-111111111111"
	var tracks []map[string]any
	for i := 1; i <= 26; i++ {
		tracks = append(tracks, map[string]any{"position": i, "number": fmt.Sprint(i), "title": fmt.Sprintf("样本 %d", i)})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "media": []map[string]any{{"position": 1, "track-count": 26, "tracks": tracks}}})
	}))
	defer server.Close()
	client := musicbrainz.New(musicbrainz.Options{BaseURL: server.URL, Limiter: sources.NewLimiter(0, nil, nil), NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil }})
	svc := New(nil, nil, nil, nil).WithMusic(client)
	for _, def := range svc.StewardTools() {
		if def.Name != "get_music_metadata" {
			continue
		}
		for _, tc := range []struct{ offset, count, first int }{{0, 25, 1}, {25, 1, 26}} {
			input := map[string]any{"mbid": id, "entity": "release", "include": []string{"recordings"}}
			if tc.offset != 0 {
				input["offset"] = tc.offset
			}
			args, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			out, err := def.Handler(t.Context(), tool.Caller{Source: tool.SourceChat, User: identity.User{ID: t.Name()}}, args)
			if err != nil {
				t.Fatal(err)
			}
			var page MusicDetails
			if err := json.Unmarshal(out, &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Metadata.Media) != 1 || len(page.Metadata.Media[0].Tracks) != tc.count || page.Metadata.Media[0].Tracks[0].Title != fmt.Sprintf("样本 %d", tc.first) {
				t.Fatalf("从 %d 起返回错误的曲目页", tc.offset)
			}
			if tc.offset == 0 && (page.NextOffset == nil || *page.NextOffset != 25) || tc.offset != 0 && page.NextOffset != nil {
				t.Fatalf("从 %d 起返回的后续位置 %v", tc.offset, page.NextOffset)
			}
		}
		return
	}
	t.Fatal("缺少发行取证工具")
}
