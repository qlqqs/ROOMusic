package main

import (
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type entry struct {
	WrapperType       string `json:"wrapperType"`
	Kind              string `json:"kind"`
	CollectionID      int64  `json:"collectionId"`
	TrackID           int64  `json:"trackId"`
	CollectionName    string `json:"collectionName"`
	TrackName         string `json:"trackName"`
	ArtistName        string `json:"artistName"`
	CollectionViewURL string `json:"collectionViewUrl"`
	TrackViewURL      string `json:"trackViewUrl"`
	ArtworkURL        string `json:"artworkUrl100"`
	DiscCount         int    `json:"discCount"`
	DiscNumber        int    `json:"discNumber"`
	TrackCount        int    `json:"trackCount"`
	TrackNumber       int    `json:"trackNumber"`
	TrackTimeMillis   int    `json:"trackTimeMillis"`
	ReleaseDate       string `json:"releaseDate"`
	PrimaryGenreName  string `json:"primaryGenreName"`
}

func storesForQuery(term string) []string {
	var han bool
	for _, r := range term {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
			return []string{"jp"}
		}
		han = han || unicode.Is(unicode.Han, r)
	}
	if han {
		return []string{"tw", "jp"}
	}
	return []string{"us"}
}

func albumID(store string, id int64) string {
	return store + ":" + strconv.FormatInt(id, 10)
}

func splitAlbumID(value string) (store string, id int64, ok bool) {
	store, number, _ := strings.Cut(value, ":")
	switch store {
	case "tw", "jp", "us":
	default:
		return "", 0, false
	}
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil || id <= 0 || albumID(store, id) != value {
		return "", 0, false
	}
	return store, id, true
}

func coverURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.HasPrefix(u.EscapedPath(), "/image/thumb/") {
		return ""
	}
	switch strings.ToLower(u.Host) {
	case "is1-ssl.mzstatic.com", "is2-ssl.mzstatic.com", "is3-ssl.mzstatic.com", "is4-ssl.mzstatic.com", "is5-ssl.mzstatic.com":
	default:
		return ""
	}
	dir, name := path.Split(u.Path)
	ext, ok := strings.CutPrefix(name, "100x100bb.")
	if !ok || ext == "" {
		return ""
	}
	u.Path = dir + "1200x1200bb." + ext
	return u.String()
}

func (e entry) isAlbum() bool {
	return e.WrapperType == "collection" && e.CollectionID > 0 && strings.TrimSpace(e.CollectionName) != "" && strings.TrimSpace(e.ArtistName) != ""
}

func (e entry) isSong() bool {
	return e.WrapperType == "track" && e.Kind == "song" && e.TrackID > 0 && strings.TrimSpace(e.TrackName) != "" && strings.TrimSpace(e.ArtistName) != ""
}

type release struct {
	Genres     []string `json:"genres,omitempty"`
	TotalDiscs int      `json:"total_discs,omitempty"`
}

func (e entry) release() release {
	r := release{TotalDiscs: e.DiscCount}
	if strings.TrimSpace(e.PrimaryGenreName) != "" {
		r.Genres = []string{e.PrimaryGenreName}
	}
	return r
}

func (e entry) date() (date string, year int) {
	date, _, _ = strings.Cut(e.ReleaseDate, "T")
	if t, err := time.Parse(time.DateOnly, date); err == nil {
		return date, t.Year()
	}
	return "", 0
}

type albumCandidate struct {
	ExternalID  string            `json:"external_id"`
	Title       string            `json:"title"`
	Artists     []string          `json:"artists"`
	SourceURL   string            `json:"source_url"`
	TotalTracks int               `json:"total_tracks,omitempty"`
	ReleaseDate string            `json:"release_date,omitempty"`
	Year        int               `json:"year,omitempty"`
	Release     release           `json:"release"`
	CoverURL    string            `json:"cover_url,omitempty"`
	Raw         map[string]string `json:"raw"`
}

func (e entry) albumCandidate(store string) albumCandidate {
	date, year := e.date()
	return albumCandidate{
		ExternalID: albumID(store, e.CollectionID), Title: e.CollectionName, Artists: []string{e.ArtistName},
		SourceURL: e.CollectionViewURL, TotalTracks: e.TrackCount, ReleaseDate: date, Year: year,
		Release: e.release(), CoverURL: coverURL(e.ArtworkURL), Raw: map[string]string{"store": store},
	}
}

type track struct {
	ExternalID  string   `json:"external_id"`
	TrackNumber int      `json:"track_number"`
	Title       string   `json:"title"`
	Artists     []string `json:"artists"`
	DurationMS  int      `json:"duration_ms,omitempty"`
}

func (e entry) track() track {
	return track{
		ExternalID: strconv.FormatInt(e.TrackID, 10), TrackNumber: e.TrackNumber,
		Title: e.TrackName, Artists: []string{e.ArtistName}, DurationMS: e.TrackTimeMillis,
	}
}

type trackCandidate struct {
	track
	Album       string            `json:"album"`
	AlbumID     string            `json:"album_id"`
	DiscNumber  int               `json:"disc_number"`
	TotalTracks int               `json:"total_tracks,omitempty"`
	ReleaseDate string            `json:"release_date,omitempty"`
	Year        int               `json:"year,omitempty"`
	Genre       string            `json:"genre,omitempty"`
	Release     release           `json:"release"`
	CoverURL    string            `json:"cover_url,omitempty"`
	SourceURL   string            `json:"source_url"`
	Raw         map[string]string `json:"raw"`
}

func (e entry) trackCandidate(store string) trackCandidate {
	date, year := e.date()
	return trackCandidate{
		track: e.track(), Album: e.CollectionName, AlbumID: albumID(store, e.CollectionID), DiscNumber: e.DiscNumber,
		TotalTracks: e.TrackCount, ReleaseDate: date, Year: year, Genre: e.PrimaryGenreName, Release: e.release(),
		CoverURL: coverURL(e.ArtworkURL), SourceURL: e.TrackViewURL, Raw: map[string]string{"store": store},
	}
}

type medium struct {
	Position   int     `json:"position"`
	TrackCount int     `json:"track_count"`
	Tracks     []track `json:"tracks"`
}

func albumMedia(id int64, songs []entry) (media []medium, discCount int) {
	byDisc := map[int][]track{}
	for _, e := range songs {
		if !e.isSong() || e.CollectionID != id || e.DiscNumber < 1 || e.TrackNumber < 1 {
			continue
		}
		byDisc[e.DiscNumber] = append(byDisc[e.DiscNumber], e.track())
		discCount = max(discCount, e.DiscCount)
	}
	for _, number := range slices.Sorted(maps.Keys(byDisc)) {
		tracks := byDisc[number]
		slices.SortFunc(tracks, func(a, b track) int { return a.TrackNumber - b.TrackNumber })
		media = append(media, medium{Position: number, TrackCount: len(tracks), Tracks: tracks})
	}
	return media, discCount
}
