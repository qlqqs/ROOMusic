package sources_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/sources/theaudiodb"
	"github.com/qlqq/roomusic/backend/internal/sources/wikidata"
	"github.com/qlqq/roomusic/backend/internal/sources/wikipedia"
)

const descriptionGroup = "20000000-0000-4000-8000-000000000001"

func TestReleaseDescriptionMusicBrainzRelations(t *testing.T) {
	opts, _ := mediaServer(t, func(w http.ResponseWriter, r *http.Request) {
		wantMediaRequest(t, r, "/ws/2/release-group/"+descriptionGroup, url.Values{"fmt": {"json"}, "inc": {"url-rels"}})
		fmt.Fprintf(w, `{"id":%q,"title":"专辑","relations":[
 {"type":"wikidata","url":{"resource":"https://www.wikidata.org/wiki/Q123"}},
 {"type":"wikipedia","url":{"resource":"https://zh.wikipedia.org/wiki/合成专辑"}},
 {"type":"wikipedia","url":{"resource":"https://en.wikipedia.org/wiki/Test_Album"}},
 {"type":"other","url":{"resource":"https://www.wikidata.org/wiki/Q456"}},
 {"type":"wikipedia","url":{"resource":"https://en.wikipedia.org.example.test/wiki/Other"}}]}`, descriptionGroup)
	})
	opts.BaseURL += "/ws/2"
	got, err := musicbrainz.New(opts).ReleaseLinks(t.Context(), sources.ReleaseLinks{ReleaseGroupMBID: descriptionGroup})
	want := sources.ReleaseLinks{ReleaseGroupMBID: descriptionGroup, WikidataID: "Q123", WikipediaZH: "合成专辑", WikipediaEN: "Test_Album"}
	if err != nil || got != want {
		t.Fatalf("发行组链接=%+v，期望 %+v，错误 %v", got, want, err)
	}
}

func TestReleaseDescriptionWikidataP436(t *testing.T) {
	for _, tc := range []struct {
		name, qid, search, rank, mbid string
		found                         bool
	}{
		{"unique", "", `[{"title":"Q123"}]`, "normal", descriptionGroup, true},
		{"known", "Q123", "", "preferred", descriptionGroup, true},
		{"ambiguous", "", `[{"title":"Q123"},{"title":"Q456"}]`, "", "", false},
		{"wrong_search_result", "", `[{"title":"Q123"}]`, "normal", mediaMBID, false},
		{"wrong_known", "Q123", "", "normal", mediaMBID, false},
		{"deprecated", "Q123", "", "deprecated", descriptionGroup, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, _ := mediaServer(t, func(w http.ResponseWriter, r *http.Request) {
				wantWikimediaHeaders(t, r, "")
				if r.URL.Query().Get("action") == "query" {
					if tc.qid != "" {
						t.Error("已有 Q 号却发起搜索")
					}
					wantMediaRequest(t, r, "/w/api.php", url.Values{"action": {"query"}, "list": {"search"}, "srsearch": {"haswbstatement:P436=" + descriptionGroup}, "srlimit": {"2"}, "format": {"json"}})
					fmt.Fprintf(w, `{"query":{"search":%s}}`, tc.search)
					return
				}
				if tc.mbid == "" {
					t.Error("多命中却仍然读取条目")
				}
				wantMediaRequest(t, r, "/w/api.php", url.Values{"action": {"wbgetentities"}, "ids": {"Q123"}, "props": {"claims|sitelinks"}, "sitefilter": {"zhwiki|enwiki"}, "format": {"json"}})
				fmt.Fprintf(w, `{"entities":{"Q123":{"id":"Q123","claims":{"P436":[{"rank":%q,"mainsnak":{"datavalue":{"value":%q}}}]},"sitelinks":{"zhwiki":{"title":"合成专辑"},"enwiki":{"title":"Test Album"}}}}}`, tc.rank, tc.mbid)
			})
			input := sources.ReleaseLinks{ReleaseGroupMBID: descriptionGroup, WikidataID: tc.qid}
			got, err := wikidata.New(opts).ReleaseLinks(t.Context(), input)
			if !tc.found {
				if !errors.Is(err, sources.ErrNotFound) || got.WikipediaZH != "" || got.WikipediaEN != "" {
					t.Fatalf("未经复核的链接=%+v，错误 %v", got, err)
				}
				return
			}
			if err != nil || got.WikidataID != "Q123" || got.ReleaseGroupMBID != descriptionGroup || got.WikipediaZH != "合成专辑" || got.WikipediaEN != "Test Album" {
				t.Fatalf("发行组对应=%+v，错误 %v", got, err)
			}
		})
	}
}

