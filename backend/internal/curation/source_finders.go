package curation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type guardedFinders struct {
	registration SourceRegistration
	gate         *Sources
}

func (g guardedFinders) background(ctx context.Context) (context.Context, error) {
	permit := func(ctx context.Context) error { return g.gate.Check(ctx, g.registration.Declaration.ID) }
	if err := permit(ctx); err != nil {
		return nil, err
	}
	return sources.WithBackground(ctx, permit), nil
}

func (s *Sources) SearchTracks(ctx context.Context, sourceID string, query sources.TrackSearchQuery) (sources.TrackSearchResult, error) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Tracks == nil || !slices.Contains(r.Declaration.Capabilities, sources.TrackSearch) {
		return sources.TrackSearchResult{}, sources.ErrUnavailable
	}
	return withSourceKeys(ctx, guardedFinders{registration: r, gate: s}, func(ctx context.Context) (sources.TrackSearchResult, error) {
		return r.Tracks.SearchTracks(ctx, query)
	})
}

type guardedAlbum struct{ guardedFinders }

func (s *Sources) LookupFileID(ctx context.Context, sourceID string, q sources.FileIDQuery) (sources.AlbumSearchResult, error) {
	r, ok := s.lookup(sourceID)
	if !ok || r.FileIDs == nil || !slices.Contains(r.Declaration.Capabilities, sources.FileIDLookup) {
		return sources.AlbumSearchResult{}, sources.ErrUnavailable
	}
	return withSourceKeys(ctx, guardedFinders{registration: r, gate: s}, func(ctx context.Context) (sources.AlbumSearchResult, error) {
		return r.FileIDs.LookupFileID(ctx, q)
	})
}

func (s *Sources) PluginAlbumFinder(ctx context.Context, id string, capability sources.Capability) (sources.AlbumFinder, SourceSettings, error) {
	r, ok := s.lookup(id)
	if !pluginLinkSource(id) || !ok || r.Albums == nil || !slices.Contains(r.Declaration.Capabilities, capability) {
		return nil, SourceSettings{}, operations.Invalid("invalid_input", i18n.T("请选择支持此专辑所需功能的插件来源。", "Select a plugin source that supports the features this album needs."))
	}
	if err := s.Check(ctx, id); err != nil {
		return nil, SourceSettings{}, err
	}
	return guardedAlbum{guardedFinders{registration: r, gate: s}}, SourceSettings{ID: id, Name: r.Declaration.Name, PluginHash: r.PluginHash}, nil
}

func (s *Sources) AlbumFinder(sourceID string) (sources.AlbumFinder, bool) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Albums == nil || !slices.Contains(r.Declaration.Capabilities, sources.AlbumSearch) && !slices.Contains(r.Declaration.Capabilities, sources.AlbumTracks) {
		return nil, false
	}
	return guardedAlbum{guardedFinders{registration: r, gate: s}}, true
}

func (g guardedAlbum) SearchAlbums(ctx context.Context, query sources.AlbumQuery) (sources.AlbumSearchResult, error) {
	if !slices.Contains(g.registration.Declaration.Capabilities, sources.AlbumSearch) {
		return sources.AlbumSearchResult{}, sources.ErrUnavailable
	}
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) (sources.AlbumSearchResult, error) {
		return g.registration.Albums.SearchAlbums(ctx, query)
	})
}

func (g guardedAlbum) AlbumTracks(ctx context.Context, albumID, cursor string) (sources.AlbumTracksPage, error) {
	if !slices.Contains(g.registration.Declaration.Capabilities, sources.AlbumTracks) {
		return sources.AlbumTracksPage{}, sources.ErrUnavailable
	}
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) (sources.AlbumTracksPage, error) {
		return g.registration.Albums.AlbumTracks(ctx, albumID, cursor)
	})
}

type guardedRelease struct{ guardedFinders }

func (s *Sources) ReleaseFinder(sourceID string) (sources.ReleaseFinder, bool) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Releases == nil || !slices.Contains(r.Declaration.Capabilities, sources.ReleaseLookup) {
		return nil, false
	}
	base := guardedRelease{guardedFinders{registration: r, gate: s}}
	if pages, ok := r.Releases.(ReleasePageFinder); ok {
		paged := guardedReleasePages{guardedRelease: base, pages: pages}
		if groups, ok := r.Releases.(ReleaseGroupFinder); ok {
			return guardedReleaseGroups{guardedReleasePages: paged, groups: groups}, true
		}
		return paged, true
	}
	return base, true
}

