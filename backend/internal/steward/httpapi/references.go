package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const referenceLimit = 50

type ReferenceRequest struct {
	Albums           []string `json:"albums"`
	Releases         []string `json:"releases"`
	Tracks           []string `json:"tracks"`
	Artists          []string `json:"artists"`
	Playlists        []string `json:"playlists"`
	ExternalReleases []string `json:"external_releases"`
}

type ReferenceResponse struct {
	Albums           map[string]AlbumReference           `json:"albums"`
	Releases         map[string]ReleaseReference         `json:"releases"`
	Tracks           map[string]TrackReference           `json:"tracks"`
	Artists          map[string]ArtistReference          `json:"artists"`
	Playlists        map[string]PlaylistReference        `json:"playlists"`
	ExternalReleases map[string]ExternalReleaseReference `json:"external_releases"`
}

type ReferenceArtwork struct {
	ResourceID string `json:"resource_id"`
	MIME       string `json:"mime"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
}

type AlbumReference struct {
	ID                      string            `json:"id"`
	Title                   string            `json:"title"`
	AlbumArtist             string            `json:"album_artist"`
	Year                    *int              `json:"year"`
	ReleaseCount            int               `json:"release_count"`
	RepresentativeReleaseID string            `json:"representative_release_id"`
	Formats                 []string          `json:"formats"`
	Artwork                 *ReferenceArtwork `json:"artwork"`
}

type ReleaseReference struct {
	ID         string            `json:"id"`
	GroupID    string            `json:"group_id"`
	Title      string            `json:"title"`
	Edition    *string           `json:"edition"`
	Year       *int              `json:"year"`
	Country    *string           `json:"country"`
	Label      *string           `json:"label"`
	Formats    []string          `json:"formats"`
	TrackCount int64             `json:"track_count"`
	Artwork    *ReferenceArtwork `json:"artwork"`
}

type TrackReference struct {
	ID              string            `json:"id"`
	Title           string            `json:"title"`
	Artist          string            `json:"artist"`
	GroupID         string            `json:"group_id"`
	ReleaseID       string            `json:"release_id"`
	DurationSeconds *float64          `json:"duration_seconds"`
	Artwork         *ReferenceArtwork `json:"artwork"`
}

type ArtistReference struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	AlbumCount int64             `json:"album_count"`
	Artwork    *ReferenceArtwork `json:"artwork"`
}

type PlaylistReference struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	TrackCount int64              `json:"track_count"`
	Artworks   []ReferenceArtwork `json:"artworks"`
}

type ExternalReleaseReference struct {
	MBID       string            `json:"mbid"`
	Title      string            `json:"title"`
	Artist     string            `json:"artist"`
	Date       *string           `json:"date"`
	Country    string            `json:"country"`
	Label      string            `json:"label"`
	TrackCount int               `json:"track_count"`
	Formats    []string          `json:"formats"`
	URL        string            `json:"url"`
	Artwork    *ReferenceArtwork `json:"artwork"`
}

// ReferenceResolver 读取调用者可见的引用摘要。
type ReferenceResolver interface {
	ResolveReferences(ctx context.Context, userID string, request ReferenceRequest) (ReferenceResponse, error)
}

func (h *Handlers) WithReferenceResolver(resolver ReferenceResolver) *Handlers {
	h.references = resolver
	return h
}

func (h *Handlers) resolveReferences(w http.ResponseWriter, r *http.Request, user identity.User) {
	request, ok := readReferenceRequest(w, r)
	if !ok {
		return
	}
	result := ReferenceResponse{}
	if len(request.Albums)+len(request.Releases)+len(request.Tracks)+len(request.Artists)+len(request.Playlists)+len(request.ExternalReleases) != 0 {
		var err error
		result, err = h.references.ResolveReferences(r.Context(), user.ID, request)
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
	}
	result.Albums = referenceMap(result.Albums)
	result.Releases = referenceMap(result.Releases)
	result.Tracks = referenceMap(result.Tracks)
	result.Artists = referenceMap(result.Artists)
	result.Playlists = referenceMap(result.Playlists)
	result.ExternalReleases = referenceMap(result.ExternalReleases)
	httpserver.WriteJSON(w, http.StatusOK, result)
}

func referenceMap[T any](items map[string]T) map[string]T {
	if items == nil {
		return map[string]T{}
	}
	return items
}

func readReferenceRequest(w http.ResponseWriter, r *http.Request) (ReferenceRequest, bool) {
	var request ReferenceRequest
	var fields map[string][]string
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	invalid := func() (ReferenceRequest, bool) {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_request", i18n.T("引用摘要请求无效。", "The reference summary request is invalid."))
		return ReferenceRequest{}, false
	}
	if err != nil || !utf8.Valid(raw) || httpserver.UniqueJSONObject(raw) != nil || json.Unmarshal(raw, &fields) != nil {
		return invalid()
	}
	targets := map[string]*[]string{
		"albums": &request.Albums, "releases": &request.Releases, "tracks": &request.Tracks,
		"artists": &request.Artists, "playlists": &request.Playlists, "external_releases": &request.ExternalReleases,
	}
	for name, ids := range fields {
		target, ok := targets[name]
		if !ok || ids == nil {
			return invalid()
		}
		seen := make(map[string]bool, min(len(ids), referenceLimit))
		for _, id := range ids {
			if !uuid.Valid(id) {
				return invalid()
			}
			id = strings.ToLower(id)
			if seen[id] {
				continue
			}
			if len(seen) == referenceLimit {
				return invalid()
			}
			seen[id] = true
			*target = append(*target, id)
		}
	}
	return request, true
}
