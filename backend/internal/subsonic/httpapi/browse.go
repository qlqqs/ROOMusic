package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/listening"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/playback/render"
	"github.com/qlqq/roomusic/backend/internal/similar"
	"github.com/qlqq/roomusic/backend/internal/subsonic"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type Browse struct {
	DailyMixValidUntil func() time.Time
	Similar            *similar.Service
	Scan               ScanControl
	Zones              *zones.Service
	Playback           *playback.Service
	Renderer           zones.SingleTrackRenderer
	Catalog            *catalog.Store
	Personal           *personal.Service
	Listening          *listening.Service
	NowPlaying         zones.NowPlayingNotifier
	ReadArtwork        func(ctx context.Context, id string, head bool) (string, []byte, error)
	Artwork            *artwork.Store
	// Lifecycle 是应用生命周期，停机时直发的原文件不再交付字节。
	Lifecycle context.Context
}

var errParameter = errors.New("invalid parameter")
var errNotFound = errors.New("not found")

func browseFailure(err error) protocol.Response {
	switch {
	case errors.Is(err, personal.ErrPlaylistReadOnly):
		return protocol.Failure(protocol.Forbidden, "This system playlist is read-only")
	case errors.Is(err, render.ErrBusy):
		return protocol.Failure(protocol.General, "服务器忙")
	case errors.Is(err, errParameter), errors.Is(err, zones.ErrInvalidInput):
		return protocol.Failure(protocol.MissingParameter, "Invalid or missing parameter")
	case errors.Is(err, playback.ErrRootDisabled), errors.Is(err, playback.ErrTrackNotFound), errors.Is(err, catalog.ErrTrackNotFound), errors.Is(err, playback.ErrSourceUnavailable), errors.Is(err, playback.ErrSourceChanged), errors.Is(err, errNotFound), errors.Is(err, sql.ErrNoRows), errors.Is(err, fs.ErrNotExist),
		errors.Is(err, catalog.ErrReleaseGroupNotFound), errors.Is(err, catalog.ErrArtistNotFound), errors.Is(err, personal.ErrNotFound):
		return protocol.Failure(protocol.NotFound, "Requested data was not found")
	default:
		return protocol.Failure(protocol.General, "Service unavailable")
	}
}

func memberID(r *http.Request) string { return r.Context().Value(userKey{}).(identity.User).ID }

func entityID(values url.Values) (string, error) {
	id := strings.ToLower(values.Get("id"))
	if id == "" {
		return "", errParameter
	}
	if !uuid.Valid(id) {
		return "", errNotFound
	}
	return id, nil
}

func number(values url.Values, key string, fallback int) (int, error) {
	if !values.Has(key) {
		return fallback, nil
	}
	n, err := strconv.Atoi(values.Get(key))
	if err != nil || n < 0 {
		return 0, errParameter
	}
	return n, nil
}

func browsePage(values url.Values, countKey, offsetKey string, fallback int) (catalog.BrowsePage, error) {
	n, err := number(values, countKey, fallback)
	if err != nil {
		return catalog.BrowsePage{}, err
	}
	offset, err := number(values, offsetKey, 0)
	return catalog.BrowsePage{Limit: min(n, 500), Offset: offset}, err
}

func (h *Handlers) getArtists(r *http.Request) protocol.Response {
	index, states, err := h.artistIndex(r)
	if err != nil {
		return browseFailure(err)
	}
	return protocol.Response{Artists: groupedArtists(index.Artists, states)}
}

// artistIndex 读出共享的艺人索引和本人对艺人的评分与收藏；艺人投影重建中返回空索引。
func (h *Handlers) artistIndex(r *http.Request) (catalog.BrowseArtistIndex, map[string]personal.ArtistState, error) {
	index, err := h.browse.Catalog.BrowseArtists(r.Context())
	if errors.Is(err, catalog.ErrArtistCatalogPreparing) {
		return catalog.BrowseArtistIndex{}, nil, nil
	}
	if err != nil {
		return index, nil, err
	}
	states, err := h.browse.Personal.ArtistStates(r.Context(), memberID(r))
	return index, states, err
}

func ratedArtist(a catalog.BrowseArtist, states map[string]personal.ArtistState) protocol.Artist {
	state := states[a.ID]
	return subsonic.Artist(a, subsonic.PersonalState{Rating: state.Rating, StarredAt: state.FavoritedAt})
}

func groupedArtists(artists []catalog.BrowseArtist, states map[string]personal.ArtistState) *protocol.Artists {
	out := &protocol.Artists{Indexes: []protocol.ArtistIndex{}}
	for _, a := range artists {
		if len(out.Indexes) == 0 || out.Indexes[len(out.Indexes)-1].Name != a.InitialGroup {
			out.Indexes = append(out.Indexes, protocol.ArtistIndex{Name: a.InitialGroup})
		}
		index := &out.Indexes[len(out.Indexes)-1]
		index.Artists = append(index.Artists, ratedArtist(a, states))
	}
	return out
}

func (h *Handlers) getArtist(r *http.Request) protocol.Response {
	id, err := entityID(r.Form)
	if err != nil {
		return browseFailure(err)
	}
	d, err := h.browse.Catalog.BrowseArtistAlbums(r.Context(), id)
	if err != nil {
		return browseFailure(err)
	}
	mapped, err := h.ratedEntities(r, []catalog.BrowseArtist{d.Artist}, d.Albums, nil)
	if err != nil {
		return browseFailure(err)
	}
	a := mapped.Artists[0]
	a.Albums = mapped.Albums
	a.AlbumCount = int64(len(a.Albums))
	return protocol.Response{Artist: &a}
}

