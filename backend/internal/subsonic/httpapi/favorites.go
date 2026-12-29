package httpapi

import (
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

func (h *Handlers) star(r *http.Request) protocol.Response   { return h.setStar(r, true) }
func (h *Handlers) unstar(r *http.Request) protocol.Response { return h.setStar(r, false) }

func (h *Handlers) setStar(r *http.Request, favorite bool) protocol.Response {
	tracks, albums, artists := r.Form["id"], r.Form["albumId"], r.Form["artistId"]
	if len(tracks)+len(albums)+len(artists) == 0 {
		return browseFailure(errParameter)
	}
	if err := h.browse.Personal.SetFavorites(r.Context(), memberID(r), tracks, albums, artists, favorite); err != nil {
		return browseFailure(err)
	}
	return protocol.Response{}
}

func (h *Handlers) getStarred2(r *http.Request) protocol.Response {
	starred, err := h.browse.Personal.FavoriteCollection(r.Context(), memberID(r))
	if err != nil {
		return browseFailure(err)
	}
	out := newSearchResult(len(starred.Artists), len(starred.Albums), len(starred.Tracks))
	appendRated(&out, starred.Artists, starred.Albums, starred.Tracks, starred.Ratings, starred.Favorites)
	return protocol.Response{Starred2: &out}
}
