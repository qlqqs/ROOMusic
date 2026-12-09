package httpapi

import (
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/similar"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

func (h *Handlers) similarSongs(r *http.Request, artistOnly bool) protocol.Response {
	id, err := entityID(r.Form)
	if errors.Is(err, errParameter) {
		return browseFailure(err)
	}
	count, e := number(r.Form, "count", 50)
	if e != nil {
		return browseFailure(e)
	}
	list := &protocol.RandomSongs{Songs: []protocol.Song{}}
	if err == nil {
		start := similar.Start{ID: id, OmitStart: true}
		if artistOnly {
			start.Kind = "artist"
		}
		ids, err := h.browse.Similar.Query(r.Context(), start, min(count, 500))
		switch {
		case err == nil:
			tracks, err := h.browse.Catalog.LoadBrowseTracks(r.Context(), ids)
			if err != nil {
				return browseFailure(err)
			}
			mapped, err := h.ratedEntities(r, nil, nil, tracks)
			if err != nil {
				return browseFailure(err)
			}
			list.Songs = mapped.Songs
		case errors.Is(err, similar.ErrPending), errors.Is(err, similar.ErrUnavailable), errors.Is(err, similar.ErrNotFound):
		default:
			return browseFailure(err)
		}
	}
	if artistOnly {
		return protocol.Response{SimilarSongs2: list}
	}
	return protocol.Response{SimilarSongs: list}
}
