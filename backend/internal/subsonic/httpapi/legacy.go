package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

type indexVersion struct {
	digest   [32]byte
	modified int64
	revision int64
}
type indexVersions struct {
	mu      sync.Mutex
	members map[string]indexVersion

	// 不含个人状态的索引摘要，每份艺人索引只算一次，各成员共用。
	catalogMu       sync.Mutex
	catalogKnown    bool
	catalogRevision int64
	catalogDigest   [32]byte
}

func (v *indexVersions) digestCatalog(index catalog.BrowseArtistIndex) ([32]byte, error) {
	v.catalogMu.Lock()
	defer v.catalogMu.Unlock()
	if v.catalogKnown && v.catalogRevision == index.Revision {
		return v.catalogDigest, nil
	}
	data, err := json.Marshal(groupedArtists(index.Artists, nil))
	if err != nil {
		return [32]byte{}, err
	}
	v.catalogKnown, v.catalogRevision, v.catalogDigest = true, index.Revision, sha256.Sum256(data)
	return v.catalogDigest, nil
}

// 索引也包含本人的收藏与评分，按完整可见内容判断客户端是否需要刷新：公共部分的摘要加上本人有状态的艺人。
func (v *indexVersions) modified(user string, index catalog.BrowseArtistIndex, states map[string]personal.ArtistState) (int64, error) {
	shared, err := v.digestCatalog(index)
	if err != nil {
		return 0, err
	}
	hash := sha256.New()
	hash.Write(shared[:])
	encoder := json.NewEncoder(hash)
	for _, a := range index.Artists {
		if _, ok := states[a.ID]; ok {
			if err := encoder.Encode(ratedArtist(a, states)); err != nil {
				return 0, err
			}
		}
	}
	digest, revision := [32]byte(hash.Sum(nil)), index.Revision
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.members == nil {
		v.members = make(map[string]indexVersion)
	}
	previous := v.members[user]
	if digest == previous.digest {
		previous.revision = revision
		v.members[user] = previous
		return previous.modified, nil
	}
	modified := max(time.Now().UnixMilli(), previous.modified+1)
	v.members[user] = indexVersion{digest, modified, revision}
	return modified, nil
}

func (h *Handlers) getIndexes(r *http.Request) protocol.Response {
	if r.Form.Has("musicFolderId") && r.Form.Get("musicFolderId") != "1" {
		return browseFailure(errNotFound)
	}
	since, err := number(r.Form, "ifModifiedSince", 0)
	if err != nil {
		return browseFailure(err)
	}
	rev, err := h.browse.Catalog.ArtistIndexRevision(r.Context())
	if err != nil {
		return browseFailure(err)
	}
	user := memberID(r)
	h.indexVersions.mu.Lock()
	previous, known := h.indexVersions.members[user]
	h.indexVersions.mu.Unlock()
	if known && rev == previous.revision && int64(since) >= previous.modified {
		return protocol.Response{}
	}
	// 索引可能落后于 rev，记下它自己的修订号，缓存追上之后同一客户端仍会重新比对。
	index, states, err := h.artistIndex(r)
	if err != nil {
		return browseFailure(err)
	}
	at, err := h.indexVersions.modified(user, index, states)
	if err != nil {
		return browseFailure(err)
	}
	if int64(since) >= at {
		return protocol.Response{}
	}
	return protocol.Response{Indexes: &protocol.Indexes{Artists: *groupedArtists(index.Artists, states), LastModified: at}}
}

func albumChild(a protocol.Album, parent string) protocol.AlbumChild {
	return protocol.AlbumChild{Album: a, Title: a.Name, AlbumTitle: a.Name, Parent: parent, IsDir: true}
}

func (h *Handlers) getMusicDirectory(r *http.Request) protocol.Response {
	id, err := entityID(r.Form)
	if err != nil {
		return browseFailure(err)
	}
	kind, err := h.browse.Catalog.PersonalTargetKind(r.Context(), id)
	if err != nil {
		return browseFailure(err)
	}
	dir := protocol.Directory{Children: []protocol.DirectoryChild{}}
	switch kind {
	case "artist":
		out := h.getArtist(r)
		if out.Error != nil {
			return out
		}
		a := out.Artist
		dir.ID, dir.Name = a.ID, a.Name
		for _, album := range a.Albums {
			dir.Children = append(dir.Children, albumChild(album, a.ID))
		}
	case "album":
		out := h.getAlbum(r)
		if out.Error != nil {
			return out
		}
		a := out.Album
		dir.ID, dir.Name, dir.Parent = a.ID, a.Name, a.ArtistID
		for _, song := range a.Songs {
			dir.Children = append(dir.Children, song)
		}
	default:
		return browseFailure(errNotFound)
	}
	return protocol.Response{Directory: &dir}
}

func legacyAlbums(albums []protocol.Album) []protocol.AlbumChild {
	items := make([]protocol.AlbumChild, len(albums))
	for i, a := range albums {
		items[i] = albumChild(a, a.ArtistID)
	}
	return items
}

func legacyResult(result *protocol.SearchResult) *protocol.LegacySearchResult {
	return &protocol.LegacySearchResult{Artists: result.Artists, Albums: legacyAlbums(result.Albums), Songs: result.Songs}
}

func (h *Handlers) getStarred(r *http.Request) protocol.Response {
	out := h.getStarred2(r)
	if out.Error != nil {
		return out
	}
	return protocol.Response{Starred: legacyResult(out.Starred2)}
}

func (h *Handlers) search2(r *http.Request) protocol.Response {
	out := h.search3(r)
	if out.Error != nil {
		return out
	}
	return protocol.Response{SearchResult2: legacyResult(out.SearchResult3)}
}

func (h *Handlers) getAlbumList(r *http.Request) protocol.Response {
	out := h.getAlbumList2(r)
	if out.Error != nil {
		return out
	}
	return protocol.Response{AlbumList: &protocol.LegacyAlbumList{Albums: legacyAlbums(out.AlbumList2.Albums)}}
}

func (h *Handlers) getArtistInfo(r *http.Request) protocol.Response {
	out := h.getArtistInfo2(r)
	if out.Error != nil {
		return out
	}
	return protocol.Response{ArtistInfo: out.ArtistInfo2}
}
