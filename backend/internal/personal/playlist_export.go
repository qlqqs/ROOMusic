package personal

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type PlaylistExport struct {
	Name, Body string
}

func (s *Service) ExportPlaylist(ctx context.Context, userID, playlistID string) (PlaylistExport, error) {
	if !uuid.Valid(playlistID) {
		return PlaylistExport{}, ErrInvalidInput
	}
	tx, err := s.readTx(ctx)
	if err != nil {
		return PlaylistExport{}, err
	}
	defer tx.Rollback()
	state, err := ownedPlaylistState(ctx, tx, userID, playlistID)
	if err != nil {
		return PlaylistExport{}, err
	}
	source := catalog.NewStore(tx)
	var body strings.Builder
	body.WriteString("#EXTM3U\n")
	var cursor *playlistTrackRef
	for {
		refs, err := readPlaylistTrackBatch(ctx, tx, userID, []string{playlistID}, cursor)
		if err != nil {
			return PlaylistExport{}, err
		}
		if len(refs) == 0 {
			break
		}
		ids := make([]string, len(refs))
		for i, ref := range refs {
			ids[i] = ref.trackID
		}
		tracks, err := source.PlaylistExportTracks(ctx, ids)
		if err != nil {
			return PlaylistExport{}, err
		}
		byID := make(map[string]catalog.PlaylistFileTrack, len(tracks))
		for _, track := range tracks {
			byID[track.ID] = track
		}
		for _, id := range ids {
			track, ok := byID[id]
			if !ok {
				return PlaylistExport{}, fmt.Errorf("missing catalog facts for playlist export")
			}
			writeM3UTrack(&body, track)
		}
		if len(refs) < TrackLimit {
			break
		}
		cursor = &refs[len(refs)-1]
	}
	if err := tx.Commit(); err != nil {
		return PlaylistExport{}, err
	}
	return PlaylistExport{state.Name, body.String()}, nil
}

var m3uLineText = strings.NewReplacer("\r", " ", "\n", " ")

func writeM3UTrack(body *strings.Builder, t catalog.PlaylistFileTrack) {
	seconds := "-1"
	if t.Seconds > 0 && !math.IsInf(t.Seconds, 0) && !math.IsNaN(t.Seconds) {
		seconds = strconv.FormatFloat(math.Round(t.Seconds), 'f', 0, 64)
	}
	body.WriteString("#EXTINF:")
	body.WriteString(seconds)
	body.WriteByte(',')
	body.WriteString(m3uLineText.Replace(t.Artist))
	body.WriteString(" - ")
	body.WriteString(m3uLineText.Replace(t.Title))
	body.WriteByte('\n')
	if strings.HasPrefix(t.Path, "#") {
		body.WriteString("./")
	}
	body.WriteString(m3uLineText.Replace(t.Path))
	body.WriteByte('\n')
}
