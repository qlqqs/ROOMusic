package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/extism/go-pdk"
)

const albumURL = "https://catalog.example.org/albums/"

type albumSummary struct {
	ExternalID    string            `json:"external_id"`
	Title         string            `json:"title"`
	Artists       []string          `json:"artists"`
	SourceURL     string            `json:"source_url"`
	ArtistCredits []credit          `json:"artist_credits,omitempty"`
	TotalTracks   int               `json:"total_tracks,omitempty"`
	Year          int               `json:"year,omitempty"`
	ReleaseDate   string            `json:"release_date,omitempty"`
	Release       *release          `json:"release,omitempty"`
	Artwork       []json.RawMessage `json:"artwork,omitempty"`
	CoverURL      string            `json:"cover_url,omitempty"`
}

//go:wasmexport album_search
func albumSearch() uint32 {
	q := struct {
		Title      string `json:"title"`
		Artist     string `json:"artist"`
		TrackCount int    `json:"track_count"`
		Limit      int    `json:"limit"`
	}{Limit: 10}
	if err := pdk.InputJSON(&q); err != nil {
		pdk.SetError(err)
		return 3
	}
	if strings.TrimSpace(q.Title) == "" {
		return 1
	}
	var page struct {
		Count  int            `json:"count"`
		Albums []archiveAlbum `json:"albums"`
	}
	params := map[string]string{"name": q.Title, "credited": q.Artist, "track_count": strconv.Itoa(q.TrackCount), "page_size": strconv.Itoa(q.Limit)}
	if code := fetchArchive("albums/by-name", params, &page); code != 0 {
		return code
	}
	items := make([]albumSummary, 0, len(page.Albums))
	for _, a := range page.Albums {
		artists := make([]string, 0, len(a.Credits))
		for _, c := range a.Credits {
			artists = append(artists, c.Name)
		}
		r, _ := a.release()
		items = append(items, albumSummary{
			ExternalID: a.Code, Title: a.Name, Artists: artists, SourceURL: albumURL + a.Code, ArtistCredits: a.Credits,
			TotalTracks: a.TrackCount, Year: a.IssuedYear, ReleaseDate: a.Issued, Release: r, Artwork: a.Images, CoverURL: a.Jacket,
		})
	}
	return outputAlbum(map[string]any{"total": page.Count, "total_known": true, "complete": len(items) == page.Count, "items": items})
}

type albumTrackRow struct {
	ExternalID      string          `json:"external_id"`
	TrackNumber     int             `json:"track_number"`
	TrackNumberText string          `json:"track_number_text,omitempty"`
	Title           string          `json:"title"`
	ArtistCredits   []credit        `json:"artist_credits"`
	DurationMS      int             `json:"duration_ms,omitempty"`
	DurationSeconds int             `json:"duration_seconds,omitempty"`
	Recording       *recording      `json:"recording,omitempty"`
	ISRCs           []string        `json:"isrcs,omitempty"`
	Works           json.RawMessage `json:"works,omitempty"`
	LyricRefs       json.RawMessage `json:"lyric_refs,omitempty"`
}

type archiveDisc struct {
	Position   int             `json:"position"`
	Title      string          `json:"title,omitempty"`
	Format     string          `json:"format,omitempty"`
	TrackCount int             `json:"track_count"`
	DiscIDs    []string        `json:"disc_ids,omitempty"`
	Songs      []archiveSong   `json:"songs,omitempty"`
	Tracks     []albumTrackRow `json:"tracks"`
}

//go:wasmexport album_tracks
func albumTracks() uint32 {
	q := struct {
		AlbumID string `json:"album_id"`
		Cursor  string `json:"cursor"`
		Limit   int    `json:"limit"`
	}{Limit: 200}
	if err := pdk.InputJSON(&q); err != nil {
		pdk.SetError(err)
		return 3
	}
	if strings.TrimSpace(q.AlbumID) == "" {
		return 1
	}
	var page struct {
		Album      archiveAlbum  `json:"album"`
		DiscCount  int           `json:"discCount"`
		TrackCount int           `json:"trackCount"`
		Cursor     string        `json:"cursor"`
		Complete   bool          `json:"complete"`
		Discs      []archiveDisc `json:"discs"`
	}
	if code := fetchArchive("albums/tracks", map[string]string{"code": q.AlbumID, "cursor": q.Cursor, "page_size": strconv.Itoa(q.Limit)}, &page); code != 0 {
		return code
	}
	for i := range page.Discs {
		disc := &page.Discs[i]
		disc.Tracks = make([]albumTrackRow, 0, len(disc.Songs))
		for _, song := range disc.Songs {
			track := song.candidate(page.Album, nil, nil)
			disc.Tracks = append(disc.Tracks, albumTrackRow{
				ExternalID: track.ExternalID, TrackNumber: track.TrackNumber, TrackNumberText: track.TrackNumberText,
				Title: track.Title, ArtistCredits: track.ArtistCredits, DurationMS: track.DurationMS, DurationSeconds: track.DurationSeconds,
				Recording: track.Recording, ISRCs: track.ISRCs, Works: track.Works, LyricRefs: track.LyricRefs,
			})
		}
		disc.Songs = nil
	}
	result := map[string]any{
		"album_id": page.Album.Code, "total_discs": page.DiscCount, "total_tracks": page.TrackCount, "next_cursor": page.Cursor,
		"complete": page.Complete, "source_url": albumURL + page.Album.Code, "media": page.Discs,
	}
	if len(page.Album.Images) != 0 {
		result["artwork"] = page.Album.Images
	}
	return outputAlbum(result)
}

func outputAlbum(result any) uint32 {
	if err := pdk.OutputJSON(result); err != nil {
		pdk.SetError(err)
		return 3
	}
	return 0
}
