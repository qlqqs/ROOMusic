package personal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type PlaylistsPage struct {
	Items      []PlaylistSummary `json:"items"`
	Pagination Pagination        `json:"pagination"`
}
type PlaylistDetail struct {
	Playlist PlaylistSummary `json:"playlist"`
}
type PlaylistItem struct {
	ID       string               `json:"id"`
	Position int64                `json:"position"`
	AddedAt  time.Time            `json:"added_at"`
	Track    catalog.TrackSummary `json:"track"`
}
type PlaylistItemsPage struct {
	Playlist        PlaylistState  `json:"playlist"`
	Items           []PlaylistItem `json:"items"`
	Pagination      Pagination     `json:"pagination"`
	PageAfterItemID *string        `json:"page_after_item_id"`
}
type ContainingPlaylist struct {
	PlaylistID string `json:"playlist_id"`
	Revision   int64  `json:"revision"`
}
type ContainingTrackResult struct {
	TrackID string               `json:"track_id"`
	Items   []ContainingPlaylist `json:"items"`
}

func (s *Service) Playlists(ctx context.Context, userID string, page Page) (PlaylistsPage, error) {
	offset, err := readPageOffset(page, 20, 1)
	if err != nil {
		return PlaylistsPage{}, err
	}
	tx, err := s.readTx(ctx)
	if err != nil {
		return PlaylistsPage{}, fmt.Errorf("begin playlists: %w", err)
	}
	defer tx.Rollback()
	var total int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM personal_playlists WHERE user_id=$1::uuid`, userID).Scan(&total); err != nil {
		return PlaylistsPage{}, fmt.Errorf("count playlists: %w", err)
	}
	states, err := readPlaylistPage(ctx, tx, userID, page.Size, offset)
	if err != nil {
		return PlaylistsPage{}, err
	}
	summaries, err := projectPlaylists(ctx, tx, s.catalogFor(tx), userID, states)
	if err != nil {
		return PlaylistsPage{}, err
	}
	if err := tx.Commit(); err != nil {
		return PlaylistsPage{}, fmt.Errorf("finish playlists: %w", err)
	}
	return PlaylistsPage{Items: summaries, Pagination: page.pagination(total)}, nil
}

func readPlaylistPage(ctx context.Context, tx *sql.Tx, userID string, size int, offset int64) ([]PlaylistState, error) {
	return readPlaylistStates(ctx, tx, size, `SELECT `+playlistColumns+` FROM personal_playlists WHERE user_id=$1::uuid ORDER BY (system_kind IS NOT NULL) DESC, updated_at DESC,personal_playlists.id ASC LIMIT $2 OFFSET $3`, userID, size, offset)
}

func readPlaylistStates(ctx context.Context, tx *sql.Tx, capacity int, query string, args ...any) ([]PlaylistState, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read playlist states: %w", err)
	}
	defer rows.Close()
	states := make([]PlaylistState, 0, capacity)
	for rows.Next() {
		state, err := scanPlaylist(rows)
		if err != nil {
			return nil, err
		}
		state.LocalizeName(i18n.FromContext(ctx))
		states = append(states, state)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return states, rows.Close()
}

// LoadPlaylistSummaries 按 ID 批量读取本人歌单，复用列表的统计和拼贴投影。
func (s *Service) LoadPlaylistSummaries(ctx context.Context, userID string, input []string) ([]PlaylistSummary, error) {
	ids, err := normalizeIDs(input, 50)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []PlaylistSummary{}, nil
	}
	tx, err := s.readTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin playlist summaries: %w", err)
	}
	defer tx.Rollback()
	states, err := readPlaylistStates(ctx, tx, len(ids), `SELECT `+playlistColumns+`
 FROM personal_playlists WHERE user_id=$1::uuid AND id=ANY($2::text[]::uuid[])`, userID, ids)
	if err != nil {
		return nil, err
	}
	summaries, err := projectPlaylists(ctx, tx, s.catalogFor(tx), userID, states)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("finish playlist summaries: %w", err)
	}
	return summaries, nil
}

func ownedPlaylistState(ctx context.Context, tx *sql.Tx, userID, playlistID string) (PlaylistState, error) {
	state, err := scanPlaylist(tx.QueryRowContext(ctx, `SELECT `+playlistColumns+` FROM personal_playlists WHERE user_id=$1::uuid AND id=$2::uuid`, userID, playlistID))
	if errors.Is(err, sql.ErrNoRows) {
		return PlaylistState{}, ErrNotFound
	}
	if err != nil {
		return PlaylistState{}, fmt.Errorf("read owned playlist: %w", err)
	}
	state.LocalizeName(i18n.FromContext(ctx))
	return state, nil
}

func (s *Service) Playlist(ctx context.Context, userID, playlistID string) (PlaylistDetail, error) {
	ids, err := normalizeIDs([]string{playlistID}, 1)
	if err != nil {
		return PlaylistDetail{}, err
	}
	tx, err := s.readTx(ctx)
	if err != nil {
		return PlaylistDetail{}, fmt.Errorf("begin playlist: %w", err)
	}
	defer tx.Rollback()
	state, err := ownedPlaylistState(ctx, tx, userID, ids[0])
	if err != nil {
		return PlaylistDetail{}, err
	}
	summaries, err := projectPlaylists(ctx, tx, s.catalogFor(tx), userID, []PlaylistState{state})
	if err != nil {
		return PlaylistDetail{}, err
	}
	if err := tx.Commit(); err != nil {
		return PlaylistDetail{}, fmt.Errorf("finish playlist: %w", err)
	}
	return PlaylistDetail{Playlist: summaries[0]}, nil
}

func (s *Service) PlaylistItems(ctx context.Context, userID, playlistID string, page Page) (PlaylistItemsPage, error) {
	ids, err := normalizeIDs([]string{playlistID}, 1)
	if err != nil {
		return PlaylistItemsPage{}, err
	}
	offset, err := readPageOffset(page, 100, 1)
	if err != nil {
		return PlaylistItemsPage{}, err
	}
	tx, err := s.readTx(ctx)
	if err != nil {
		return PlaylistItemsPage{}, fmt.Errorf("begin playlist items: %w", err)
	}
	defer tx.Rollback()
	state, err := ownedPlaylistState(ctx, tx, userID, ids[0])
	if err != nil {
		return PlaylistItemsPage{}, err
	}
	if page.Revision != nil && *page.Revision != state.Revision {
		return PlaylistItemsPage{}, ErrRevisionConflict
	}
	refs, err := readPlaylistItemPage(ctx, tx, userID, ids[0], page.Size+1, offset)
	if err != nil {
		return PlaylistItemsPage{}, err
	}
	result := PlaylistItemsPage{Playlist: state, Items: []PlaylistItem{}, Pagination: page.pagination(state.TrackCount)}
	if len(refs) > page.Size {
		next := refs[page.Size].ID
		result.PageAfterItemID = &next
		refs = refs[:page.Size]
	}
	trackIDs := make([]string, len(refs))
	for i, ref := range refs {
		trackIDs[i] = ref.TrackID
	}
	summaries, err := orderedTrackSummaries(ctx, s.catalogFor(tx), trackIDs, false)
	if err != nil {
		return PlaylistItemsPage{}, err
	}
	for i, ref := range refs {
		result.Items = append(result.Items, PlaylistItem{ID: ref.ID, Position: offset + int64(i) + 1, AddedAt: ref.AddedAt.UTC(), Track: summaries[i]})
	}
	if err := tx.Commit(); err != nil {
		return PlaylistItemsPage{}, fmt.Errorf("finish playlist items: %w", err)
	}
	return result, nil
}

func readPlaylistItemPage(ctx context.Context, tx *sql.Tx, userID, playlistID string, size int, offset int64) ([]ItemRef, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id::text,track_id::text,added_at FROM personal_playlist_items WHERE user_id=$1::uuid AND playlist_id=$2::uuid ORDER BY order_key ASC LIMIT $3 OFFSET $4`, userID, playlistID, size, offset)
	if err != nil {
		return nil, fmt.Errorf("read playlist item page: %w", err)
	}
	defer rows.Close()
	refs := make([]ItemRef, 0, size)
	for rows.Next() {
		var ref ItemRef
		if err := rows.Scan(&ref.ID, &ref.TrackID, &ref.AddedAt); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return refs, rows.Close()
}

