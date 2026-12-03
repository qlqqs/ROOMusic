package upstreammock

import (
	_ "embed"
	"net/http"
	"strconv"
	"strings"
)

//go:embed testdata/cover.png
var itunesMockCover []byte

type itunesMockTrack struct {
	id, disc, position, durationMS int
	title                          string
}

type itunesMockAlbum struct {
	id, discs                         int
	store, title, artist, date, genre string
	tracks                            []itunesMockTrack
}

var itunesMockAlbums = []itunesMockAlbum{
	{
		id: 910001, discs: 1, store: "tw", title: "云尺手记", artist: "雾线邮差", date: "2022-06-03T07:00:00Z", genre: "Folk",
		tracks: []itunesMockTrack{{920001, 1, 1, 183427, "折叠雨声"}, {920002, 1, 2, 214005, "云尺以南"}},
	},
	{
		id: 910002, discs: 2, store: "jp", title: "折霧年表", artist: "霧線郵差", date: "2024-09-05T07:00:00Z", genre: "Alternative",
		tracks: []itunesMockTrack{
			{920003, 1, 1, 192308, "潮針"}, {920004, 1, 2, 205714, "風向背面"},
			{920005, 2, 1, 238691, "倒置航標"}, {920006, 2, 2, 154062, "收起霧燈"},
		},
	},
	{
		id: 910003, discs: 1, store: "us", title: "North of the Tide", artist: "Paper Islet", date: "2024-05-14T07:00:00Z", genre: "Alternative",
		tracks: []itunesMockTrack{{920007, 1, 1, 180000, "潮汐信箱"}, {920008, 1, 2, 192000, "细雨码头"}},
	},
	{
		id: 910001, discs: 1, store: "us", title: "Cloud Ruler Notes", artist: "Fogline Postman", date: "2023-06-03T07:00:00Z", genre: "Folk",
		tracks: []itunesMockTrack{{920009, 1, 1, 183427, "折叠雨声"}, {920010, 1, 2, 214005, "云尺以南"}},
	},
}

func (a itunesMockAlbum) metadata() object {
	id := strconv.Itoa(a.id)
	return object{
		"collectionId": a.id, "collectionName": a.title, "artistName": a.artist,
		"collectionViewUrl": a.sourceURL(),
		"artworkUrl100":     "https://is1-ssl.mzstatic.com/image/thumb/Music/" + id + "/100x100bb.png",
		"trackCount":        len(a.tracks), "releaseDate": a.date, "primaryGenreName": a.genre,
	}
}

func (a itunesMockAlbum) sourceURL() string {
	return "https://music.apple.com/" + a.store + "/album/" + strconv.Itoa(a.id)
}

func (a itunesMockAlbum) collection() object {
	item := a.metadata()
	item["wrapperType"] = "collection"
	item["collectionType"] = "Album"
	item["copyright"] = "℗ 合成目录版权行"
	return item
}

func (a itunesMockAlbum) song(t itunesMockTrack) object {
	item := a.metadata()
	item["wrapperType"] = "track"
	item["kind"] = "song"
	item["trackId"] = t.id
	item["trackName"] = t.title
	item["trackViewUrl"] = a.sourceURL() + "?i=" + strconv.Itoa(t.id)
	item["discCount"] = a.discs
	item["discNumber"] = t.disc
	item["trackNumber"] = t.position
	item["trackTimeMillis"] = t.durationMS
	return item
}

func itunesResults(items []object) response {
	return ok(object{"resultCount": len(items), "results": items})
}

func itunesSearch(r *http.Request, empty bool) response {
	results := make([]object, 0)
	if empty {
		return itunesResults(results)
	}
	q := r.URL.Query()
	term, country, entity := q.Get("term"), strings.ToLower(q.Get("country")), q.Get("entity")
	limit, valid := itunesMockLimit(q.Get("limit"))
	if !valid || term == "" || q.Get("media") != "music" || (entity != "album" && entity != "song") {
		return problem(http.StatusBadRequest, "iTunes 搜索参数无效")
	}
	for _, album := range itunesMockAlbums {
		if country != album.store {
			continue
		}
		if entity == "album" {
			if itunesMockTerm(term, album.title, album.artist) {
				results = append(results, album.collection())
			}
			continue
		}
		for _, track := range album.tracks {
			if itunesMockTerm(term, track.title, album.artist) {
				results = append(results, album.song(track))
			}
		}
	}
	return itunesResults(results[:min(limit, len(results))])
}

func itunesLookup(r *http.Request, empty bool) response {
	results := make([]object, 0)
	if empty {
		return itunesResults(results)
	}
	q := r.URL.Query()
	id, country, entity := q.Get("id"), strings.ToLower(q.Get("country")), q.Get("entity")
	limit, valid := itunesMockLimit(q.Get("limit"))
	if !valid || (entity != "" && entity != "song" && entity != "album") || id == "" {
		return problem(http.StatusBadRequest, "iTunes 查询参数无效")
	}
	for _, album := range itunesMockAlbums {
		if country != album.store || id != strconv.Itoa(album.id) {
			continue
		}
		results = append(results, album.collection())
		if entity == "song" {
			for _, track := range album.tracks[:min(limit, len(album.tracks))] {
				results = append(results, album.song(track))
			}
		}
		break
	}
	return itunesResults(results)
}

func itunesMockLimit(value string) (int, bool) {
	if value == "" {
		return 50, true
	}
	n, err := strconv.Atoi(value)
	return n, err == nil && n >= 1 && n <= 200
}

func itunesMockTerm(term, title, artist string) bool {
	return strings.EqualFold(term, title) || strings.EqualFold(term, title+" "+artist)
}

func itunesArtwork(r *http.Request, empty bool) response {
	if !empty && r.PathValue("image") == "1200x1200bb.png" {
		for _, album := range itunesMockAlbums {
			if r.PathValue("album") == strconv.Itoa(album.id) {
				return response{status: 200, image: itunesMockCover}
			}
		}
	}
	return missing()
}
