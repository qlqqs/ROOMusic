package httpapi

import (
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/playback/render"
	"github.com/qlqq/roomusic/backend/internal/subsonic"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

// 本文件是合并查询之前的分页写法，只经公开方法读取，作为响应对照的参照。

func (h *Handlers) legacyStarred2(r *http.Request) protocol.Response {
	ctx, user := r.Context(), memberID(r)
	var artists []catalog.BrowseArtist
	var albums []catalog.BrowseAlbum
	var tracks []catalog.BrowseTrack
	page := personal.Page{Number: 1, Size: 100}
	for {
		p, err := h.browse.Personal.FavoriteArtists(ctx, user, page)
		if err != nil {
			return browseFailure(err)
		}
		page.Revision = &p.Revision
		for _, item := range p.Items {
			artists = append(artists, catalog.BrowseArtist{ArtistSummary: item.Artist})
		}
		if int64(len(artists)) >= p.Pagination.Total {
			break
		}
		page.Number++
	}
	for page.Number = 1; ; page.Number++ {
		p, err := h.browse.Personal.FavoriteAlbums(ctx, user, page)
		if err != nil {
			return browseFailure(err)
		}
		ids := make([]string, 0, len(p.Items))
		for _, item := range p.Items {
			if item.Album.Available {
				ids = append(ids, item.Album.GroupID)
			}
		}
		loaded, err := h.browse.Catalog.LoadBrowseAlbums(ctx, ids)
		if err != nil {
			return browseFailure(err)
		}
		byID := make(map[string]catalog.BrowseAlbum, len(loaded))
		for _, item := range loaded {
			byID[item.ID] = item
		}
		for _, item := range p.Items {
			album := item.Album
			value, ok := byID[album.GroupID]
			if !ok {
				// 改前的占位没有 AlbumTitle，名字是空串；现在有意改为收藏时保存的标题，参照随之补上，其余仍是改前写法。
				value = catalog.BrowseAlbum{ID: album.GroupID, AddedAt: item.CreatedAt,
					Representative: catalog.ReleaseSummary{AlbumTitle: album.Title, Title: album.Title, Artist: album.Artist}}
			}
			albums = append(albums, value)
		}
		if int64(len(albums)) >= p.Pagination.Total {
			break
		}
	}
	for page.Number = 1; ; page.Number++ {
		p, err := h.browse.Personal.FavoriteTracks(ctx, user, page)
		if err != nil {
			return browseFailure(err)
		}
		ids := make([]string, 0, len(p.Items))
		for _, item := range p.Items {
			ids = append(ids, item.Track.TrackID)
		}
		items, err := h.legacyOrderedTracks(r, ids)
		if err != nil {
			return browseFailure(err)
		}
		tracks = append(tracks, items...)
		if int64(len(tracks)) >= p.Pagination.Total {
			break
		}
	}
	mapped, err := h.legacyRated(r, artists, albums, tracks)
	if err != nil {
		return browseFailure(err)
	}
	return protocol.Response{Starred2: &mapped}
}

func (h *Handlers) legacyOrderedTracks(r *http.Request, ids []string) ([]catalog.BrowseTrack, error) {
	ctx := r.Context()
	out := make([]catalog.BrowseTrack, 0, len(ids))
	for start := 0; start < len(ids); start += 1000 {
		batch := ids[start:min(start+1000, len(ids))]
		loaded, err := h.browse.Catalog.LoadBrowseTracks(ctx, batch)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]catalog.BrowseTrack, len(loaded))
		for _, track := range loaded {
			byID[track.TrackID] = track
		}
		var missing []string
		for _, id := range batch {
			if _, ok := byID[id]; !ok {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			summaries, err := h.browse.Catalog.LoadTrackSummaries(ctx, missing)
			if err != nil {
				return nil, err
			}
			for _, id := range missing {
				summary, ok := summaries[id]
				if !ok {
					return nil, catalog.ErrTrackNotFound
				}
				byID[id] = catalog.BrowseTrack{TrackSummary: summary}
			}
		}
		for _, id := range batch {
			out = append(out, byID[id])
		}
	}
	return out, nil
}

func (h *Handlers) legacyRated(r *http.Request, artists []catalog.BrowseArtist, albums []catalog.BrowseAlbum, tracks []catalog.BrowseTrack) (protocol.SearchResult, error) {
	out := protocol.SearchResult{
		Artists: make([]protocol.Artist, 0, len(artists)),
		Albums:  make([]protocol.Album, 0, len(albums)),
		Songs:   make([]protocol.Song, 0, len(tracks)),
	}
	for len(artists)+len(albums)+len(tracks) > 0 {
		artistBatch := artists[:min(len(artists), 1000)]
		albumBatch := albums[:min(len(albums), 1000)]
		trackBatch := tracks[:min(len(tracks), personal.TrackLimit)]
		artistIDs := make([]string, len(artistBatch))
		for i, artist := range artistBatch {
			artistIDs[i] = artist.ID
		}
		groupIDs := make([]string, len(albumBatch))
		for i, album := range albumBatch {
			groupIDs[i] = album.ID
		}
		trackIDs := make([]string, len(trackBatch))
		for i, track := range trackBatch {
			trackIDs[i] = track.TrackID
		}
		ratings, favorites, err := h.browse.Personal.LookupBrowseState(r.Context(), memberID(r), trackIDs, groupIDs, artistIDs)
		if err != nil {
			return protocol.SearchResult{}, err
		}
		states := make(map[string]subsonic.PersonalState)
		for _, v := range ratings.Artists {
			states[v.ArtistID] = subsonic.PersonalState{Rating: v.Rating}
		}
		for _, v := range ratings.Albums {
			states[v.GroupID] = subsonic.PersonalState{Rating: v.Rating}
		}
		for _, v := range ratings.Tracks {
			states[v.TrackID] = subsonic.PersonalState{Rating: v.Rating}
		}
		star := func(id string, at *time.Time) {
			state := states[id]
			state.StarredAt = at
			states[id] = state
		}
		for _, v := range favorites.Artists {
			star(v.ArtistID, v.CreatedAt)
		}
		for _, v := range favorites.Albums {
			star(v.GroupID, v.CreatedAt)
		}
		for _, v := range favorites.Tracks {
			star(v.TrackID, v.CreatedAt)
		}
		for _, item := range artistBatch {
			out.Artists = append(out.Artists, subsonic.Artist(item, states[strings.ToLower(item.ID)]))
		}
		for _, item := range albumBatch {
			out.Albums = append(out.Albums, subsonic.Album(item, states[strings.ToLower(item.ID)]))
		}
		for _, item := range trackBatch {
			out.Songs = append(out.Songs, subsonic.Song(item, states[strings.ToLower(item.TrackID)]))
		}
		artists, albums, tracks = artists[len(artistBatch):], albums[len(albumBatch):], tracks[len(trackBatch):]
	}
	return out, nil
}

