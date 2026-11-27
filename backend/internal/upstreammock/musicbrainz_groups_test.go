package upstreammock

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

func TestMockMusicBrainzReleaseGroupSearch341(t *testing.T) {
	mock, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	first, second := mock.data.Groups[0], mock.data.Groups[1]
	second.Title = first.Title
	mock.data.Groups = []group{first, first, second}
	// 第二组标题相同，且至少一个版本与第一组艺人相同。
	edition := mock.data.Releases[0]
	edition.ID, edition.Group = "30000000-0000-4000-8000-000000000008", second.ID
	mock.data.Releases = append(mock.data.Releases, edition)
	// 末版署名不同，按艺人搜到组时要回传匹配该艺人的署名。
	other := mock.data.Releases[2]
	other.ID, other.Group = "30000000-0000-4000-8000-000000000009", second.ID
	mock.data.Releases = append(mock.data.Releases, other)

	artistID := edition.Artist
	artistName := mock.data.artist(artistID).Name
	for _, tc := range []struct {
		name, query, wantID string
		offset, wantCount   int
	}{
		{"releasegroup单字段", fmt.Sprintf(`releasegroup:%q`, first.Title), first.ID, 0, 2},
		{"artist单字段", fmt.Sprintf(`artist:%q`, artistName), first.ID, 0, 2},
		{"arid单字段", "arid:" + artistID, first.ID, 0, 2},
		{"按标题艺人查询第二页时去重", fmt.Sprintf(`releasegroup:%q AND artist:%q`, first.Title, artistName), second.ID, 1, 2},
		{"按标题和艺人编号查询第二页", fmt.Sprintf(`releasegroup:%q AND arid:%s`, first.Title, artistID), second.ID, 1, 2},
		{"三个字段组合", fmt.Sprintf(`releasegroup:%q AND artist:%q AND arid:%s`, first.Title, artistName, artistID), second.ID, 1, 2},
		{"同名组不符合艺人编号", fmt.Sprintf(`releasegroup:%q AND arid:unknown`, first.Title), "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body struct {
				Count, Offset int
				Groups        []struct {
					ID, Title string
					Credits   []struct {
						Name   string
						Artist struct{ ID string }
					} `json:"artist-credit"`
				} `json:"release-groups"`
			}
			q := url.Values{"query": {tc.query}, "limit": {"1"}, "offset": {fmt.Sprint(tc.offset)}}
			readMusicBrainzMock(t, mock, "release-group", q, &body)
			if body.Count != tc.wantCount || body.Offset != tc.offset || len(body.Groups) != min(1, tc.wantCount) {
				t.Fatalf("分页编号去重后总数与偏移 = %+v", body)
			}
			if tc.wantID == "" {
				return
			}
			row := body.Groups[0]
			if row.ID != tc.wantID || row.Title != first.Title || len(row.Credits) != 1 {
				t.Fatalf("发行组与署名 = %+v，期望组编号 %s", row, tc.wantID)
			}
			if tc.name != "releasegroup单字段" && (row.Credits[0].Name != artistName || row.Credits[0].Artist.ID != artistID) {
				t.Fatalf("应回传命中的艺人署名，得到 %+v", row.Credits)
			}
		})
	}
}

func TestMockMusicBrainzReleaseBrowseAndNarrow341(t *testing.T) {
	mock, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	first, second := mock.data.Releases[0], mock.data.Releases[1]
	var found struct {
		Count    int `json:"release-count"`
		Offset   int `json:"release-offset"`
		Releases []struct {
			ID    string
			Media []struct {
				Position int
				Tracks   int `json:"track-count"`
			}
		}
	}
	q := url.Values{"release-group": {first.Group}, "inc": {"media"}, "limit": {"100"}, "offset": {"1"}}
	readMusicBrainzMock(t, mock, "release", q, &found)
	if found.Count != 2 || found.Offset != 1 || len(found.Releases) != 1 || found.Releases[0].ID != second.ID {
		t.Fatalf("组浏览第二条的元数据 = %+v", found)
	}
	var tracks []int
	for i, medium := range found.Releases[0].Media {
		if medium.Position != i+1 {
			t.Errorf("介质编号 = %d，期望 %d", medium.Position, i+1)
		}
		tracks = append(tracks, medium.Tracks)
	}
	if !slices.Equal(tracks, []int{2, 1}) {
		t.Fatalf("组浏览应返回各碟的曲数，得到 %v", tracks)
	}
	var search struct {
		Count    int
		Releases []struct{ ID string }
	}
	q = url.Values{"query": {fmt.Sprintf(`release:%q AND arid:%s AND tracks:2 AND date:2021`, first.Title, first.Artist)}}
	readMusicBrainzMock(t, mock, "release", q, &search)
	if search.Count != 1 || len(search.Releases) != 1 || search.Releases[0].ID != first.ID {
		t.Fatalf("发行名查询应按曲数及日期的年份收窄，得到 %+v", search)
	}
}

func readMusicBrainzMock(t *testing.T, mock http.Handler, entity string, q url.Values, result any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/musicbrainz/ws/2/"+entity+"?"+q.Encode(), nil)
	w := httptest.NewRecorder()
	mock.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("%s 返回 %d：%s", r.URL, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), result); err != nil {
		t.Fatal(err)
	}
}