func (h *Handlers) getAlbum(r *http.Request) protocol.Response {
	id, err := entityID(r.Form)
	if err != nil {
		return browseFailure(err)
	}
	a, tracks, err := h.browse.Catalog.BrowseAlbumTracks(r.Context(), id)
	if err != nil {
		return browseFailure(err)
	}
	mapped, err := h.ratedEntities(r, nil, []catalog.BrowseAlbum{a}, tracks)
	if err != nil {
		return browseFailure(err)
	}
	out := mapped.Albums[0]
	out.Songs = mapped.Songs
	lastDisc := -1
	for _, t := range tracks {
		if a.Representative.MediumCount > 1 && t.Disc != lastDisc && strings.TrimSpace(t.DiscTitle) != "" {
			out.DiscTitles = append(out.DiscTitles, protocol.DiscTitle{Disc: t.Disc, Title: t.DiscTitle})
		}
		lastDisc = t.Disc
	}
	return protocol.Response{Album: &out}
}

func (h *Handlers) getSong(r *http.Request) protocol.Response {
	id, err := entityID(r.Form)
	if err != nil {
		return browseFailure(err)
	}
	tracks, err := h.browse.Catalog.LoadBrowseTracks(r.Context(), []string{id})
	if err != nil {
		return browseFailure(err)
	}
	if len(tracks) == 0 {
		return browseFailure(errNotFound)
	}
	mapped, err := h.ratedEntities(r, nil, nil, tracks)
	if err != nil {
		return browseFailure(err)
	}
	return protocol.Response{Song: &mapped.Songs[0]}
}

func (h *Handlers) getArtistInfo2(r *http.Request) protocol.Response {
	if _, err := number(r.Form, "count", 20); err != nil {
		return browseFailure(err)
	}
	id, err := h.infoID(r, "artist")
	if err != nil {
		return browseFailure(err)
	}
	if id == "" {
		return protocol.Response{ArtistInfo2: &protocol.ArtistInfo{}}
	}
	d, err := h.browse.Catalog.LoadArtist(r.Context(), id)
	if err != nil {
		return browseFailure(err)
	}
	info := protocol.ArtistInfo{}
	if d.Bio != nil {
		info.Biography = d.Bio.Text
	}
	if d.Links.MusicBrainz != nil {
		info.MusicBrainzID = *d.Links.MusicBrainz
	}
	return protocol.Response{ArtistInfo2: &info}
}

func (h *Handlers) getAlbumInfo2(r *http.Request) protocol.Response {
	id, err := h.infoID(r, "album")
	if err != nil {
		return browseFailure(err)
	}
	items, err := h.browse.Catalog.LoadBrowseAlbums(r.Context(), []string{id})
	if err != nil {
		return browseFailure(err)
	}
	if len(items) == 0 {
		return browseFailure(errNotFound)
	}
	notes, err := h.browse.Catalog.AlbumNotes(r.Context(), id)
	if err != nil {
		return browseFailure(err)
	}
	return protocol.Response{AlbumInfo: &protocol.AlbumInfo{Notes: notes, MusicBrainzID: items[0].MusicBrainzID}}
}

func (h *Handlers) infoID(r *http.Request, want string) (string, error) {
	id, err := entityID(r.Form)
	if err != nil {
		return "", err
	}
	store, ctx := h.browse.Catalog, r.Context()
	kind, err := store.PersonalTargetKind(ctx, id)
	if err != nil || kind == want {
		return id, err
	}
	switch kind {
	case "track":
		tracks, err := store.LoadBrowseTracks(ctx, []string{id})
		if err != nil {
			return "", err
		}
		if len(tracks) > 0 {
			if want == "album" {
				return tracks[0].GroupID, nil
			}
			return subsonic.Song(tracks[0], subsonic.PersonalState{}).ArtistID, nil
		}
	case "album":
		albums, err := store.LoadBrowseAlbums(ctx, []string{id})
		if err != nil {
			return "", err
		}
		if len(albums) > 0 {
			return subsonic.Album(albums[0], subsonic.PersonalState{}).ArtistID, nil
		}
	}
	return "", errNotFound
}

func (h *Handlers) search3(r *http.Request) protocol.Response {
	v := r.Form
	if !v.Has("query") {
		return browseFailure(errParameter)
	}
	p := catalog.BrowseSearchParams{Query: strings.TrimSpace(v.Get("query"))}
	if p.Query == `""` {
		p.Query = ""
	}
	var err error
	for _, k := range []struct {
		name string
		page *catalog.BrowsePage
	}{{"artist", &p.Artists}, {"album", &p.Albums}, {"song", &p.Songs}} {
		*k.page, err = browsePage(v, k.name+"Count", k.name+"Offset", 20)
		if err != nil {
			return browseFailure(err)
		}
	}
	result, err := h.browse.Catalog.BrowseSearch(r.Context(), p)
	if err != nil {
		return browseFailure(err)
	}
	out, err := h.ratedEntities(r, result.Artists, result.Albums, result.Songs)
	if errors.Is(err, personal.ErrArtistCatalogPreparing) {
		// 目录快照结束后艺人投影可能开始重建；歌曲和专辑仍可读取本人的评分。
		out, err = h.ratedEntities(r, nil, result.Albums, result.Songs)
	}
	if err != nil {
		return browseFailure(err)
	}
	return protocol.Response{SearchResult3: &out}
}
