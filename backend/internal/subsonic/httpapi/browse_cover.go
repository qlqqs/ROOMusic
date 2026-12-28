package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (h *Handlers) coverResource(r *http.Request) (string, error) {
	raw := r.Form.Get("id")
	if raw == "" {
		return "", errParameter
	}
	kind, id, ok := strings.Cut(raw, "-")
	id = strings.ToLower(id)
	if !ok || !uuid.Valid(id) {
		return "", errNotFound
	}
	switch kind {
	case "al":
		key, err := h.browse.Catalog.AlbumArtwork(r.Context(), id)
		if err != nil || key != "" {
			return key, err
		}
	case "ar":
		return h.browse.Catalog.ArtistArtwork(r.Context(), id)
	case "pl":
		d, err := h.browse.Personal.Playlist(r.Context(), memberID(r), id)
		if err != nil {
			return "", err
		}
		for _, cover := range d.Playlist.CoverGroups {
			if cover.Artwork != nil {
				return cover.Artwork.ResourceID, nil
			}
		}
	}
	return "", errNotFound
}

func (h *Handlers) getCoverArt(w http.ResponseWriter, r *http.Request) error {
	n, err := number(r.Form, "size", 0)
	if err != nil {
		return err
	}
	// 0 是原图，其余归到缩略图的档位。
	size := 0
	if n != 0 {
		size = artwork.ThumbnailSize(n)
	}
	id, err := h.coverResource(r)
	if err != nil {
		return err
	}
	// artwork.Store.Lookup 同时确认内容寻址的键安全，可用于缓存文件名与强 ETag。
	mime, _, err := h.browse.ReadArtwork(r.Context(), id, true)
	if err != nil {
		return err
	}
	resource := artwork.Resource{ID: id, MIMEType: mime}
	key := artwork.ThumbnailTag(id, size)
	const cacheControl = "private, max-age=31536000, immutable"
	if httpserver.IfNoneMatchHits(r, key) {
		w.Header().Set("ETag", httpserver.EntityTag(key))
		w.Header().Set("Cache-Control", cacheControl)
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	var data []byte
	if size == 0 {
		data, err = h.browse.Artwork.Read(resource)
	} else {
		mime, data, err = h.browse.Artwork.Thumbnail(r.Context(), resource, size)
	}
	if err != nil {
		return err
	}
	w.Header().Set("ETag", httpserver.EntityTag(key))
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}
