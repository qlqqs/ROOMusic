package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"golang.org/x/sync/singleflight"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
	"github.com/qlqq/roomusic/backend/internal/subsonic/auth"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

type Handlers struct {
	presentTrackCount shortcache.Cache[int64]
	indexVersions     indexVersions
	nowPlaying        nowPlayingStore
	browse            Browse
	artworkFlights    singleflight.Group
	binaryEndpoints   map[string]func(http.ResponseWriter, *http.Request) error
	service           *auth.Service
	guard             *identity.Guard
	version           string
	endpoints         map[string]func(*http.Request) protocol.Response
}

type userKey struct{}
type clientZoneKey struct{}

func Register(mux *http.ServeMux, service *auth.Service, guard *identity.Guard, version string, browse Browse) {
	if version == "" {
		version = "dev"
	}
	h := &Handlers{browse: browse, service: service, guard: guard, version: version}
	h.endpoints = map[string]func(*http.Request) protocol.Response{
		"ping": func(*http.Request) protocol.Response { return protocol.Response{} },
		"getLicense": func(*http.Request) protocol.Response {
			return protocol.Response{License: &protocol.License{Valid: true}}
		},
		"getOpenSubsonicExtensions": func(*http.Request) protocol.Response {
			return protocol.Response{Extensions: []protocol.Extension{
				{Name: "formPost", Versions: []int{1}},
				{Name: "songLyrics", Versions: []int{1}},
				{Name: "transcodeOffset", Versions: []int{1}},
				{Name: "indexBasedQueue", Versions: []int{1}},
				{Name: "apiKeyAuthentication", Versions: []int{1}},
			}}
		},
		"getMusicFolders": func(*http.Request) protocol.Response {
			return protocol.Response{MusicFolders: &protocol.MusicFolders{Folders: []protocol.MusicFolder{{ID: 1, Name: "ROOMusic"}}}}
		},
		"scrobble":             h.scrobble,
		"getPlayQueue":         func(r *http.Request) protocol.Response { return h.getPlayQueue(r, false) },
		"getPlayQueueByIndex":  func(r *http.Request) protocol.Response { return h.getPlayQueue(r, true) },
		"savePlayQueue":        func(r *http.Request) protocol.Response { return h.savePlayQueue(r, false) },
		"savePlayQueueByIndex": func(r *http.Request) protocol.Response { return h.savePlayQueue(r, true) },
		"getNowPlaying":        h.getNowPlaying,
		"getUser":              getUser,
		"setRating":            h.setRating,
		"getArtists":           h.getArtists,
		"getArtist":            h.getArtist,
		"getAlbum":             h.getAlbum,
		"getSong":              h.getSong,
		"getAlbumList2":        h.getAlbumList2,
		"getArtistInfo2":       h.getArtistInfo2,
		"getAlbumInfo2":        h.getAlbumInfo2,
		"search3":              h.search3,
		"getSimilarSongs":      func(r *http.Request) protocol.Response { return h.similarSongs(r, false) },
		"getSimilarSongs2":     func(r *http.Request) protocol.Response { return h.similarSongs(r, true) },
		"getRandomSongs":       h.getRandomSongs,
		"getGenres":            h.getGenres,
		"getIndexes":           h.getIndexes,
		"getMusicDirectory":    h.getMusicDirectory,
		"getStarred":           h.getStarred,
		"getAlbumList":         h.getAlbumList,
		"search2":              h.search2,
		"getArtistInfo":        h.getArtistInfo,
		"getAlbumInfo":         h.getAlbumInfo2,
		"getSongsByGenre":      h.getSongsByGenre,
		"getScanStatus":        h.getScanStatus,
		"startScan":            h.startScan,
		"star":                 h.star,
		"unstar":               h.unstar,
		"getStarred2":          h.getStarred2,
		"getPlaylists":         h.getPlaylists,
		"getPlaylist":          h.getPlaylist,
		"createPlaylist":       h.createPlaylist,
		"updatePlaylist":       h.updatePlaylist,
		"deletePlaylist":       h.deletePlaylist,
		"getLyricsBySongId":    h.getLyricsBySongID,
		"getLyrics":            h.getLyrics,
		"jukeboxControl":       h.jukeboxControl,
	}
	h.binaryEndpoints = map[string]func(http.ResponseWriter, *http.Request) error{"getCoverArt": h.getCoverArt, "stream": h.stream, "download": h.download}
	mux.HandleFunc("/rest/", h.rest)
	mux.HandleFunc("GET /api/v1/me/subsonic", h.me)
	mux.HandleFunc("PUT /api/v1/me/subsonic", h.setJukeboxZone)
	mux.HandleFunc("POST /api/v1/me/subsonic/confirm-password", h.confirm)
	mux.HandleFunc("GET /api/v1/me/subsonic/api-keys", h.apiKeys)
	mux.HandleFunc("POST /api/v1/me/subsonic/api-keys", h.apiKeys)
	mux.HandleFunc("GET /api/v1/me/subsonic/api-keys/{id}/secret", h.apiKey)
	mux.HandleFunc("DELETE /api/v1/me/subsonic/api-keys/{id}", h.apiKey)
	mux.HandleFunc("GET /api/v1/admin/subsonic", h.admin)
	mux.HandleFunc("PUT /api/v1/admin/subsonic", h.setEnabled)
}

