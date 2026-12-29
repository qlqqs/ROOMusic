package catalog

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
)

func artistSnapshot[T any](ctx context.Context, s *Store, read func(*Store) (T, error)) (T, error) {
	var zero T
	beginner, ok := s.database.(ReadTransactionBeginner)
	if !ok {
		return zero, fmt.Errorf("%w: artists require a snapshot-capable database", ErrQuery)
	}
	return readWithLocalJITOff(ctx, beginner, func(tx *sql.Tx) (T, error) {
		snapshot := NewStore(tx)
		if err := snapshot.requireArtistsReady(ctx); err != nil {
			return zero, err
		}
		return read(snapshot)
	})
}

func (s *Store) canonicalArtist(ctx context.Context, id string) (string, error) {
	resolved, err := s.resolveArtists(ctx, []string{id})
	if err != nil {
		return "", err
	}
	if canonical, ok := resolved[id]; ok {
		return canonical, nil
	}
	return "", ErrArtistNotFound
}

func (s *Store) artistNames(ctx context.Context, id string, page, size int) (ArtistPage[ArtistName], error) {
	result := ArtistPage[ArtistName]{ArtistID: id, Items: []ArtistName{}, Pagination: ArtistPagination{Page: page, PageSize: size}}
	if err := s.database.QueryRowContext(ctx, `WITH RECURSIVE `+artistgraph.NamesCTE+` SELECT count(*) FROM artist_names_selected`, id).Scan(&result.Pagination.Total); err != nil {
		return result, err
	}
	rows, err := s.database.QueryContext(ctx, `WITH RECURSIVE `+artistgraph.NamesCTE+`
 SELECT n.id::text,n.key_id::text,n.spelling,n.spelling=p.effective_display_name,n.origin
 FROM artist_names_selected n JOIN artist_profiles p ON p.artist_id=$1::uuid
 ORDER BY n.key_id,n.spelling COLLATE "C",n.id LIMIT $2 OFFSET $3`, id, size, (page-1)*size)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ArtistName
		if err := rows.Scan(&item.ID, &item.KeyID, &item.Name, &item.IsDisplayName, &item.Origin); err != nil {
			return result, err
		}
		result.Items = append(result.Items, item)
	}
	return result, rows.Err()
}

func (s *Store) ListArtistNames(ctx context.Context, id string, page, size int) (ArtistPage[ArtistName], error) {
	return artistSnapshot(ctx, s, func(snapshot *Store) (ArtistPage[ArtistName], error) {
		canonical, err := snapshot.canonicalArtist(ctx, id)
		if err != nil {
			return ArtistPage[ArtistName]{}, err
		}
		return snapshot.artistNames(ctx, canonical, page, size)
	})
}

func (s *Store) LoadArtist(ctx context.Context, id string) (ArtistDetail, error) {
	return artistSnapshot(ctx, s, func(snapshot *Store) (ArtistDetail, error) {
		canonical, err := snapshot.canonicalArtist(ctx, id)
		if err != nil {
			return ArtistDetail{}, err
		}
		// 旧身份详情保留自身摘要，只有子路由自动解析到合并后的身份。
		summaries, err := snapshot.loadArtistSummaries(ctx, []string{id}, nil)
		if err != nil {
			return ArtistDetail{}, err
		}
		summary, ok := summaries[id]
		if !ok {
			return ArtistDetail{}, fmt.Errorf("%w: missing artist profile", ErrQuery)
		}
		result := ArtistDetail{Artist: summary, Names: []ArtistName{}, RoleCounts: []ArtistRoleCount{}}
		if err := snapshot.readArtistMedia(ctx, canonical, &result); err != nil {
			return result, err
		}
		if canonical != id {
			result.RedirectArtistID = &canonical
		}
		if err := snapshot.database.QueryRowContext(ctx, `SELECT a.edit_revision,CASE WHEN o.display_name IS NULL THEN 'auto' ELSE 'manual' END FROM artists a LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE a.id=$1::uuid`, id).Scan(&result.Revision, &result.NameSource); err != nil {
			return result, err
		}
		names, err := snapshot.artistNames(ctx, id, 1, 20)
		if err != nil {
			return result, err
		}
		result.Names = names.Items
		result.NamesPagination = names.Pagination
		// 角色为空的一行是全部角色去重后的合计，专辑数与曲目数和各角色计数出自同一份参与明细。
		rows, err := snapshot.database.QueryContext(ctx, `WITH `+artistParticipationCTE+`
 SELECT role,count(DISTINCT track_id),count(DISTINCT track_id) FILTER (WHERE present),count(DISTINCT group_id) FILTER (WHERE present)
 FROM artist_participation GROUP BY GROUPING SETS ((role),()) ORDER BY `+artistRoleOrder, []string{id})
		if err != nil {
			return result, err
		}
		defer rows.Close()
		for rows.Next() {
			var count ArtistRoleCount
			var role sql.NullString
			var albums int64
			if err := rows.Scan(&role, &count.Total, &count.Present, &albums); err != nil {
				return result, err
			}
			if !role.Valid {
				result.Artist.AlbumCount, result.Artist.TrackCount = albums, count.Present
				continue
			}
			count.Role = role.String
			result.RoleCounts = append(result.RoleCounts, count)
		}
		return result, rows.Err()
	})
}

const artistVisiblePredicate = `EXISTS (
 SELECT 1 FROM artist_effective_credits e WHERE e.artist_id=a.id AND (
 EXISTS (SELECT 1 FROM tracks t WHERE t.id=e.track_id AND t.source_status='present') OR
 EXISTS (SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=e.release_id AND t.source_status='present')))`

// ListArtists 的成员、次序和总数取自艺人缓存，写入期间可能落后。可能等待后台重建，调用方不能占着数据库连接。
func (s *Store) ListArtists(ctx context.Context, params ArtistListParams) (ArtistPage[ArtistSummary], error) {
	library, _, err := s.artistLibrary(ctx)
	if err != nil {
		return ArtistPage[ArtistSummary]{}, err
	}
	return artistSnapshot(ctx, s, func(snapshot *Store) (ArtistPage[ArtistSummary], error) {
		result := ArtistPage[ArtistSummary]{Items: []ArtistSummary{}, Pagination: ArtistPagination{Page: params.Page, PageSize: params.PageSize}}
		ids, total, err := snapshot.artistPage(ctx, library, params, BrowsePage{Limit: params.PageSize, Offset: (params.Page - 1) * params.PageSize})
		if err != nil {
			return result, err
		}
		result.Pagination.Total = total
		result.Items, err = snapshot.presentArtists(ctx, ids, library)
		return result, err
	})
}

func (s *Store) artistIDs(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}