// ReleaseGroupDetails 与版本读取共用同一来源闸门。Complete 只对完整的版本清单为真。
type ReleaseGroupDetails = sources.ReleaseGroupDetails

func (s *Sources) ReleaseGroupDetails(ctx context.Context, sourceID, groupID string) (ReleaseGroupDetails, error) {
	r, ok := s.lookup(sourceID)
	if !ok {
		return ReleaseGroupDetails{}, sources.ErrUnavailable
	}
	finder, ok := r.Releases.(interface {
		ReleaseGroupDetails(context.Context, string) (ReleaseGroupDetails, error)
	})
	if !ok {
		return ReleaseGroupDetails{}, sources.ErrUnavailable
	}
	ctx, err := (guardedFinders{registration: r, gate: s}).background(ctx)
	if err != nil {
		return ReleaseGroupDetails{}, err
	}
	return finder.ReleaseGroupDetails(ctx, groupID)
}

func (s *Sources) GroupMetadata(ctx context.Context, sourceID, groupID string) (sources.Group, error) {
	r, ok := s.lookup(sourceID)
	if !ok {
		return sources.Group{}, sources.ErrUnavailable
	}
	f, ok := r.Releases.(interface {
		GroupMetadata(context.Context, string) (sources.Group, error)
	})
	if !ok {
		return sources.Group{}, nil
	}
	ctx, err := (guardedFinders{registration: r, gate: s}).background(ctx)
	if err != nil {
		return sources.Group{}, err
	}
	group, err := f.GroupMetadata(ctx, groupID)
	if errors.Is(err, sources.ErrNotFound) {
		return sources.Group{}, nil
	}
	return group, err
}

func (s *Sources) ReleaseGroupEditions(ctx context.Context, sourceID, groupID string) ([]string, bool, error) {
	group, err := s.ReleaseGroupDetails(ctx, sourceID, groupID)
	if err != nil {
		return nil, false, err
	}
	ids := make([]string, 0, len(group.Editions))
	for _, edition := range group.Editions {
		ids = append(ids, edition.ID)
	}
	return ids, group.Complete, nil
}

type guardedReleasePages struct {
	guardedRelease
	pages ReleasePageFinder
}

func (g guardedReleasePages) SearchReleasePage(ctx context.Context, query ReleaseSearch) (ReleasePage, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return ReleasePage{}, err
	}
	return g.pages.SearchReleasePage(ctx, query)
}

type guardedReleaseGroups struct {
	guardedReleasePages
	groups ReleaseGroupFinder
}

func (g guardedReleaseGroups) SearchReleaseGroupPage(ctx context.Context, q ReleaseGroupSearch) (ReleaseGroupPage, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return ReleaseGroupPage{}, err
	}
	return g.groups.SearchReleaseGroupPage(ctx, q)
}

func (g guardedReleaseGroups) ReleaseGroupDetails(ctx context.Context, id string) (ReleaseGroupDetails, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return ReleaseGroupDetails{}, err
	}
	if f, ok := g.groups.(interface {
		ReleaseGroupForMatch(context.Context, string) (ReleaseGroupDetails, error)
	}); ok {
		return f.ReleaseGroupForMatch(ctx, id)
	}
	return g.groups.ReleaseGroupDetails(ctx, id)
}

