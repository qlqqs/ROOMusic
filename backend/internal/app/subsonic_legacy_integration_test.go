package app

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

type subsonicLegacyDirectory[T any] struct {
	ID, Name, Parent string
	Children         []T `json:"child"`
}

func TestPostgreSQLSubsonicLegacyBrowse(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)

	indexes := subsonicBrowseResult[protocol.Indexes](t, f, "json", "getIndexes", "indexes", "musicFolderId", "1")
	id3Artists := subsonicBrowseResult[protocol.Artists](t, f, "json", "getArtists", "artists")
	if indexes.LastModified <= 0 || !reflect.DeepEqual(indexes.Artists, id3Artists) {
		t.Fatalf("旧版艺人索引与 ID3 内容不符：%+v", indexes)
	}
	var artistID string
	for _, index := range indexes.Indexes {
		for _, artist := range index.Artists {
			if index.Name == "Z" && artist.Name == "Zenith Group" {
				artistID = artist.ID
			}
		}
	}
	if artistID == "" || artistID != f.artists["Zenith Group"] {
		t.Fatalf("Z 索引没有正确的 Zenith Group 艺人 ID：%+v", indexes)
	}

	artist := subsonicBrowseResult[subsonicLegacyDirectory[protocol.AlbumChild]](t, f, "json", "getMusicDirectory", "directory", "id", artistID)
	if artist.ID != artistID || artist.Name != "Zenith Group" || len(artist.Children) != 1 {
		t.Fatalf("艺人目录不符：%+v", artist)
	}
	child := artist.Children[0]
	if child.ID == "" || !child.IsDir || child.Parent != artistID || child.Title != subsonicMaple || child.AlbumTitle != subsonicMaple {
		t.Fatalf("艺人目录的专辑子项不符：%+v", child)
	}

	albumID := child.ID
	album := subsonicBrowseResult[subsonicLegacyDirectory[protocol.Song]](t, f, "json", "getMusicDirectory", "directory", "id", albumID)
	if album.ID != albumID || album.Name != subsonicMaple || album.Parent != artistID || len(album.Children) != 1 {
		t.Fatalf("专辑目录不符：%+v", album)
	}
	song := album.Children[0]
	if song.ID == "" || song.IsDir || song.Parent != albumID || song.Title != "Maple Song" {
		t.Fatalf("专辑目录的曲目子项不符：%+v", song)
	}
	id3Album := subsonicBrowseResult[protocol.Album](t, f, "json", "getAlbum", "album", "id", albumID)
	if id3Album.ID != albumID || id3Album.ArtistID != artistID || !reflect.DeepEqual(id3Album.Songs, album.Children) {
		t.Fatalf("目录 ID 直读 getAlbum 得到的专辑不符：%+v", id3Album)
	}

	stream := requestSubsonic(f.app, http.MethodGet, "stream", f.params("json", "id", song.ID, "format", "raw"))
	wantAudio, err := os.ReadFile(filepath.Join(f.app.allowedRoot, "subsonic-browse", "maple", "04.flac"))
	if err != nil {
		t.Fatal(err)
	}
	if stream.Code != http.StatusOK || stream.Header().Get("Content-Type") != "audio/flac" || !bytes.Equal(stream.Body.Bytes(), wantAudio) {
		t.Fatalf("目录曲目 ID 未读到原始音频：HTTP %d，类型 %q，字节数 %d", stream.Code, stream.Header().Get("Content-Type"), stream.Body.Len())
	}

	params := f.params("json")
	params["id"] = []string{artistID, albumID, song.ID}
	requireSubsonicOK(t, requestSubsonic(f.app, http.MethodPost, "star", params))

	artistMBID, albumMBID := uuid.New(), uuid.New()
	linkArtistMedia(t, f.app, artistID, artistMBID)
	mustExec(t, f.app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES(gen_random_uuid(),'musicbrainz','release',$1,$2,'manual','certain')`, f.albums[subsonicMaple].release, albumMBID)

	for _, pair := range []struct {
		oldEndpoint, oldKey, newEndpoint, newKey string
		fields                                   []string
	}{
		{"getStarred", "starred", "getStarred2", "starred2", nil},
		{"getAlbumList", "albumList", "getAlbumList2", "albumList2", []string{"type", "alphabeticalByName", "size", "2", "offset", "1"}},
		{"search2", "searchResult2", "search3", "searchResult3", []string{"query", ""}},
		{"getArtistInfo", "artistInfo", "getArtistInfo2", "artistInfo2", []string{"id", artistID}},
		{"getAlbumInfo", "albumInfo", "getAlbumInfo2", "albumInfo", []string{"id", albumID}},
	} {
		t.Run(pair.oldEndpoint, func(t *testing.T) {
			read := func(endpoint, key string, fields []string) map[string]any {
				t.Helper()
				return subsonicBrowseResult[map[string]any](t, f, "json", endpoint, key, fields...)
			}
			legacy := read(pair.oldEndpoint, pair.oldKey, pair.fields)
			id3 := read(pair.newEndpoint, pair.newKey, pair.fields)
			if albums, ok := legacy["album"].([]any); ok {
				for _, raw := range albums {
					item := raw.(map[string]any)
					if item["isDir"] != true || item["title"] != item["name"] || item["album"] != item["name"] || item["parent"] != item["artistId"] {
						t.Fatalf("旧版专辑子项不符：%v", item)
					}
					for _, field := range []string{"isDir", "title", "album", "parent"} {
						delete(item, field)
					}
				}
			}
			if !reflect.DeepEqual(legacy, id3) {
				t.Fatalf("旧版与 ID3 内容不同：%v / %v", legacy, id3)
			}
			switch pair.oldEndpoint {
			case "getStarred":
				for kind, wantID := range map[string]string{"artist": artistID, "album": albumID, "song": song.ID} {
					items, _ := legacy[kind].([]any)
					if len(items) != 1 || items[0].(map[string]any)["id"] != wantID || items[0].(map[string]any)["starred"] == nil {
						t.Errorf("使用目录 ID 收藏的 %s 未返回：%v", kind, items)
					}
				}
			case "getAlbumList":
				if albums, _ := legacy["album"].([]any); len(albums) != 2 {
					t.Errorf("旧版专辑列表未保留分页：%v", albums)
				}
			case "search2":
				for _, kind := range []string{"artist", "album", "song"} {
					if items, _ := legacy[kind].([]any); len(items) == 0 {
						t.Errorf("旧版搜索缺少 %s 结果", kind)
					}
				}
			case "getArtistInfo":
				if legacy["musicBrainzId"] != artistMBID {
					t.Errorf("旧版艺人资料缺少 MusicBrainz ID：%v", legacy)
				}
			case "getAlbumInfo":
				if legacy["musicBrainzId"] != albumMBID {
					t.Errorf("旧版专辑资料缺少 MusicBrainz ID：%v", legacy)
				}
			}
		})
	}
}
