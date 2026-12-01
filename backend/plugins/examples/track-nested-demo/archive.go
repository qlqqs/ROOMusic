package main

import (
	"encoding/json"
	"slices"
	"strconv"
)

type archivePage struct {
	Count  int `json:"count"`
	Albums []struct {
		Album archiveAlbum  `json:"album"`
		Songs []archiveSong `json:"songs"`
	} `json:"albums"`
}

type archiveAlbum struct {
	Code       string            `json:"code"`
	Name       string            `json:"name"`
	Credits    []credit          `json:"albumCredits"`
	TrackCount int               `json:"trackCount"`
	IssuedYear int               `json:"issuedYear"`
	Issued     string            `json:"issued"`
	Jacket     string            `json:"jacket"`
	Pressing   *pressing         `json:"pressing"`
	Images     []json.RawMessage `json:"images"`
}

type archiveSong struct {
	Number       int      `json:"number"`
	Name         string   `json:"name"`
	Page         string   `json:"page"`
	Performers   []credit `json:"performers"`
	Disc         int      `json:"disc"`
	Index        int      `json:"index"`
	PrintedIndex string   `json:"printedIndex"`
	Playback     struct {
		Seconds      int `json:"seconds"`
		Milliseconds int `json:"milliseconds"`
	} `json:"playback"`
	PrimaryStyle   string            `json:"primaryStyle"`
	Styles         []string          `json:"styles"`
	PrimaryISRC    string            `json:"primaryISRC"`
	Codes          []string          `json:"isrcCodes"`
	AlternateNames []string          `json:"alternateNames"`
	LocalizedNames json.RawMessage   `json:"localizedNames"`
	ArchiveIDs     json.RawMessage   `json:"archiveIds"`
	Musicians      json.RawMessage   `json:"musicians"`
	Master         *archiveMaster    `json:"master"`
	Compositions   json.RawMessage   `json:"compositions"`
	Images         []json.RawMessage `json:"images"`
	Lyrics         json.RawMessage   `json:"lyrics"`
	Archive        json.RawMessage   `json:"archive"`
}

type archiveMaster struct {
	recording
	LengthMS int `json:"lengthMs"`
}

type pressing struct {
	release
	Imprints []struct {
		Code    string          `json:"code"`
		Name    string          `json:"name"`
		Catalog string          `json:"catalog"`
		IDs     json.RawMessage `json:"ids"`
		Booklet *struct {
			Page   string `json:"page"`
			Author string `json:"author"`
		} `json:"booklet"`
	} `json:"imprints"`
}

// 档案中的署名与公开字段同形，直接保留连接词及别名的语言和标记。
type credit struct {
	Name            string          `json:"name"`
	ID              string          `json:"id,omitempty"`
	CanonicalName   string          `json:"canonical_name,omitempty"`
	SortName        string          `json:"sort_name,omitempty"`
	JoinPhrase      string          `json:"join_phrase,omitempty"`
	Type            string          `json:"type,omitempty"`
	Country         string          `json:"country,omitempty"`
	Disambiguation  string          `json:"disambiguation,omitempty"`
	Description     string          `json:"description,omitempty"`
	Classifications json.RawMessage `json:"classifications,omitempty"`
	Links           json.RawMessage `json:"links,omitempty"`
	Aliases         json.RawMessage `json:"aliases,omitempty"`
	Identifiers     json.RawMessage `json:"identifiers,omitempty"`
}

type recording struct {
	ID               string          `json:"id,omitempty"`
	Title            string          `json:"title,omitempty"`
	Version          string          `json:"version,omitempty"`
	Live             *bool           `json:"live,omitempty"`
	Language         string          `json:"language,omitempty"`
	DurationMS       int             `json:"duration_ms,omitempty"`
	RecordingDate    string          `json:"recording_date,omitempty"`
	StartDate        string          `json:"start_date,omitempty"`
	EndDate          string          `json:"end_date,omitempty"`
	FirstReleaseDate string          `json:"first_release_date,omitempty"`
	ArtistCredits    []credit        `json:"artist_credits,omitempty"`
	RoleCredits      json.RawMessage `json:"role_credits,omitempty"`
	Aliases          json.RawMessage `json:"aliases,omitempty"`
	Identifiers      json.RawMessage `json:"identifiers,omitempty"`
}

type release struct {
	Edition       string          `json:"edition,omitempty"`
	Country       string          `json:"country,omitempty"`
	Events        json.RawMessage `json:"events,omitempty"`
	Status        string          `json:"status,omitempty"`
	Packaging     string          `json:"packaging,omitempty"`
	Language      string          `json:"language,omitempty"`
	Script        string          `json:"script,omitempty"`
	SourceType    string          `json:"source_type,omitempty"`
	MediaType     string          `json:"media_type,omitempty"`
	AlbumTypes    []string        `json:"album_types,omitempty"`
	Compilation   *bool           `json:"compilation,omitempty"`
	Genres        []string        `json:"genres,omitempty"`
	Barcodes      []string        `json:"barcodes,omitempty"`
	Labels        []label         `json:"labels,omitempty"`
	TotalDiscs    int             `json:"total_discs,omitempty"`
	MediaComplete *bool           `json:"media_complete,omitempty"`
	Media         json.RawMessage `json:"media,omitempty"`
	Group         json.RawMessage `json:"group,omitempty"`
	Aliases       json.RawMessage `json:"aliases,omitempty"`
	RoleCredits   json.RawMessage `json:"role_credits,omitempty"`
	Identifiers   json.RawMessage `json:"identifiers,omitempty"`
}

