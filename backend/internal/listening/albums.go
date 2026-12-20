package listening

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// recentAlbumBatch 是“最近播放专辑”按时间倒序每批读取的播放记录数。
const recentAlbumBatch = 500

// albumPlayFacts 按目录当前的归属把曲目连到发行组，缺失曲目的记录不计入。
const albumPlayFacts = `WITH facts AS NOT MATERIALIZED (` + catalog.TrackFactRowsSQL + `)`

// AlbumIDs 按本人的播放记录返回专辑组的一页；曲目按目录当前的在场归属计入所在组。
// 最近播放按组内最后播放时间倒序，常听按组内播放次数倒序，同值再按最后播放时间倒序、组 ID 升序。
func (s *Service) AlbumIDs(ctx context.Context, userID string, frequent bool, limit, offset int) ([]string, error) {
	if limit == 0 {
		return []string{}, nil
	}
	return catalog.ReadWithLocalJITOff(ctx, s.database, func(tx *sql.Tx) ([]string, error) {
		if frequent {
			return frequentAlbumIDs(ctx, tx, userID, limit, offset)
		}
		return recentAlbumIDs(ctx, tx, userID, limit, offset)
	})
}

// frequentAlbumIDs 的次数要数全部记录：先在 play_history_user_track_idx 上按曲目计数，再连到所在组聚合，排序与分页都在库里完成。
func frequentAlbumIDs(ctx context.Context, tx *sql.Tx, userID string, limit, offset int) ([]string, error) {
	rows, err := tx.QueryContext(ctx, albumPlayFacts+`, plays AS (
 SELECT track_id,count(*) AS plays,max(played_at) AS last FROM play_history WHERE user_id=$1::uuid GROUP BY track_id
) SELECT f.group_id::text FROM plays p JOIN facts f ON f.track_id=p.track_id WHERE f.present
 GROUP BY f.group_id ORDER BY sum(p.plays) DESC,max(p.last) DESC,f.group_id LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type recentAlbum struct {
	id   string
	last time.Time
}

// recentAlbumScan 沿 play_history_user_recent_idx 按播放时间倒序分批读取：组第一次出现时的时间就是它的最后播放时间。
// 凑够 want 个组、并读完与第 want 个组同一时刻的记录后停止，不再聚合全部历史。
type recentAlbumScan struct {
	userID  string
	want    int
	albums  []recentAlbum
	seen    map[string]bool
	afterAt time.Time
	afterID string
}

func recentAlbumIDs(ctx context.Context, tx *sql.Tx, userID string, limit, offset int) ([]string, error) {
	scan := recentAlbumScan{userID: userID, want: offset + limit, seen: map[string]bool{}}
	for {
		more, err := scan.next(ctx, tx)
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
	}
	albums := scan.albums
	sort.SliceStable(albums, func(i, j int) bool {
		if !albums[i].last.Equal(albums[j].last) {
			return albums[i].last.After(albums[j].last)
		}
		return albums[i].id < albums[j].id
	})
	ids := []string{}
	for _, a := range albums[min(offset, len(albums)):min(scan.want, len(albums))] {
		ids = append(ids, a.id)
	}
	return ids, nil
}

// next 读取一批记录并登记新出现的组，返回是否还要读下一批。
func (s *recentAlbumScan) next(ctx context.Context, tx *sql.Tx) (bool, error) {
	query := albumPlayFacts + ` SELECT p.played_at,p.id::text,f.group_id::text FROM play_history p JOIN facts f ON f.track_id=p.track_id
 WHERE p.user_id=$1::uuid AND f.present`
	args := []any{s.userID, recentAlbumBatch}
	if s.afterID != "" {
		query += ` AND (p.played_at,p.id)<($3,$4::uuid)`
		args = append(args, s.afterAt, s.afterID)
	}
	rows, err := tx.QueryContext(ctx, query+` ORDER BY p.played_at DESC,p.id DESC LIMIT $2`, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	read := 0
	for rows.Next() {
		var at time.Time
		var id, group string
		if err := rows.Scan(&at, &id, &group); err != nil {
			return false, err
		}
		if len(s.albums) >= s.want && at.Before(s.albums[s.want-1].last) {
			return false, nil
		}
		read++
		s.afterAt, s.afterID = at, id
		if !s.seen[group] {
			s.seen[group] = true
			s.albums = append(s.albums, recentAlbum{id: group, last: at})
		}
	}
	return read == recentAlbumBatch, rows.Err()
}