func (s *Service) ContainingTrack(ctx context.Context, userID, trackID string) (ContainingTrackResult, error) {
	ids, err := normalizeIDs([]string{trackID}, 1)
	if err != nil {
		return ContainingTrackResult{}, err
	}
	result := ContainingTrackResult{TrackID: ids[0], Items: []ContainingPlaylist{}}
	rows, err := s.database.QueryContext(ctx, `SELECT p.id::text,p.revision FROM personal_playlist_items i JOIN personal_playlists p ON p.user_id=i.user_id AND p.id=i.playlist_id WHERE i.user_id=$1::uuid AND p.user_id=$1::uuid AND i.track_id=$2::uuid AND p.system_kind IS NULL ORDER BY p.id ASC LIMIT 1000`, userID, ids[0])
	if err != nil {
		return ContainingTrackResult{}, fmt.Errorf("read containing playlists: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item ContainingPlaylist
		if err := rows.Scan(&item.PlaylistID, &item.Revision); err != nil {
			return ContainingTrackResult{}, err
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return ContainingTrackResult{}, err
	}
	if err := rows.Close(); err != nil {
		return ContainingTrackResult{}, err
	}
	return result, nil
}

// projectPlaylists 读取所选歌单的完整统计，并一次补齐封面组摘要。
func projectPlaylists(ctx context.Context, tx *sql.Tx, source Catalog, userID string, states []PlaylistState) ([]PlaylistSummary, error) {
	result := make([]PlaylistSummary, len(states))
	ids := make([]string, len(states))
	indexes := make(map[string]int, len(states))
	for i, state := range states {
		ids[i], indexes[state.ID] = state.ID, i
		result[i] = PlaylistSummary{PlaylistState: state, CoverGroups: []CoverGroup{}}
	}
	if len(states) == 0 {
		return result, nil
	}
	if len(states) == 1 {
		if err := projectSinglePlaylist(ctx, tx, source, userID, &result[0]); err != nil {
			return nil, err
		}
	} else if err := projectPlaylistPage(ctx, tx, userID, ids, indexes, result); err != nil {
		return nil, err
	}
	groupIDs := make([]string, 0, len(states)*4)
	seenGroups := make(map[string]bool, len(states)*4)
	for _, summary := range result {
		for _, group := range summary.CoverGroups {
			if !seenGroups[group.GroupID] {
				seenGroups[group.GroupID] = true
				groupIDs = append(groupIDs, group.GroupID)
			}
		}
	}
	if len(groupIDs) == 0 {
		return result, nil
	}
	groups, err := source.LoadReleaseGroupSummaries(ctx, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("load playlist covers: %w", err)
	}
	for i := range result {
		for j, cover := range result[i].CoverGroups {
			group, ok := groups[cover.GroupID]
			if !ok {
				return nil, fmt.Errorf("playlist cover group missing")
			}
			if group.Available {
				if group.Representative == nil {
					return nil, fmt.Errorf("playlist cover representative missing")
				}
				result[i].CoverGroups[j].Artwork = group.Representative.Artwork
			}
		}
	}
	return result, nil
}

func projectSinglePlaylist(ctx context.Context, tx *sql.Tx, source Catalog, userID string, summary *PlaylistSummary) error {
	var count int64
	var cursor *playlistTrackRef
	for {
		refs, err := readPlaylistTrackBatch(ctx, tx, userID, []string{summary.ID}, cursor)
		if err != nil {
			return err
		}
		trackIDs := make([]string, len(refs))
		for i, ref := range refs {
			trackIDs[i] = ref.trackID
		}
		stats, err := source.LoadTrackCollectionStats(ctx, trackIDs)
		if err != nil {
			return err
		}
		if err = mergePlaylistStatistics(summary, stats, int64(len(refs))); err != nil {
			return err
		}
		count += stats.MatchedCount
		if err = collectPlaylistCoverGroups(ctx, source, summary, trackIDs); err != nil {
			return err
		}
		if len(refs) < TrackLimit {
			break
		}
		last := refs[len(refs)-1]
		cursor = &last
	}
	if count != summary.TrackCount {
		return fmt.Errorf("playlist track count inconsistent")
	}
	return nil
}

// 直接聚合所选歌单。封面按排序键查下一首文件还在、组尚未出现的曲目，找到四组即停止。
const playlistPageStatsSQL = `WITH RECURSIVE facts AS NOT MATERIALIZED (` + catalog.TrackFactRowsSQL + `),
 totals AS (
 SELECT i.playlist_id,count(*) AS matched,count(*) FILTER (WHERE NOT f.present) AS missing,
  coalesce(sum(f.duration_seconds),0) AS duration,count(*)-count(f.duration_seconds) AS unknown
 FROM personal_playlist_items i JOIN facts f ON f.track_id=i.track_id
 WHERE i.user_id=$1 AND i.playlist_id=ANY($2::text[]::uuid[])
 GROUP BY i.playlist_id
 ), covers(playlist_id,last_key,groups) AS (
 SELECT unnest($2::text[]::uuid[]),NULL::bigint,ARRAY[]::uuid[]
 UNION ALL
 SELECT c.playlist_id,n.order_key,array_append(c.groups,n.group_id) FROM covers c
 CROSS JOIN LATERAL (
  SELECT i.order_key,f.group_id FROM personal_playlist_items i JOIN facts f ON f.track_id=i.track_id
  WHERE i.user_id=$1 AND i.playlist_id=c.playlist_id AND (c.last_key IS NULL OR i.order_key>c.last_key)
    AND f.present AND f.group_id<>ALL(c.groups)
  ORDER BY i.order_key LIMIT 1
 ) n WHERE cardinality(c.groups)<4
 ), last_cover AS (
 SELECT DISTINCT ON (playlist_id) playlist_id,groups FROM covers ORDER BY playlist_id,cardinality(groups) DESC
 )
 SELECT c.playlist_id::text,coalesce(t.matched,0),coalesce(t.missing,0),coalesce(t.duration,0),coalesce(t.unknown,0),
  array_to_string(c.groups,',')
 FROM last_cover c LEFT JOIN totals t USING(playlist_id)`

func projectPlaylistPage(ctx context.Context, tx *sql.Tx, userID string, ids []string, indexes map[string]int, summaries []PlaylistSummary) error {
	rows, err := tx.QueryContext(ctx, playlistPageStatsSQL, userID, ids)
	if err != nil {
		return fmt.Errorf("read playlist statistics: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, groups string
		var stats catalog.TrackCollectionStats
		if err := rows.Scan(&id, &stats.MatchedCount, &stats.MissingCount, &stats.KnownDurationSeconds, &stats.UnknownDurationCount, &groups); err != nil {
			return err
		}
		summary := &summaries[indexes[id]]
		if err := mergePlaylistStatistics(summary, stats, summary.TrackCount); err != nil {
			return err
		}
		if groups != "" {
			for _, groupID := range strings.Split(groups, ",") {
				summary.CoverGroups = append(summary.CoverGroups, CoverGroup{GroupID: groupID})
			}
		}
	}
	return rows.Err()
}
