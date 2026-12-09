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
	Releases                               []string
	AttentionReleases                      []string
	ArtistReleases                         []string
	SearchReleases                         []string
	SearchTracks                           []string
	CheckSearchTracks, CheckSearchReleases []string
	VisibilityTracks                       []string
}

// Union 按投影分别合并候选的影响范围，保证每个对象只发布一次。
func Union(changes []Changes) Changes {
	var out Changes
	for _, c := range changes {
		out.AttentionReleases = append(out.AttentionReleases, c.AttentionReleases...)
		out.Releases = append(out.Releases, c.Releases...)
		out.ArtistReleases = append(out.ArtistReleases, c.ArtistReleases...)
		out.SearchReleases = append(out.SearchReleases, c.SearchReleases...)
		out.SearchTracks = append(out.SearchTracks, c.SearchTracks...)
		out.CheckSearchTracks = append(out.CheckSearchTracks, c.CheckSearchTracks...)
		out.CheckSearchReleases = append(out.CheckSearchReleases, c.CheckSearchReleases...)
		out.VisibilityTracks = append(out.VisibilityTracks, c.VisibilityTracks...)
	}
	unique := func(ids []string) []string {
		slices.Sort(ids)
		return slices.Compact(ids)
	}
	out.Releases = unique(out.Releases)
	out.AttentionReleases = slices.DeleteFunc(unique(out.AttentionReleases), func(id string) bool { _, ok := slices.BinarySearch(out.Releases, id); return ok })
	out.ArtistReleases = unique(out.ArtistReleases)
	out.SearchReleases = unique(out.SearchReleases)
	out.SearchTracks = unique(out.SearchTracks)
	out.CheckSearchTracks = excluding(unique(out.CheckSearchTracks), out.SearchTracks)
	out.CheckSearchReleases = excluding(unique(out.CheckSearchReleases), out.SearchReleases)
	out.VisibilityTracks = slices.DeleteFunc(unique(out.VisibilityTracks), func(id string) bool {
		_, changed := slices.BinarySearch(out.SearchTracks, id)
		return changed
	})
	return out
}

func Refresh(ctx context.Context, tx *sql.Tx, changes Changes) error {
	return refresh(ctx, tx, changes, nil)
}

func refresh(ctx context.Context, tx *sql.Tx, changes Changes, scanReleases []string) error {
	roleScope := scanReleases
	if len(changes.ArtistReleases) > 0 {
		roleScope = slices.Concat(roleScope, changes.ArtistReleases)
	}
	roleReleases, err := artistgraph.RoleDependentReleases(ctx, tx, roleScope)
	if err != nil {
		return err
	}
	var artistRoles []string
	if len(scanReleases) > 0 {
		artistRoles = excluding(roleReleases, changes.ArtistReleases)
	}
	mainContext := excluding(scanReleases, changes.Releases)
	if err := fieldlayers.RefreshScan(ctx, tx, changes.Releases, nil, mainContext); err != nil {
		return err
	}
	if len(changes.AttentionReleases) > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT catalog_refresh_attention($1::uuid[])`, changes.AttentionReleases); err != nil {
			return err
		}
	}
	if len(changes.ArtistReleases) > 0 || len(artistRoles) > 0 {
		restored, err := artistgraph.RefreshForBatch(ctx, tx, changes.ArtistReleases, artistRoles)
		if err != nil {
			return err
		}
		if len(restored) > 0 {
			changes.CheckSearchTracks = append(changes.CheckSearchTracks, restored...)
			changes = Union([]Changes{changes})
		}
	}
	// 字段先为艺人事实提供本批治理值，程序拆分等主署名替换后再核对。
	if len(roleReleases) > 0 {
		if err := fieldlayers.RefreshScan(ctx, tx, nil, roleReleases, slices.Concat(mainContext, changes.Releases)); err != nil {
			return err
		}
	}
	if err := searchindex.RefreshReleaseInputs(ctx, tx, changes.SearchReleases, changes.CheckSearchReleases); err != nil {
		return err
	}
	refreshed, err := searchindex.RefreshTrackInputs(ctx, tx, changes.SearchTracks, changes.CheckSearchTracks)
	if err != nil {
		return err
	}
	return searchindex.RefreshTrackVisibility(ctx, tx, excluding(changes.VisibilityTracks, refreshed))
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