func (h *Handlers) legacyPlaylists(r *http.Request) protocol.Response {
	user := r.Context().Value(userKey{}).(identity.User)
	out := protocol.Playlists{Items: []protocol.Playlist{}}
	for page := (personal.Page{Number: 1, Size: 20}); ; page.Number++ {
		items, err := h.browse.Personal.Playlists(r.Context(), user.ID, page)
		if err != nil {
			return browseFailure(err)
		}
		for _, p := range items.Items {
			out.Items = append(out.Items, h.playlistEntity(p.PlaylistState, user, p.DurationSeconds))
		}
		if int64(len(out.Items)) >= items.Pagination.Total || len(items.Items) < page.Size {
			break
		}
	}
	return protocol.Response{Playlists: &out}
}

func (h *Handlers) legacyPlaylist(r *http.Request) protocol.Response {
	user := r.Context().Value(userKey{}).(identity.User)
	id, err := entityID(r.Form)
	if err != nil {
		return browseFailure(err)
	}
	state, ids, err := h.browse.Personal.PlaylistTracks(r.Context(), user.ID, id)
	if err != nil {
		return browseFailure(err)
	}
	tracks, err := h.legacyOrderedTracks(r, ids)
	if err != nil {
		return browseFailure(err)
	}
	mapped, err := h.legacyRated(r, nil, nil, tracks)
	if err != nil {
		return browseFailure(err)
	}
	var duration float64
	for _, track := range tracks {
		if track.DurationSeconds != nil {
			duration += *track.DurationSeconds
		}
	}
	p := h.playlistEntity(state, user, duration)
	p.Entries = mapped.Songs
	return protocol.Response{Playlist: &p}
}

func (h *Handlers) legacyPlaylistCover(r *http.Request) (string, error) {
	_, id, _ := strings.Cut(r.Form.Get("id"), "-")
	d, err := h.browse.Personal.Playlist(r.Context(), memberID(r), strings.ToLower(id))
	if err != nil {
		return "", err
	}
	for _, cover := range d.Playlist.CoverGroups {
		if cover.Artwork != nil {
			return cover.Artwork.ResourceID, nil
		}
	}
	return "", errNotFound
}

func (h *Handlers) legacyAudio(w http.ResponseWriter, r *http.Request, settings zones.ZoneSettings, raw bool) error {
	id, err := entityID(r.Form)
	if err != nil {
		return err
	}
	summaries, err := h.browse.Catalog.LoadTrackSummaries(r.Context(), []string{id})
	if err != nil {
		return err
	}
	t := summaries[id]
	if !t.Present {
		return errNotFound
	}
	cue := t.Source.SourceKind == "cue_virtual"
	spec := zones.TrackRender{UserID: memberID(r), TrackID: id, Settings: settings}
	direct := raw && !cue
	if raw {
		spec.Codec = "flac"
		spec.Settings = zones.SubsonicSettings()
	} else {
		spec.Codec = r.Form.Get("format")
		spec.BitRate, err = number(r.Form, "maxBitRate", 0)
		if err != nil {
			return err
		}
		offset, err := number(r.Form, "timeOffset", 0)
		if err != nil {
			return err
		}
		spec.StartSeconds = float64(offset)
		direct = !cue && !render.HasProcessing(settings) && !r.Form.Has("timeOffset") && originalCodec(t.Source, spec.Codec) &&
			(spec.BitRate == 0 || t.Source.Bitrate != nil && spec.BitRate >= *t.Source.Bitrate)
		if !direct {
			switch spec.Codec {
			case "":
				spec.Codec = "flac"
				if spec.BitRate > 0 || settings.Quality == "lossy" {
					spec.Codec = "opus"
				}
			case "aac", "opus", "mp3", "flac":
			default:
				return errParameter
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if direct {
		opened, err := h.browse.Playback.OpenSource(r.Context(), id)
		if err != nil {
			return err
		}
		defer opened.File.Close()
		w.Header().Set("Content-Type", opened.Format.MIMEType)
		w.Header().Set("ETag", httpserver.EntityTag(opened.ETag))
		http.ServeContent(w, r, id, time.Time{}, playback.NewLifecycleReader(opened.File, h.browse.Lifecycle))
		return nil
	}
	body, format, err := h.browse.Renderer.RenderTrack(r.Context(), spec)
	if err != nil {
		return err
	}
	defer body.Close()
	w.Header().Set("Content-Type", format.MimeType)
	w.Header().Set("Accept-Ranges", "none")
	w.WriteHeader(http.StatusOK)
	_, err = io.Copy(w, body)
	return err
}
