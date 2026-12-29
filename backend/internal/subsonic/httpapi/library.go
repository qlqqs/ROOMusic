package httpapi

import (
	"context"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

type ScanControl interface {
	ScanRunning(context.Context) (bool, error)
	StartIncrementalScan(context.Context) (bool, error)
}

func (h *Handlers) getSongsByGenre(r *http.Request) protocol.Response {
	genre := r.Form.Get("genre")
	if genre == "" {
		return browseFailure(errParameter)
	}
	if r.Form.Has("musicFolderId") && r.Form.Get("musicFolderId") != "1" {
		return browseFailure(errNotFound)
	}
	page, err := browsePage(r.Form, "count", "offset", 10)
	if err != nil {
		return browseFailure(err)
	}
	tracks, err := h.browse.Catalog.SongsByGenre(r.Context(), genre, page)
	if err != nil {
		return browseFailure(err)
	}
	mapped, err := h.ratedEntities(r, nil, nil, tracks)
	if err != nil {
		return browseFailure(err)
	}
	return protocol.Response{SongsByGenre: &protocol.RandomSongs{Songs: mapped.Songs}}
}

func (h *Handlers) startScan(r *http.Request) protocol.Response {
	if r.Context().Value(userKey{}).(identity.User).Role != "admin" {
		return protocol.Failure(protocol.Forbidden, "Permission denied")
	}
	running, err := h.browse.Scan.StartIncrementalScan(r.Context())
	return h.scanStatus(r, running, err)
}

func (h *Handlers) getScanStatus(r *http.Request) protocol.Response {
	running, err := h.browse.Scan.ScanRunning(r.Context())
	return h.scanStatus(r, running, err)
}

func (h *Handlers) scanStatus(r *http.Request, running bool, err error) protocol.Response {
	if err != nil {
		return browseFailure(err)
	}
	var count int64
	// 扫描时目录修订号一直变，按修订号的缓存几乎每次轮询都要重算，再合并成每 5 秒至多一次。
	if running {
		count, err = h.presentTrackCount.Get("present", func() (int64, error) {
			// 读取由同时到达的请求共用，发起者离开时不取消。
			return h.browse.Catalog.PresentTrackCount(context.WithoutCancel(r.Context()))
		})
	} else {
		count, err = h.browse.Catalog.PresentTrackCount(r.Context())
	}
	if err != nil {
		return browseFailure(err)
	}
	return protocol.Response{ScanStatus: &protocol.ScanStatus{Scanning: running, Count: count}}
}
