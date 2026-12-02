package httpapi

import (
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

func (h *Handlers) savePlayQueue(r *http.Request, byIndex bool) protocol.Response {
	ids := make([]string, 0, len(r.Form["id"]))
	for _, id := range r.Form["id"] {
		if id == "" {
			continue
		}
		if !uuid.Valid(id) {
			return browseFailure(errNotFound)
		}
		ids = append(ids, id)
	}
	var index, position int
	var err error
	if byIndex {
		index, err = number(r.Form, "currentIndex", -1)
		if err != nil || index >= len(ids) || (index < 0 && len(ids) > 0) {
			return browseFailure(errParameter)
		}
	} else if len(ids) > 0 || r.Form.Has("current") {
		index = slices.IndexFunc(ids, func(id string) bool { return strings.EqualFold(id, r.Form.Get("current")) })
		if index < 0 {
			return browseFailure(errParameter)
		}
	}
	if r.Form.Get("position") != "" {
		position, err = number(r.Form, "position", 0)
		if err != nil {
			return browseFailure(err)
		}
	}
	zone := r.Context().Value(clientZoneKey{}).(zones.Zone)
	err = h.browse.Zones.SaveClientQueue(r.Context(), memberID(r), zone.ZoneID, ids, index, float64(position)/1000)
	if err != nil {
		return jukeboxFailure(err)
	}
	return protocol.Response{}
}

func (h *Handlers) getPlayQueue(r *http.Request, byIndex bool) protocol.Response {
	user := r.Context().Value(userKey{}).(identity.User)
	q, err := h.browse.Zones.LatestQueue(r.Context(), user.ID)
	if err != nil {
		return browseFailure(err)
	}
	out := protocol.PlayQueue{Username: user.Username, Entries: []protocol.Song{}, Changed: time.Unix(0, 0).UTC().Format(time.RFC3339)}
	if q != nil {
		out.Entries, err = h.queueSongs(r, q.Entries)
		if err != nil {
			return browseFailure(err)
		}
		out.Changed, out.ChangedBy = q.Changed.UTC().Format(time.RFC3339Nano), q.ChangedBy
		out.Position = int64(math.Round(q.PositionSeconds * 1000))
		if byIndex {
			out.CurrentIndex = &q.Index
		} else {
			out.Current = q.Entries[q.Index].Track.TrackID
		}
	}
	if byIndex {
		return protocol.Response{PlayQueueByIndex: &out}
	}
	return protocol.Response{PlayQueue: &out}
}
