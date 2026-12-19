package plugins

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/sources"
	"golang.org/x/text/unicode/norm"
)

func TestPluginReleaseDescription(t *testing.T) {
	const page = "https://fixture.invalid/catalog/42"
	const license = "https://fixture.invalid/license"
	const title, artist = "潮线 A & B", "纸屿 Band"
	const group, release, album = "group-1", "release-2", "专辑 + 3"
	maxURL := page + strings.Repeat("a", 2048-len(page))
	longText := strings.Repeat("潮", 4000)
	tests := []struct {
		name, groupID, releaseID, albumID string
		change                            map[string]string
		wantText                          string
	}{
		{"group", group, release, album, nil, "首段。"},
		{"limit", group, "", "", map[string]string{"text": "<p>[1]" + longText + "尾</p>", "source_url": maxURL}, longText},
		{"lang", group, "", "", map[string]string{"lang": "en"}, ""},
		{"nul_text", group, "", "", map[string]string{"text": "第一段\n第二段\x00"}, ""},
		{"nul_after_limit", group, "", "", map[string]string{"text": longText + "\x00"}, ""},
		{"nul_license", group, "", "", map[string]string{"license": "CC\x00"}, ""},
		{"nul_title", group, "", "", map[string]string{"title": title + "\x00"}, ""},
		{"nul_artist", group, "", "", map[string]string{"artist": artist + "\x00"}, ""},
		{"empty", group, "", "", map[string]string{"text": "<p> [2] </p>"}, ""},
		{"non_http", group, "", "", map[string]string{"source_url": "ftp://fixture.invalid/42"}, ""},
		{"long_url", group, "", "", map[string]string{"source_url": maxURL + "a"}, ""},
		{"long_id", group, "", "", map[string]string{"external_id": strings.Repeat("辑", 129)}, ""},
		{"missing_title", "", "", "", map[string]string{"artist": artist}, ""},
		{"missing_artist", "", "", "", map[string]string{"title": title}, ""},
		{"other_title", "", "", "", map[string]string{"title": "另一张", "artist": artist}, ""},
		{"other_artist", "", "", "", map[string]string{"title": title, "artist": "另一人"}, ""},
		{"release_only", "", release, "", map[string]string{"artist": artist}, ""},
		{"album_only", "", "", album, map[string]string{"title": title}, ""},
		{"normalized", "", "", "", map[string]string{"title": "潮线 ａ & b", "artist": "纸屿 ＢＡＮＤ"}, "首段。"},
	}
	// 每例使用不同的标题，避免不同响应共用同一个上游缓存键。
	results := map[string][]byte{}
	queries := map[string]url.Values{}
	for _, tc := range tests {
		out := map[string]string{"text": "<p><b>首段</b>[27]。</p><p>第二段</p>", "lang": "zh",
			"source_url": page, "external_id": "entry-42", "license": "CC BY 4.0", "license_url": license}
		for k, v := range tc.change {
			out[k] = v
		}
		if out["title"] != "" {
			out["title"] += " " + tc.name
		}
		key := title + " " + tc.name
		results[key] = fixtureJSON(t, out)
		queries[key] = url.Values{"release_group_mbid": {tc.groupID}, "release_mbid": {tc.releaseID}, "album_id": {tc.albumID}, "title": {key}, "artist": {artist}, "lang": {"zh"}}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		body, ok := results[q.Get("title")]
		if !ok || r.URL.Path != "/plugins/validation/main/album_description" {
			http.NotFound(w, r)
			return
		}
		if want := queries[q.Get("title")]; !reflect.DeepEqual(q, want) {
			t.Errorf("插件收到 %v，期望 %v", q, want)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer server.Close()
	p := fixtureSource(t, "testdata/album_description.go", server.URL, sources.ReleaseDescriptionLookup)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := &sources.PluginAlbum{AlbumID: tc.albumID, Title: title + " " + tc.name, Artist: artist, SameText: func(a, b string) bool {
				return strings.EqualFold(norm.NFKC.String(a), norm.NFKC.String(b))
			}}
			links := sources.ReleaseLinks{ReleaseGroupMBID: tc.groupID, ReleaseMBID: tc.releaseID, Plugin: a}
			got, err := p.ReleaseDescription(t.Context(), links, "zh")
			if tc.wantText == "" {
				if !errors.Is(err, sources.ErrInvalidResponse) || got != (sources.ReleaseDescription{}) {
					t.Fatalf("应拒绝无效介绍，实际编号 %q，错误 %v", got.ID, err)
				}
				return
			}
			want := sources.ReleaseDescription{ID: "entry-42", Lang: "zh", Text: tc.wantText, Attribution: sources.Attribution{
				Source: "plugin:validation", SourceURL: page, License: "CC BY 4.0", LicenseURL: license}}
			if tc.name == "limit" {
				want.SourceURL = maxURL
			}
			if err != nil || got != want {
				t.Fatalf("介绍或署名不符，实际 %+v，错误 %v", got, err)
			}
		})
	}
}
