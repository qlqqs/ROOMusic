package catalog

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
)

// ListArtistAlbums 默认仅列专辑艺人参与，可通过 Participation 扩展到所有参与或只列其他参与。
func (s *Store) ListArtistAlbums(ctx context.Context, id string, page, size int, options ...ArtistAlbumOptions) (ArtistPage[ArtistAlbum], error) {
	var option ArtistAlbumOptions
	if len(options) > 1 {
		return ArtistPage[ArtistAlbum]{}, fmt.Errorf("%w: multiple artist album options", ErrQuery)
	}
	if len(options) == 1 {
		option = options[0]
	}
	switch option.Participation {
	case "", "any", "appears_on":
	default:
		return ArtistPage[ArtistAlbum]{}, fmt.Errorf("%w: invalid artist album participation", ErrQuery)
	}
	return artistSnapshot(ctx, s, func(snapshot *Store) (ArtistPage[ArtistAlbum], error) {
		canonical, err := snapshot.canonicalArtist(ctx, id)
		if err != nil {
			return ArtistPage[ArtistAlbum]{}, err
		}
		result := ArtistPage[ArtistAlbum]{ArtistID: canonical, Items: []ArtistAlbum{}, Pagination: ArtistPagination{Page: page, PageSize: size}}
		prefix, rolesSQL := artistAlbumsSQL(option.Participation)
		args := []any{[]string{canonical}, searchindex.EscapeLike(option.Query)}
		// 总数随页一起取出，大作曲家的参与集每次请求只展开一遍。
		rows, err := snapshot.database.QueryContext(ctx, prefix+`
 SELECT c.group_id::text,c.credited_release_id::text,`+rolesSQL+`,count(*) OVER () FROM selected c
 ORDER BY catalog_list_sort_key(c.title) COLLATE "C",c.group_id LIMIT $3 OFFSET $4`, append(args, size, (page-1)*size)...)
		if err != nil {
			return result, err
		}
		ids := []string{}
		items := []ArtistAlbum{}
		for rows.Next() {
			var group string
			var item ArtistAlbum
			var roles []byte
			if err := rows.Scan(&group, &item.CreditedReleaseID, &roles, &result.Pagination.Total); err != nil {
				rows.Close()
				return result, err
			}
			if err := json.Unmarshal(roles, &item.Roles); err != nil {
				rows.Close()
				return result, err
			}
			ids = append(ids, group)
			items = append(items, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return result, err
		}
		// 越过末页时没有行可以带出总数。
		if len(ids) == 0 && page > 1 {
			err := snapshot.database.QueryRowContext(ctx, prefix+` SELECT count(*) FROM selected`, args...).Scan(&result.Pagination.Total)
			return result, err
		}
		summaries, err := snapshot.loadSearchGroups(ctx, ids)
		if err != nil {
			return result, err
		}
		for i, id := range ids {
			group, ok := summaries[id]
			if !ok {
				return result, fmt.Errorf("%w: artist album unavailable", ErrQuery)
			}
			items[i].Group = group
		}
		result.Items = items
		return result, nil
	})
}

func artistAlbumsSQL(participation string) (string, string) {
	const albumArtistCredits = `SELECT DISTINCT e.release_id FROM artist_effective_credits e WHERE e.artist_id=ANY($1::uuid[]) AND e.role='album_artist'`
	prefix := `WITH `
	credits := albumArtistCredits
	roles := `'null'::jsonb`
	groupFilter := ""
	if participation == "any" || participation == "appears_on" {
		// 与安全摘要同一参与口径：发行级展开全部轨，轨级只取该轨；missing 不制造可见参与。
		prefix += artistParticipationCTE + `, album_participation AS MATERIALIZED (
 SELECT DISTINCT group_id,release_id,role FROM artist_participation WHERE present), `
		credits = `SELECT DISTINCT release_id FROM album_participation`
		roles = `(SELECT jsonb_agg(role ORDER BY ` + artistRoleOrder + `) FROM (
 SELECT DISTINCT role FROM album_participation WHERE group_id=c.group_id) roles)`
	}
	if participation == "appears_on" {
		prefix += `album_artist_groups AS (
 SELECT DISTINCT releases.group_id FROM ` + releasesql.ReleaseSource + `
 WHERE releases.id IN (` + albumArtistCredits + `) AND ` + releasesql.ReleaseVisiblePredicate + `), `
		groupFilter = ` AND NOT EXISTS (SELECT 1 FROM album_artist_groups g WHERE g.group_id=releases.group_id)`
	}
	prefix += `credited AS MATERIALIZED (
 SELECT DISTINCT ON (releases.group_id) releases.group_id,releases.id AS credited_release_id
 FROM ` + releasesql.ReleaseSource + ` WHERE releases.id IN (` + credits + `) AND ` + releasesql.ReleaseVisiblePredicate + groupFilter + `
 ORDER BY releases.group_id,` + releasesql.ReleaseGroupMemberOrder + `), representatives AS (
 SELECT DISTINCT ON (releases.group_id) releases.group_id,releases.id,releases.title
 FROM ` + releasesql.ReleaseSource + ` WHERE releases.group_id IN (SELECT group_id FROM credited) AND ` + releasesql.ReleaseVisiblePredicate + `
 ORDER BY releases.group_id,` + releasesql.ReleaseGroupMemberOrder + `), selected AS (
 SELECT c.group_id,c.credited_release_id,r.id,r.title FROM credited c JOIN representatives r ON r.group_id=c.group_id
 WHERE $2='' OR EXISTS (SELECT 1 FROM ` + releasesql.ReleaseSource + `
 WHERE releases.group_id=c.group_id AND ` + releasesql.ReleaseVisiblePredicate + ` AND releases.title ILIKE '%'||$2||'%' ESCAPE '~'))`
	return prefix, roles
}

const releaseTrackOrder = `m.release_id,m.position,COALESCE(t.sort_position,t.position),t.id`

// 仅在发行缺少标题投影时读取有效标题，避免全库排序逐发行聚合字段层。
const releaseTitleOrder = `COALESCE(s.search_title,(SELECT lower(r.title) FROM release_effective r WHERE r.id=m.release_id)) COLLATE "C"`
const artistTrackOrder = releaseTitleOrder + `,` + releaseTrackOrder
const artistTrackOrderingJoins = ` JOIN tracks t ON t.id=c.track_id JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins
const trackReleaseOrderingJoins = ` LEFT JOIN catalog_projection_subject_state s ON s.subject_kind='release' AND s.subject_id=m.release_id `

func (s *Store) ListArtistTracks(ctx context.Context, id, role string, page, size int) (ArtistPage[TrackSummary], error) {
	return artistSnapshot(ctx, s, func(snapshot *Store) (ArtistPage[TrackSummary], error) {
		canonical, err := snapshot.canonicalArtist(ctx, id)
		if err != nil {
			return ArtistPage[TrackSummary]{}, err
		}
		result := ArtistPage[TrackSummary]{ArtistID: canonical, Items: []TrackSummary{}, Pagination: ArtistPagination{Page: page, PageSize: size}}
		prefix := `WITH candidates AS MATERIALIZED (SELECT DISTINCT track_id FROM artist_effective_credits WHERE artist_id=$1::uuid AND role=$2 AND track_id IS NOT NULL)`
		rows, err := snapshot.database.QueryContext(ctx, prefix+` SELECT c.track_id::text,count(*) OVER () FROM candidates c `+artistTrackOrderingJoins+` ORDER BY `+artistTrackOrder+` LIMIT $3 OFFSET $4`, canonical, role, size, (page-1)*size)
		if err != nil {
			return result, err
		}
		defer rows.Close()
		ids := []string{}
		for rows.Next() {
			var track string
			if err := rows.Scan(&track, &result.Pagination.Total); err != nil {
				return result, err
			}
			ids = append(ids, track)
		}
		if err := rows.Err(); err != nil {
			return result, err
		}
		// 越过末页时没有行可以带出总数。
		if len(ids) == 0 && page > 1 {
			err := snapshot.database.QueryRowContext(ctx, prefix+` SELECT count(*) FROM candidates`, canonical, role).Scan(&result.Pagination.Total)
			return result, err
		}
		result.Items, err = snapshot.completeTrackSummaries(ctx, ids, false)
		return result, err
	})
}

const trackQueueLimit = 10000

func randomTrackOrder(seedParam int) string {
	return fmt.Sprintf(`md5($%d::text||':'||t.id::text),t.id`, seedParam)
}

const artistQueueCandidates = `WITH candidates AS MATERIALIZED (
 SELECT e.track_id FROM artist_effective_credits e WHERE e.artist_id=$1::uuid AND e.track_id IS NOT NULL
 UNION SELECT t.id FROM artist_effective_credits e JOIN media m ON m.release_id=e.release_id JOIN tracks t ON t.medium_id=m.id WHERE e.artist_id=$1::uuid AND e.release_id IS NOT NULL
)`

func artistQueueSQL(order string) string {
	limit := fmt.Sprintf(" LIMIT %d", trackQueueLimit)
	if order == "random" {
		return artistQueueCandidates + ` SELECT c.track_id::text FROM candidates c JOIN tracks t ON t.id=c.track_id
 WHERE t.source_status='present' ORDER BY ` + randomTrackOrder(2) + limit
	}
	return artistQueueCandidates + ` SELECT c.track_id::text FROM candidates c ` + artistTrackOrderingJoins + ` WHERE t.source_status='present' ORDER BY ` + artistTrackOrder + limit
}

func (s *Store) LoadArtistQueue(ctx context.Context, id, order string, seed *string) (ArtistQueue, error) {
	return artistSnapshot(ctx, s, func(snapshot *Store) (ArtistQueue, error) {
		canonical, err := snapshot.canonicalArtist(ctx, id)
		if err != nil {
			return ArtistQueue{}, err
		}
		result := ArtistQueue{ArtistID: canonical, Order: order, Seed: seed, Items: []TrackSummary{}, Limit: trackQueueLimit}
		if err := snapshot.database.QueryRowContext(ctx, artistQueueCandidates+` SELECT count(*) FILTER(WHERE t.source_status='present'),count(*) FILTER(WHERE t.source_status<>'present') FROM candidates c JOIN tracks t ON t.id=c.track_id`, canonical).Scan(&result.Total, &result.MissingTotal); err != nil {
			return result, err
		}
		args := []any{canonical}
		if order == "random" {
			if seed == nil {
				return result, fmt.Errorf("missing queue seed")
			}
			args = append(args, *seed)
		}
		ids, err := snapshot.artistIDs(ctx, artistQueueSQL(order), args...)
		if err != nil {
			return result, err
		}
		result.Items, err = snapshot.completeTrackSummaries(ctx, ids, true)
		if err != nil {
			return result, err
		}
		result.Returned = len(result.Items)
		result.Truncated = result.Total > int64(result.Returned)
		return result, nil
	})
}

// 每批先关闭 rows 再补下一批；整个队列沿调用方同一个 RR 快照，任何缺项整体失败。
func (s *Store) completeTrackSummaries(ctx context.Context, ids []string, presentOnly bool) ([]TrackSummary, error) {
	result := make([]TrackSummary, 0, len(ids))
	for start := 0; start < len(ids); start += maxSummaryTrackIDs {
		batch := ids[start:min(start+maxSummaryTrackIDs, len(ids))]
		summaries, err := s.LoadTrackSummaries(ctx, batch)
		if err != nil {
			return nil, err
		}
		for _, id := range batch {
			item, ok := summaries[id]
			if !ok || (presentOnly && !item.Present) {
				return nil, fmt.Errorf("%w: track summary unavailable", ErrQuery)
			}
			result = append(result, item)
		}
	}
	return result, nil
}
