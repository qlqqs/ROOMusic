package catalog

import (
	"context"
	"fmt"
)

// ReleaseGroupSort 是组列表的服务器排序白名单；零值沿用原有标题排序。
type ReleaseGroupSort string

const (
	ReleaseGroupSortTitle       ReleaseGroupSort = "title"
	ReleaseGroupSortAddedAtDesc ReleaseGroupSort = "added_at_desc"
)

func releaseGroupOrder(sort ReleaseGroupSort) string {
	if sort == ReleaseGroupSortAddedAtDesc {
		return "ranked.added_at DESC, ranked.group_id DESC"
	}
	return "catalog_list_sort_key(releases.title) COLLATE \"C\",catalog_list_sort_key(releases.artist) COLLATE \"C\",releases.id"
}

// ListRecentlyAddedReleaseGroups 从浏览缓存取最近八张可见专辑，写入期间可能落后。
func (s *Store) ListRecentlyAddedReleaseGroups(ctx context.Context) ([]ReleaseGroupSummary, error) {
	library, err := s.browseLibrary(ctx)
	if err != nil {
		return nil, err
	}
	return s.releaseGroupsInOrder(ctx, library.webAlbumPage(ReleaseGroupSortAddedAtDesc, BrowsePage{Limit: 8}))
}

// releaseGroupsInOrder 依输入顺序补齐组摘要，缓存之后已不可见的组略去。
func (s *Store) releaseGroupsInOrder(ctx context.Context, ids []string) ([]ReleaseGroupSummary, error) {
	summaries, err := s.loadSearchGroups(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: release group summaries: %w", ErrQuery, err)
	}
	items := make([]ReleaseGroupSummary, 0, len(ids))
	for _, id := range ids {
		if summary, ok := summaries[id]; ok {
			items = append(items, summary)
		}
	}
	return items, nil
}
