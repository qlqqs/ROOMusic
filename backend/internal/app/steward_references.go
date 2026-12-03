package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
)

type stewardReferenceResolver struct {
	catalog  *catalog.Store
	personal *personal.Service
	sources  *curation.Sources
}

func (s stewardReferenceResolver) ResolveReferences(ctx context.Context, userID string, request stewardapi.ReferenceRequest) (stewardapi.ReferenceResponse, error) {
	var result stewardapi.ReferenceResponse
	albums, err := s.catalog.LoadReleaseGroupSummaries(ctx, request.Albums)
	if err != nil {
		return result, err
	}
	result.Albums = make(map[string]stewardapi.AlbumReference, len(albums))
	for id, album := range albums {
		if !album.Available {
			continue
		}
		release := album.Representative
		artist := release.Artist
		if release.AlbumArtist != nil {
			artist = *release.AlbumArtist
		}
		result.Albums[id] = stewardapi.AlbumReference{
			ID: id, Title: release.AlbumTitle, AlbumArtist: artist, Year: release.Year, ReleaseCount: album.ReleaseCount,
			RepresentativeReleaseID: release.ID, Formats: referenceFormats(release.MediaType), Artwork: referenceArtwork(release.Artwork),
		}
	}
	releases, err := s.catalog.LoadReleaseSummaries(ctx, request.Releases)
	if err != nil {
		return result, err
	}
	result.Releases = make(map[string]stewardapi.ReleaseReference, len(releases))
	for id, release := range releases {
		result.Releases[id] = stewardapi.ReleaseReference{
			ID: id, GroupID: release.GroupID, Title: release.Title, Edition: release.Edition, Year: release.Year,
			Country: release.Country, Label: release.Label, TrackCount: release.TrackCount,
			Formats: referenceFormats(release.MediaType), Artwork: referenceArtwork(release.Artwork),
		}
	}
	tracks, err := s.catalog.LoadTrackSummaries(ctx, request.Tracks)
	if err != nil {
		return result, err
	}
	result.Tracks = make(map[string]stewardapi.TrackReference, len(tracks))
	for id, track := range tracks {
		if track.Present {
			result.Tracks[id] = stewardapi.TrackReference{
				ID: id, Title: track.Title, Artist: track.Artist, GroupID: track.GroupID, ReleaseID: track.Release.ID,
				DurationSeconds: track.DurationSeconds, Artwork: referenceArtwork(track.Release.Artwork),
			}
		}
	}
	result.Artists, err = s.resolveReferenceArtists(ctx, request.Artists)
	if err != nil {
		return result, err
	}
	playlists, err := s.personal.LoadPlaylistSummaries(ctx, userID, request.Playlists)
	if err != nil {
		return result, err
	}
	result.Playlists = make(map[string]stewardapi.PlaylistReference, len(playlists))
	for _, playlist := range playlists {
		artworks := make([]stewardapi.ReferenceArtwork, 0, len(playlist.CoverGroups))
		for _, group := range playlist.CoverGroups {
			if image := referenceArtwork(group.Artwork); image != nil {
				artworks = append(artworks, *image)
			}
		}
		result.Playlists[playlist.ID] = stewardapi.PlaylistReference{
			ID: playlist.ID, Name: playlist.Name, TrackCount: playlist.TrackCount, Artworks: artworks,
		}
	}
	result.ExternalReleases, err = s.resolveExternalReferences(ctx, request.ExternalReleases)
	return result, err
}

func (s stewardReferenceResolver) resolveReferenceArtists(ctx context.Context, ids []string) (map[string]stewardapi.ArtistReference, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	artists, err := s.catalog.LoadArtistSummaries(ctx, ids)
	if errors.Is(err, catalog.ErrArtistCatalogPreparing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(artists))
	for _, id := range ids {
		artist := artists[id]
		if artist.Available && artist.Image != nil {
			keys = append(keys, *artist.Image)
		}
	}
	images, err := s.catalog.LoadArtistArtworks(ctx, keys)
	if err != nil {
		return nil, err
	}
	result := make(map[string]stewardapi.ArtistReference, len(artists))
	for _, id := range ids {
		artist := artists[id]
		if !artist.Available {
			continue
		}
		item := stewardapi.ArtistReference{ID: id, Name: artist.Name, AlbumCount: artist.AlbumCount}
		if artist.Image != nil {
			item.Artwork = referenceArtwork(images[*artist.Image])
		}
		result[id] = item
	}
	return result, nil
}

func (s stewardReferenceResolver) resolveExternalReferences(ctx context.Context, mbids []string) (map[string]stewardapi.ExternalReleaseReference, error) {
	snapshots, err := s.sources.LoadMusicBrainzReleaseSnapshots(ctx, mbids)
	if err != nil {
		return nil, err
	}
	result := make(map[string]stewardapi.ExternalReleaseReference, len(snapshots))
	resolved := make([]string, 0, len(snapshots))
	for mbid, raw := range snapshots {
		var release musicbrainz.Entity
		if err := json.Unmarshal(raw, &release); err != nil {
			return nil, fmt.Errorf("decode cached MusicBrainz release: %w", err)
		}
		if !strings.EqualFold(release.ID, mbid) || strings.TrimSpace(release.Title) == "" {
			continue
		}
		result[mbid] = externalReleaseReference(mbid, release)
		resolved = append(resolved, mbid)
	}
	images, err := s.catalog.LoadMusicBrainzReleaseArtworks(ctx, resolved)
	if err != nil {
		return nil, err
	}
	for mbid, image := range images {
		item := result[mbid]
		item.Artwork = referenceArtwork(image)
		result[mbid] = item
	}
	return result, nil
}

func externalReleaseReference(mbid string, release musicbrainz.Entity) stewardapi.ExternalReleaseReference {
	item := stewardapi.ExternalReleaseReference{
		MBID: mbid, Title: release.Title, Country: release.Country,
		Formats: []string{}, URL: "https://musicbrainz.org/release/" + mbid,
	}
	var credit strings.Builder
	for _, artist := range release.ArtistCredit {
		name := artist.Name
		if name == "" {
			name = artist.Artist.Name
		}
		credit.WriteString(name)
		credit.WriteString(artist.JoinPhrase)
	}
	item.Artist = credit.String()
	if release.Date != "" {
		item.Date = &release.Date
	}
	labels := []string{}
	for _, info := range release.LabelInfo {
		if name := strings.TrimSpace(info.Label.Name); name != "" && !slices.Contains(labels, name) {
			labels = append(labels, name)
		}
	}
	item.Label = strings.Join(labels, " / ")
	for _, medium := range release.Media {
		if format := strings.TrimSpace(medium.Format); format != "" && !slices.Contains(item.Formats, format) {
			item.Formats = append(item.Formats, format)
		}
		if medium.DeclaredTrackCount != nil {
			item.TrackCount += medium.TrackCount
		} else {
			item.TrackCount += len(medium.Tracks)
		}
	}
	if release.TrackCount != nil {
		item.TrackCount = *release.TrackCount
	}
	return item
}

func referenceFormats(mediaType *string) []string {
	if mediaType == nil {
		return []string{}
	}
	return []string{*mediaType}
}

func referenceArtwork(image *catalog.ReleaseArtwork) *stewardapi.ReferenceArtwork {
	return (*stewardapi.ReferenceArtwork)(image)
}