// 整理读取完整发行时保存原文；相同请求只保留最新响应。
func (g guardedRelease) releaseDetails() sources.ReleaseFinder {
	finder := g.registration.Releases
	capturing, ok := finder.(interface {
		WithReleaseSnapshots(func(context.Context, string, string, json.RawMessage, time.Time) error) sources.ReleaseFinder
	})
	if !ok {
		return finder
	}
	return capturing.WithReleaseSnapshots(func(ctx context.Context, id, request string, body json.RawMessage, fetchedAt time.Time) error {
		_, err := g.gate.db.ExecContext(ctx, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
 VALUES($1,'release',$2,$3,$4,$5) ON CONFLICT(source,entity_type,entity_id,request)
 DO UPDATE SET body=excluded.body,fetched_at=excluded.fetched_at
 WHERE external_snapshots.fetched_at < excluded.fetched_at`, g.registration.Declaration.ID, id, request, body, fetchedAt)
		return err
	})
}

func (g guardedRelease) ReleaseByID(ctx context.Context, id string) (sources.Release, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return sources.Release{}, err
	}
	return g.releaseDetails().ReleaseByID(ctx, id)
}

func (g guardedRelease) ReleasesByBarcode(ctx context.Context, barcode string) ([]sources.Release, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return nil, err
	}
	return g.registration.Releases.ReleasesByBarcode(ctx, barcode)
}

func (g guardedRelease) ReleasesByCatalog(ctx context.Context, catalogNumber, label string) ([]sources.Release, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return nil, err
	}
	return g.registration.Releases.ReleasesByCatalog(ctx, catalogNumber, label)
}

func (g guardedRelease) ReleasesByDisc(ctx context.Context, toc sources.DiscTOC) (sources.DiscMatch, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return sources.DiscMatch{}, err
	}
	return g.releaseDetails().ReleasesByDisc(ctx, toc)
}

func (g guardedRelease) SearchReleases(ctx context.Context, query sources.ReleaseQuery) ([]sources.Release, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return nil, err
	}
	return g.registration.Releases.SearchReleases(ctx, query)
}

type guardedRecording struct{ guardedFinders }

func (s *Sources) RecordingFinder(sourceID string) (sources.RecordingFinder, bool) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Recordings == nil || !slices.Contains(r.Declaration.Capabilities, sources.RecordingLookup) {
		return nil, false
	}
	base := guardedRecording{guardedFinders{registration: r, gate: s}}
	if pages, ok := r.Recordings.(RecordingPageFinder); ok {
		return guardedRecordingPages{guardedRecording: base, pages: pages}, true
	}
	return base, true
}

type guardedRecordingPages struct {
	guardedRecording
	pages RecordingPageFinder
}

func (g guardedRecordingPages) SearchRecordingPage(ctx context.Context, query RecordingSearch) (RecordingPage, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return RecordingPage{}, err
	}
	return g.pages.SearchRecordingPage(ctx, query)
}

func (g guardedRecording) RecordingByID(ctx context.Context, id string) (sources.Recording, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return sources.Recording{}, err
	}
	return g.registration.Recordings.RecordingByID(ctx, id)
}

func (g guardedRecording) RecordingsByISRC(ctx context.Context, isrc string) ([]sources.Recording, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return nil, err
	}
	return g.registration.Recordings.RecordingsByISRC(ctx, isrc)
}

func (g guardedRecording) SearchRecordings(ctx context.Context, query sources.RecordingQuery) ([]sources.Recording, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return nil, err
	}
	return g.registration.Recordings.SearchRecordings(ctx, query)
}

type guardedArtist struct{ guardedFinders }

func (s *Sources) ArtistFinder(sourceID string) (sources.ArtistFinder, bool) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Artists == nil || !slices.Contains(r.Declaration.Capabilities, sources.ArtistLookup) {
		return nil, false
	}
	base := guardedArtist{guardedFinders{registration: r, gate: s}}
	if pages, ok := r.Artists.(ArtistPageFinder); ok {
		return guardedArtistPages{guardedArtist: base, pages: pages}, true
	}
	return base, true
}

type guardedArtistPages struct {
	guardedArtist
	pages ArtistPageFinder
}

func (g guardedArtistPages) SearchArtistPage(ctx context.Context, query string) (ArtistPage, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return ArtistPage{}, err
	}
	return g.pages.SearchArtistPage(ctx, query)
}

func (g guardedArtist) ArtistByID(ctx context.Context, id string) (sources.Artist, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return sources.Artist{}, err
	}
	return g.registration.Artists.ArtistByID(ctx, id)
}

func (g guardedArtist) SearchArtists(ctx context.Context, name string) ([]sources.Artist, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return nil, err
	}
	return g.registration.Artists.SearchArtists(ctx, name)
}

func (s *Sources) PluginImage(ctx context.Context, sourceID, url string) ([]byte, error) {
	r, ok := s.lookup(sourceID)
	if !ok || r.DownloadImage == nil {
		return nil, sources.ErrNotFound
	}
	return withSourceKeys(ctx, guardedFinders{registration: r, gate: s}, func(ctx context.Context) ([]byte, error) { return r.DownloadImage(ctx, url) })
}

type guardedCover struct{ guardedFinders }

func (s *Sources) CoverFinder(sourceID string) (sources.CoverFinder, bool) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Covers == nil || !slices.Contains(r.Declaration.Capabilities, sources.CoverArt) {
		return nil, false
	}
	return guardedCover{guardedFinders{registration: r, gate: s}}, true
}

func (g guardedCover) Covers(ctx context.Context, target sources.CoverTarget) ([]sources.CoverImage, error) {
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) ([]sources.CoverImage, error) {
		return g.registration.Covers.Covers(ctx, target)
	})
}

func (g guardedCover) FrontCover(ctx context.Context, target sources.CoverTarget) (sources.CoverFile, error) {
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) (sources.CoverFile, error) {
		return g.registration.Covers.FrontCover(ctx, target)
	})
}

type guardedLyrics struct{ guardedFinders }

func (s *Sources) LyricsFinder(sourceID string) (sources.LyricsFinder, bool) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Lyrics == nil || !slices.Contains(r.Declaration.Capabilities, sources.LyricsLookup) {
		return nil, false
	}
	return guardedLyrics{guardedFinders{registration: r, gate: s}}, true
}

func (g guardedLyrics) LyricsFor(ctx context.Context, query sources.LyricsQuery) (sources.Lyrics, error) {
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) (sources.Lyrics, error) { return g.registration.Lyrics.LyricsFor(ctx, query) })
}

func (g guardedLyrics) SearchLyrics(ctx context.Context, query sources.LyricsQuery) ([]sources.Lyrics, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return nil, err
	}
	return g.registration.Lyrics.SearchLyrics(ctx, query)
}

type guardedFingerprint struct{ guardedFinders }

func (s *Sources) FingerprintFinder(sourceID string) (sources.FingerprintFinder, bool) {
	r, ok := s.lookup(sourceID)
	if !ok || r.Fingerprints == nil || !slices.Contains(r.Declaration.Capabilities, sources.FingerprintLookup) {
		return nil, false
	}
	return guardedFingerprint{guardedFinders{registration: r, gate: s}}, true
}

func (g guardedFingerprint) LookupFingerprint(ctx context.Context, fp sources.Fingerprint) ([]sources.FingerprintMatch, error) {
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) ([]sources.FingerprintMatch, error) {
		return g.registration.Fingerprints.LookupFingerprint(ctx, fp)
	})
}

func withSourceKeys[T any](ctx context.Context, g guardedFinders, lookup func(context.Context) (T, error)) (T, error) {
	var zero T
	ctx, err := g.background(ctx)
	if err != nil {
		return zero, err
	}
	used := make(map[string]keyUse)
	rows, err := lookup(context.WithValue(ctx, keyUseContext{}, used))
	var invalid *sources.InvalidKeyError
	status := "valid"
	if errors.As(err, &invalid) {
		status = "invalid"
		d := g.registration.Declaration
		if _, adminKey := used[invalid.Name]; !adminKey && slices.Contains(d.OptionalKeys, invalid.Name) {
			g.gate.rejectedDefaults.Store(sourceKeyPurpose(d.ID, invalid.Name), true)
		}
	} else if err != nil {
		return rows, err
	}
	var names []string
	var ciphertexts [][]byte
	for _, name := range g.registration.Declaration.Keys {
		key, ok := used[name]
		if !ok || (invalid != nil && invalid.Name != name) || (invalid == nil && key.status != "unchecked") {
			continue
		}
		names = append(names, name)
		ciphertexts = append(ciphertexts, key.ciphertext)
	}
	if len(names) > 0 {
		if writeErr := g.gate.markKeys(ctx, g.registration.Declaration.ID, names, ciphertexts, status); writeErr != nil {
			return zero, writeErr
		}
	}
	return rows, err
}