type label struct {
	ID            string          `json:"id,omitempty"`
	Name          string          `json:"name,omitempty"`
	CatalogNumber string          `json:"catalog_number,omitempty"`
	Identifiers   json.RawMessage `json:"identifiers,omitempty"`
}

type evidence struct {
	Paths     []string `json:"paths"`
	SourceURL string   `json:"source_url"`
	Author    string   `json:"author,omitempty"`
}

type candidate struct {
	ExternalID         string            `json:"external_id"`
	Title              string            `json:"title"`
	Artists            []string          `json:"artists"`
	ArtistIDs          []string          `json:"artist_ids,omitempty"`
	Album              string            `json:"album,omitempty"`
	AlbumID            string            `json:"album_id,omitempty"`
	AlbumArtists       []string          `json:"album_artists,omitempty"`
	TrackNumber        int               `json:"track_number,omitempty"`
	TrackNumberText    string            `json:"track_number_text,omitempty"`
	DiscNumber         int               `json:"disc_number,omitempty"`
	TotalTracks        int               `json:"total_tracks,omitempty"`
	DurationSeconds    int               `json:"duration_seconds,omitempty"`
	DurationMS         int               `json:"duration_ms,omitempty"`
	Year               int               `json:"year,omitempty"`
	ReleaseDate        string            `json:"release_date,omitempty"`
	Genre              string            `json:"genre,omitempty"`
	Genres             []string          `json:"genres,omitempty"`
	ISRC               string            `json:"isrc,omitempty"`
	ISRCs              []string          `json:"isrcs,omitempty"`
	Aliases            []string          `json:"aliases,omitempty"`
	LocalizedAliases   json.RawMessage   `json:"localized_aliases,omitempty"`
	Identifiers        json.RawMessage   `json:"identifiers,omitempty"`
	ArtistCredits      []credit          `json:"artist_credits,omitempty"`
	AlbumArtistCredits []credit          `json:"album_artist_credits,omitempty"`
	RoleCredits        json.RawMessage   `json:"role_credits,omitempty"`
	Recording          *recording        `json:"recording,omitempty"`
	Release            *release          `json:"release,omitempty"`
	Works              json.RawMessage   `json:"works,omitempty"`
	CoverURL           string            `json:"cover_url,omitempty"`
	Artwork            []json.RawMessage `json:"artwork,omitempty"`
	LyricRefs          json.RawMessage   `json:"lyric_refs,omitempty"`
	SourceURL          string            `json:"source_url"`
	Evidence           []evidence        `json:"evidence,omitempty"`
	Raw                json.RawMessage   `json:"raw,omitempty"`
}

func (a archiveAlbum) release() (*release, []evidence) {
	if a.Pressing == nil {
		return nil, nil
	}
	r := a.Pressing.release
	var sources []evidence
	for i, imprint := range a.Pressing.Imprints {
		r.Labels = append(r.Labels, label{
			ID: imprint.Code, Name: imprint.Name, CatalogNumber: imprint.Catalog, Identifiers: imprint.IDs,
		})
		if imprint.Booklet != nil {
			sources = append(sources, evidence{
				Paths:     []string{"/release/labels/" + strconv.Itoa(i) + "/catalog_number"},
				SourceURL: imprint.Booklet.Page,
				Author:    imprint.Booklet.Author,
			})
		}
	}
	return &r, sources
}

func (song archiveSong) candidate(album archiveAlbum, release *release, sources []evidence) candidate {
	artists := make([]string, len(song.Performers))
	var artistIDs []string
	for i, performer := range song.Performers {
		artists[i] = performer.Name
		if performer.ID != "" {
			if artistIDs == nil {
				artistIDs = make([]string, len(song.Performers))
			}
			artistIDs[i] = performer.ID
		}
	}
	albumArtists := make([]string, 0, len(album.Credits))
	for _, performer := range album.Credits {
		albumArtists = append(albumArtists, performer.Name)
	}
	var master *recording
	if song.Master != nil {
		r := song.Master.recording
		r.DurationMS = song.Master.LengthMS
		master = &r
	}
	return candidate{
		ExternalID: strconv.Itoa(song.Number), Title: song.Name, Artists: artists, ArtistIDs: artistIDs,
		Album: album.Name, AlbumID: album.Code, AlbumArtists: albumArtists, TrackNumber: song.Index,
		TrackNumberText: song.PrintedIndex, DiscNumber: song.Disc, TotalTracks: album.TrackCount,
		DurationSeconds: song.Playback.Seconds, DurationMS: song.Playback.Milliseconds,
		Year: album.IssuedYear, ReleaseDate: album.Issued, Genre: song.PrimaryStyle, Genres: song.Styles,
		ISRC: song.PrimaryISRC, ISRCs: song.Codes, Aliases: song.AlternateNames, LocalizedAliases: song.LocalizedNames,
		Identifiers: song.ArchiveIDs, ArtistCredits: song.Performers, AlbumArtistCredits: album.Credits,
		RoleCredits: song.Musicians, Recording: master, Release: release, Works: song.Compositions,
		CoverURL: album.Jacket, Artwork: slices.Concat(album.Images, song.Images), LyricRefs: song.Lyrics, SourceURL: song.Page,
		Evidence: sources, Raw: song.Archive,
	}
}
