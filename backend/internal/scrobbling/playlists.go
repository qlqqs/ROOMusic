package scrobbling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const (
	recordingURI        = "https://musicbrainz.org/recording/"
	playlistExtension   = "https://musicbrainz.org/doc/jspf#playlist"
	maxRecordingsPerAdd = 100
)

type jspfTrack struct {
	Identifier []string `json:"identifier"`
}
type jspfVisibility struct {
	Public bool `json:"public"`
}
type jspfPlaylist struct {
	Title     string                    `json:"title,omitempty"`
	Extension map[string]jspfVisibility `json:"extension,omitempty"`
	Tracks    []jspfTrack               `json:"track,omitempty"`
}
type jspf struct {
	Playlist jspfPlaylist `json:"playlist"`
}

var errPlaylistContinues = errors.New("playlist_continues")

type playlistProgress struct {
	Cursor        *int64
	Recordings    []string
	Missing       int
	Ready, Adding bool
}

func (p playlistProgress) save(ctx context.Context, tx *sql.Tx, account, id string) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE scrobble_playlist_queue SET progress=$3 WHERE account_id=$1 AND playlist_id=$2`, account, id, raw)
	if err != nil {
		return err
	}
	return errPlaylistContinues
}

func (s *Sender) syncPlaylist(ctx context.Context, tx *sql.Tx, a account, token, id string) error {
	var name, remote string
	var revision int64
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT coalesce(p.name,''),coalesce(p.revision,0),coalesce(r.remote_id::text,''),q.progress
		FROM scrobble_playlist_queue q LEFT JOIN personal_playlists p ON p.user_id=$1 AND p.id=q.playlist_id
		LEFT JOIN scrobble_remote_playlists r ON r.user_id=$1 AND r.remote_username=$2 AND r.playlist_id=q.playlist_id
		WHERE q.account_id=$4 AND q.playlist_id=$3`, a.user, a.remote, id, a.id).Scan(&name, &revision, &remote, &raw)
	if err != nil {
		return err
	}
	if revision == 0 {
		if remote == "" {
			return nil
		}
		err = s.brainzWrite(ctx, tx, a, token, "/1/playlist/"+remote+"/delete", struct{}{})
		if err != nil && !errors.Is(err, errRemoteMissing) {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM scrobble_remote_playlists WHERE user_id=$1 AND remote_username=$2 AND playlist_id=$3`, a.user, a.remote, id)
		return err
	}
	var progress playlistProgress
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &progress); err != nil {
			return err
		}
	}
	if !progress.Ready {
		if err = s.resolvePlaylistPage(ctx, tx, a, token, id, &progress); err != nil {
			return err
		}
		if !progress.Ready {
			return progress.save(ctx, tx, a.id, id)
		}
	}
	tracks := make([]jspfTrack, len(progress.Recordings))
	for i, id := range progress.Recordings {
		tracks[i] = jspfTrack{[]string{recordingURI + id}}
	}
	doc := jspf{jspfPlaylist{Title: name, Extension: map[string]jspfVisibility{playlistExtension: {a.public}}}}
	if remote != "" {
		err = s.replacePlaylist(ctx, tx, a, token, remote, doc, tracks, progress.Adding)
		if errors.Is(err, errRemoteMissing) {
			remote = ""
		} else if errors.Is(err, errPlaylistContinues) {
			progress.Adding = true
			return progress.save(ctx, tx, a.id, id)
		} else if err != nil {
			return err
		}
	}
	if remote == "" {
		doc.Playlist.Tracks = tracks
		var r struct {
			ID string `json:"playlist_mbid"`
		}
		err = s.brainzCall(ctx, tx, a, token, "/1/playlist/create", doc, &r)
		if err != nil {
			return err
		}
		if !uuid.Valid(r.ID) {
			return ErrUnavailable
		}
		remote = r.ID
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO scrobble_remote_playlists(user_id,service,remote_username,playlist_id,remote_id,synced_revision,missing_count)
		VALUES($1,'listenbrainz',$2,$3,$4,$5,$6) ON CONFLICT(user_id,service,remote_username,playlist_id)
		DO UPDATE SET remote_id=excluded.remote_id,synced_revision=excluded.synced_revision,missing_count=excluded.missing_count`,
		a.user, a.remote, id, remote, revision, progress.Missing)
	if err == nil && progress.Missing > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE scrobble_playlist_queue SET progress=NULL WHERE account_id=$1 AND playlist_id=$2`, a.id, id); err != nil {
			return err
		}
		return errUnmapped
	}
	return err
}

func (s *Sender) resolvePlaylistPage(ctx context.Context, tx *sql.Tx, a account, token, id string, p *playlistProgress) error {
	query := `SELECT track_id,order_key FROM personal_playlist_items WHERE user_id=$1 AND playlist_id=$2`
	args := []any{a.user, id}
	if p.Cursor != nil {
		query += " AND order_key>$3"
		args = append(args, *p.Cursor)
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY order_key LIMIT 100", args...)
	if err != nil {
		return err
	}
	var batch []track
	var positions []int64
	for rows.Next() {
		var t track
		var pos int64
		if err = rows.Scan(&t.trackID, &pos); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, t)
		positions = append(positions, pos)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	items, _, err := metadataFor(ctx, tx, batch, true)
	if err != nil {
		return err
	}
	byID := make(map[string]track, len(items))
	for _, t := range items {
		byID[t.trackID] = t
	}
	lookups := 0
	for i, ref := range batch {
		var mbid string
		if t, ok := byID[ref.trackID]; ok {
			if !uuid.Valid(t.recordingMBID) {
				if lookups == 2 {
					return nil
				}
				lookups++
			}
			mbid, err = s.recordingMBID(ctx, tx, a, token, t)
			if err != nil {
				return err
			}
		}
		if mbid == "" {
			p.Missing++
		} else {
			p.Recordings = append(p.Recordings, mbid)
		}
		p.Cursor = &positions[i]
	}
	p.Ready = len(batch) < 100
	return nil
}

func (s *Sender) replacePlaylist(ctx context.Context, tx *sql.Tx, a account, token, remote string, doc jspf, tracks []jspfTrack, adding bool) error {
	if !adding {
		if err := s.brainzWrite(ctx, tx, a, token, "/1/playlist/edit/"+remote, doc); err != nil {
			return err
		}
	}
	path := "/1/playlist/" + remote
	var current jspf
	if err := s.brainzCall(ctx, tx, a, token, path+"?fetch_metadata=false", nil, &current); err != nil {
		return err
	}
	count := len(current.Playlist.Tracks)
	// 追加成功后进程可能在提交游标前退出；以读回的前缀继续，不重复追加。
	prefix := adding && count <= len(tracks)
	for i, t := range current.Playlist.Tracks {
		if !prefix || !slices.Contains(t.Identifier, tracks[i].Identifier[0]) {
			prefix = false
			break
		}
	}
	if prefix {
		tracks = tracks[count:]
	} else if count > 0 {
		err := s.brainzWrite(ctx, tx, a, token, path+"/item/delete", map[string]int{"index": 0, "count": count})
		if err != nil {
			return err
		}
	}
	if len(tracks) > 0 {
		n := min(maxRecordingsPerAdd, len(tracks))
		err := s.brainzWrite(ctx, tx, a, token, path+"/item/add", jspf{jspfPlaylist{Tracks: tracks[:n]}})
		if err != nil {
			return err
		}
		if n < len(tracks) {
			return errPlaylistContinues
		}
	}
	return nil
}
