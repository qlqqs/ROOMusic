package plugins

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

const albumTracksLimit = 200

func (p *Source) AlbumTracks(ctx context.Context, albumID, cursor string) (sources.AlbumTracksPage, error) {
	if !slices.Contains(p.Capabilities, sources.AlbumTracks) {
		return sources.AlbumTracksPage{}, sources.ErrUnavailable
	}
	if strings.TrimSpace(albumID) == "" {
		return sources.AlbumTracksPage{}, sources.ErrInvalidQuery
	}
	query := struct {
		AlbumID string `json:"album_id"`
		Cursor  string `json:"cursor,omitempty"`
		Limit   int    `json:"limit"`
	}{albumID, cursor, albumTracksLimit}
	var result sources.AlbumTracksPage
	err := p.callDecoded(ctx, string(sources.AlbumTracks), query, func(raw []byte) bool {
		var ok bool
		result, ok = p.decodeAlbumTracks(raw, albumID)
		return ok
	})
	if err != nil {
		return sources.AlbumTracksPage{}, err
	}
	return result, nil
}

func (p *Source) decodeAlbumTracks(raw []byte, albumID string) (sources.AlbumTracksPage, bool) {
	if !utf8.Valid(raw) {
		return sources.AlbumTracksPage{}, false
	}
	d := trackDecoder{source: p}
	page := readTrackObject(&d, raw, d.albumPage)
	if d.invalid || page.AlbumID != albumID {
		return sources.AlbumTracksPage{}, false
	}
	return page, true
}

func (d *trackDecoder) albumPage(obj trackObject) sources.AlbumTracksPage {
	page := sources.AlbumTracksPage{
		AlbumID:     d.id(obj.take("album_id")),
		TotalDiscs:  d.count(obj.take("total_discs")),
		TotalTracks: d.count(obj.take("total_tracks")),
		NextCursor:  d.text(obj.take("next_cursor")),
		SourceURL:   d.url(obj.take("source_url")),
		Artwork:     trackObjects(d, obj.take("artwork"), d.artwork),
		Media:       trackObjects(d, obj.take("media"), d.albumMedium),
	}
	complete := d.boolean(obj.take("complete"))
	if complete == nil || page.SourceURL == "" || page.TotalDiscs < 1 || page.TotalTracks < 1 || page.Media == nil {
		d.fail(obj.path)
		return page
	}
	page.Complete = *complete
	positions := make(map[int]bool, len(page.Media))
	rows := 0
	for _, disc := range page.Media {
		if positions[disc.Position] || disc.Position > page.TotalDiscs {
			obj.fail("media")
		}
		positions[disc.Position] = true
		rows += len(disc.Tracks)
	}
	if rows > albumTracksLimit {
		obj.fail("media")
	}
	return page
}

func (d *trackDecoder) albumMedium(obj trackObject) sources.AlbumMedium {
	if obj.fields["track_count"] == nil {
		obj.fail("track_count")
	}
	m := d.mediumFields(obj)
	tracks := trackObjects(d, obj.take("tracks"), d.albumTrack)
	if tracks == nil {
		obj.fail("tracks")
	}
	positions := make(map[int]bool, len(tracks))
	for _, track := range tracks {
		if positions[track.TrackNumber] {
			obj.fail("tracks")
		}
		positions[track.TrackNumber] = true
	}
	return sources.AlbumMedium{Position: m.Position, Title: m.Title, Format: m.Format, TrackCount: m.TrackCount, DiscIDs: m.DiscIDs, Tracks: tracks}
}

func (d *trackDecoder) albumTrack(obj trackObject) sources.AlbumTrack {
	v := sources.AlbumTrack{
		ExternalID:      d.id(obj.take("external_id")),
		TrackNumber:     d.count(obj.take("track_number")),
		TrackNumberText: d.text(obj.take("track_number_text")),
		Title:           d.name(obj.take("title")),
		Artists:         trackList(d, obj.take("artists"), d.name),
		ArtistCredits:   trackObjects(d, obj.take("artist_credits"), d.artist),
		DurationMS:      d.count(obj.take("duration_ms")),
		DurationSeconds: d.count(obj.take("duration_seconds")),
		Recording:       trackOptional(d, obj.take("recording"), d.recording),
		ISRCs:           trackList(d, obj.take("isrcs"), d.name),
		Works:           trackObjects(d, obj.take("works"), d.work),
		LyricRefs:       trackObjects(d, obj.take("lyric_refs"), d.lyric),
	}
	switch {
	case strings.TrimSpace(v.ExternalID) == "":
		obj.fail("external_id")
	case v.TrackNumber < 1:
		obj.fail("track_number")
	case len(v.Artists) == 0 && len(v.ArtistCredits) == 0:
		obj.fail("artists")
	case v.DurationSeconds > math.MaxInt64/1000:
		obj.fail("duration_seconds")
	}
	return v
}
