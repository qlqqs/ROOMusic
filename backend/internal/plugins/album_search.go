package plugins

import (
	"context"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (p *Source) SearchAlbums(ctx context.Context, q sources.AlbumQuery) (sources.AlbumSearchResult, error) {
	if !slices.Contains(p.Capabilities, sources.AlbumSearch) {
		return sources.AlbumSearchResult{}, sources.ErrUnavailable
	}
	limit := 10
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 50 || q.TrackCount < 0 {
		return sources.AlbumSearchResult{}, sources.ErrInvalidQuery
	}
	if strings.TrimSpace(q.Title) == "" {
		return sources.AlbumSearchResult{}, sources.ErrNotFound
	}
	q.Limit = &limit
	var result sources.AlbumSearchResult
	err := p.callDecoded(ctx, string(sources.AlbumSearch), q, func(raw []byte) bool {
		header, items, ok := decodeSearch(p, raw, limit, (*trackDecoder).albumCandidate)
		result = sources.AlbumSearchResult{Total: header.total, TotalKnown: header.totalKnown, Complete: header.complete, Items: items}
		return ok
	})
	if err != nil {
		return sources.AlbumSearchResult{}, err
	}
	return result, nil
}

func (d *trackDecoder) albumCandidate(obj trackObject) sources.AlbumCandidate {
	v := sources.AlbumCandidate{
		Source:        "plugin:" + d.source.Manifest.ID,
		ExternalID:    d.id(obj.take("external_id")),
		Title:         d.name(obj.take("title")),
		Artists:       trackList(d, obj.take("artists"), d.name),
		SourceURL:     d.url(obj.take("source_url")),
		ArtistCredits: trackObjects(d, obj.take("artist_credits"), d.artist),
		TotalTracks:   d.count(obj.take("total_tracks")),
		Year:          d.count(obj.take("year")),
		ReleaseDate:   d.date(obj.take("release_date")),
		Release:       trackOptional(d, obj.take("release"), d.release),
		Artwork:       trackObjects(d, obj.take("artwork"), d.artwork),
		CoverURL:      d.imageURL(obj.take("cover_url")),
		Raw:           obj.take("raw"),
	}
	switch {
	case strings.TrimSpace(v.ExternalID) == "":
		obj.fail("external_id")
	case len(v.Artists) == 0:
		obj.fail("artists")
	case v.SourceURL == "":
		obj.fail("source_url")
	case v.Year > 9999:
		obj.fail("year")
	case v.Raw != nil && (v.Raw[0] != '{' || len(v.Raw) > 8<<10):
		obj.fail("raw")
	}
	return v
}
