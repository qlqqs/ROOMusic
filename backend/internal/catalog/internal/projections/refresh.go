// Package projections 负责目录字段变更后各读取投影的刷新次序。
package projections

import (
	"context"
	"database/sql"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
)

// Changes 列出事务触及的发行，以及确实改变艺人事实或搜索输入的对象。
type Changes struct {
	Releases         []string
	ArtistReleases   []string
	SearchReleases   []string
	SearchTracks     []string
	VisibilityTracks []string
}

// Union 按投影分别合并候选的影响范围，保证每个对象只发布一次。
func Union(changes []Changes) Changes {
	var out Changes
	for _, c := range changes {
		out.Releases = append(out.Releases, c.Releases...)
		out.ArtistReleases = append(out.ArtistReleases, c.ArtistReleases...)
		out.SearchReleases = append(out.SearchReleases, c.SearchReleases...)
		out.SearchTracks = append(out.SearchTracks, c.SearchTracks...)
		out.VisibilityTracks = append(out.VisibilityTracks, c.VisibilityTracks...)
	}
	unique := func(ids []string) []string {
		slices.Sort(ids)
		return slices.Compact(ids)
	}
	out.Releases = unique(out.Releases)
	out.ArtistReleases = unique(out.ArtistReleases)
	out.SearchReleases = unique(out.SearchReleases)
	out.SearchTracks = unique(out.SearchTracks)
	out.VisibilityTracks = slices.DeleteFunc(unique(out.VisibilityTracks), func(id string) bool {
		_, changed := slices.BinarySearch(out.SearchTracks, id)
		return changed
	})
	return out
}

func Refresh(ctx context.Context, tx *sql.Tx, changes Changes) error {
	if err := fieldlayers.RefreshReleases(ctx, tx, changes.Releases); err != nil {
		return err
	}
	if len(changes.ArtistReleases) > 0 {
		if err := artistgraph.Refresh(ctx, tx, changes.ArtistReleases); err != nil {
			return err
		}
	}
	for _, id := range changes.SearchReleases {
		if err := searchindex.RefreshRelease(ctx, tx, id); err != nil {
			return err
		}
	}
	if err := searchindex.RefreshTracks(ctx, tx, changes.SearchTracks); err != nil {
		return err
	}
	return searchindex.RefreshTrackVisibility(ctx, tx, changes.VisibilityTracks)
}

// RefreshGroups 在归组或撤销记录可见后，一起发布旧组和新组的字段与搜索投影。
func RefreshGroups(ctx context.Context, tx *sql.Tx, moved string, groups []string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id::text FROM releases WHERE group_id=ANY($1::uuid[]) ORDER BY id`, groups)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return Refresh(ctx, tx, Changes{Releases: ids, ArtistReleases: []string{moved}, SearchReleases: ids})
}