func TestReleaseDescriptionWikipediaSummary(t *testing.T) {
	for _, tc := range []struct {
		name, expectQID, qid, kind, lang, title, extract string
		found                                            bool
	}{
		{"verified", "Q123", "Q123", "standard", "zh", "重定向", "介绍[3]。", true},
		{"wrong_entity", "Q123", "Q456", "standard", "zh", "Test Album", "介绍。", false},
		{"missing_entity", "Q123", "", "standard", "zh", "Test Album", "介绍。", false},
		{"disambiguation", "Q123", "Q123", "disambiguation", "zh", "Test Album", "介绍。", false},
		{"wrong_lang", "Q123", "Q123", "standard", "en", "Test Album", "介绍。", false},
		{"empty", "Q123", "Q123", "standard", "zh", "Test Album", "", false},
		{"normalized_title", "", "", "standard", "zh", "Test  Album", "介绍。", true},
		{"wrong_title", "", "", "standard", "zh", "Other", "介绍。", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, _ := mediaServer(t, func(w http.ResponseWriter, r *http.Request) {
				wantMediaRequest(t, r, "/zh/api/rest_v1/page/summary/Test_Album", url.Values{})
				wantWikimediaHeaders(t, r, "zh-cn")
				fmt.Fprintf(w, `{"title":%q,"lang":%q,"type":%q,"extract":%q,"wikibase_item":%q}`, tc.title, tc.lang, tc.kind, tc.extract, tc.qid)
			})
			got, err := wikipedia.New(opts).ReleaseDescription(t.Context(), sources.ReleaseLinks{WikipediaZH: "Test_Album", WikidataID: tc.expectQID}, "zh")
			if !tc.found {
				if !errors.Is(err, sources.ErrNotFound) || got.Text != "" {
					t.Fatalf("错误条目=%+v，错误 %v", got, err)
				}
				return
			}
			if err != nil || got.Text != "介绍。" || got.Lang != "zh" || got.License != "CC BY-SA 4.0" || got.Source != "wikipedia" || got.ID == "" || got.ID != got.SourceURL {
				t.Fatalf("介绍=%+v，错误 %v", got, err)
			}
		})
	}
}

func TestReleaseDescriptionTheAudioDB(t *testing.T) {
	opts, _ := mediaServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/json/test/key/album-mb.php":
			wantMediaRequest(t, r, "/api/v1/json/test%2Fkey/album-mb.php", url.Values{"i": {descriptionGroup}})
			fmt.Fprintf(w, `{"album":[{"idAlbum":"1","strDescriptionCN":"缺编号"},{"idAlbum":"2","strMusicBrainzID":%q,"strDescription":"Wrong album"},
 {"idAlbum":"3","strMusicBrainzID":%q,"strDescriptionCN":"<p>中文[1]介绍。</p><p>后文</p>","strDescription":"English description.","strDescriptionEN":"Wrong field."}]}`, mediaMBID, descriptionGroup)
		case "/api/v1/json/test/key/artist-mb.php":
			wantMediaRequest(t, r, "/api/v1/json/test%2Fkey/artist-mb.php", url.Values{"i": {mediaMBID}})
			fmt.Fprintf(w, `{"artists":[{"idArtist":"4","strMusicBrainzID":%q,"strBiography":"Wrong artist."},{"idArtist":"5","strMusicBrainzID":%q,"strBiography":"Artist biography."}]}`, descriptionGroup, mediaMBID)
		default:
			t.Errorf("意外请求 %s", r.URL)
			http.NotFound(w, r)
		}
	})
	opts.Keys = func(context.Context) (map[string]string, error) { return map[string]string{"api_key": "test/key"}, nil }
	client := theaudiodb.New(opts)
	for lang, want := range map[string]string{"zh": "中文介绍。", "en": "English description."} {
		got, err := client.ReleaseDescription(t.Context(), sources.ReleaseLinks{ReleaseGroupMBID: descriptionGroup}, lang)
		if err != nil || got.ID != "3" || got.Text != want || got.Lang != lang || got.Attribution != (sources.Attribution{Source: "theaudiodb", SourceURL: "https://www.theaudiodb.com/album/3"}) {
			t.Errorf("%s 专辑介绍=%+v，错误 %v", lang, got, err)
		}
	}
	got, err := client.ArtistBio(t.Context(), sources.ArtistLinks{MBID: mediaMBID}, "en")
	if err != nil || got.ID != "5" || got.Text != "Artist biography." || got.SourceURL != "https://www.theaudiodb.com/artist/5" {
		t.Errorf("艺人简介=%+v，错误 %v", got, err)
	}
}