func (h *Handlers) rest(w http.ResponseWriter, r *http.Request) {
	params, parseErr := protocol.Parse(w, r)
	write := func(status int, response protocol.Response) {
		protocol.Write(w, params.Values.Get("f"), h.version, status, response)
	}
	handle := h.endpoints[params.Endpoint]
	binary := h.binaryEndpoints[params.Endpoint]
	unknown := handle == nil && binary == nil
	if unknown {
		httpserver.SetSubsonicEndpoint(r, "unknown")
	} else {
		httpserver.SetSubsonicEndpoint(r, params.Endpoint)
	}
	if parseErr != nil || unknown {
		if err := h.service.RequireEnabled(r.Context()); err != nil {
			write(200, authFailure(err))
		} else if parseErr != nil {
			write(200, protocol.Response{Error: parseErr})
		} else {
			write(404, protocol.Failure(protocol.General, "Unknown endpoint"))
		}
		return
	}
	user, err := h.service.Authenticate(r.Context(), params, identity.SourceOf(r.RemoteAddr))
	if err != nil {
		write(200, authFailure(err))
		return
	}
	httpserver.SetActor(r, user.ID)
	r = r.WithContext(context.WithValue(i18n.WithLocale(r.Context(), accountLocale(user)), userKey{}, user))
	_, zone, err := h.browse.Zones.EnsureClientDevice(r.Context(), user.ID, params.Values.Get("c"))
	if err != nil {
		write(200, browseFailure(err))
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), clientZoneKey{}, zone))
	if binary != nil {
		if err := binary(w, r); err != nil {
			write(200, browseFailure(err))
		}
		return
	}
	write(200, handle(r))
}

func authFailure(err error) protocol.Response {
	var throttled *identity.ThrottledError
	switch {
	case errors.Is(err, auth.ErrInvalidAPIKey):
		return protocol.Failure(protocol.InvalidAPIKey, "Invalid API key")
	case errors.Is(err, auth.ErrConflictingAuth):
		return protocol.Failure(protocol.ConflictingAuth, "Multiple conflicting authentication mechanisms provided")
	case errors.Is(err, auth.ErrMissingCredentials):
		return protocol.Failure(protocol.MissingParameter, "Missing required parameter")
	case errors.As(err, &throttled):
		// OpenSubsonic 没有限流专用的错误码：用通用错误，避免客户端当成密码错误要求重新配置。
		wait := "1 second"
		if seconds := identity.RetryAfterSeconds(throttled.RetryAfter); seconds != 1 {
			wait = fmt.Sprintf("%d seconds", seconds)
		}
		return protocol.Failure(protocol.General, "Too many failed sign-in attempts. Try again in "+wait)
	case errors.Is(err, auth.ErrDisabled), errors.Is(err, identity.ErrInvalidCredentials):
		return protocol.Failure(protocol.InvalidCredentials, "Wrong username or password")
	default:
		return protocol.Failure(protocol.General, "Service unavailable")
	}
}

func getUser(r *http.Request) protocol.Response {
	user := r.Context().Value(userKey{}).(identity.User)
	name := r.Form.Get("username")
	if name == "" {
		return protocol.Failure(protocol.MissingParameter, "Missing username")
	}
	if name != user.Username {
		return protocol.Failure(protocol.Forbidden, "Permission denied")
	}
	return protocol.Response{User: &protocol.User{Username: name, DownloadRole: true, JukeboxRole: true, StreamRole: true, Folders: []int{1}}}
}

func accountLocale(user identity.User) i18n.Locale {
	if user.Locale != nil {
		return *user.Locale
	}
	return i18n.ZhCN
}
