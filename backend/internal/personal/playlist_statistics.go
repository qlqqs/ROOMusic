package personal

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// 封面取前四个不同的组，查找从小窗口开始。
const (
	maxCoverGroups   = 4
	firstCoverWindow = 32
)

func mergePlaylistStatistics(summary *PlaylistSummary, stats catalog.TrackCollectionStats, expected int64) error {
	if stats.MatchedCount != expected || stats.MissingCount < 0 || stats.MissingCount > expected || stats.UnknownDurationCount < 0 || stats.UnknownDurationCount > expected || stats.KnownDurationSeconds < 0 || math.IsNaN(stats.KnownDurationSeconds) {
		return fmt.Errorf("playlist catalog statistics incomplete or inconsistent")
	}
	if summary.MissingCount > MaxRevision-stats.MissingCount || summary.UnknownDurationCount > MaxRevision-stats.UnknownDurationCount {
		return fmt.Errorf("playlist statistics count overflow")
	}
	summary.MissingCount += stats.MissingCount
	summary.UnknownDurationCount += stats.UnknownDurationCount
	summary.DurationSeconds += stats.KnownDurationSeconds
	if math.IsInf(summary.DurationSeconds, 0) {
		return fmt.Errorf("playlist duration overflow")
	}
	return nil
}

// collectPlaylistCoverGroups 只为尚不足四组的卡片补位置事实；跳过文件不在的曲目，文件还在但没有封面的组照旧保留。
// 先读小窗口，单一组等退化形状指数增大窗口，仍不超过单批 10,000；统计始终由完整集合计算。
func collectPlaylistCoverGroups(ctx context.Context, source Catalog, summary *PlaylistSummary, ids []string) error {
	for start, size := 0, firstCoverWindow; start < len(ids) && len(summary.CoverGroups) < maxCoverGroups; size = min(size*2, TrackLimit) {
		end := min(start+size, len(ids))
		groups, err := appendCoverGroups(ctx, source, summary.CoverGroups, ids[start:end])
		if err != nil {
			return err
		}
		summary.CoverGroups = groups
		start = end
	}
	return nil
}

// appendCoverGroups 按次序补上这批在场曲目里尚未出现的组，凑满即停。
func appendCoverGroups(ctx context.Context, source Catalog, groups []CoverGroup, ids []string) ([]CoverGroup, error) {
	facts, err := personalTrackFacts(ctx, source, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if len(groups) == maxCoverGroups {
			break
		}
		fact := facts[id]
		if fact.Present && !slices.ContainsFunc(groups, func(group CoverGroup) bool { return group.GroupID == fact.GroupID }) {
			groups = append(groups, CoverGroup{GroupID: fact.GroupID})
		}
	}
	return groups, nil
}

// coverArtworks 一次读取各组的当前封面；不可用或没有封面的组为 nil。
func coverArtworks(ctx context.Context, source Catalog, groupIDs []string) (map[string]*catalog.ReleaseArtwork, error) {
	result := make(map[string]*catalog.ReleaseArtwork, len(groupIDs))
	if len(groupIDs) == 0 {
		return result, nil
	}
	groups, err := source.LoadReleaseGroupSummaries(ctx, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("load playlist covers: %w", err)
	}
	for _, id := range groupIDs {
		group, ok := groups[id]
		if !ok {
			return nil, fmt.Errorf("playlist cover group missing")
		}
		if !group.Available {
			continue
		}
		if group.Representative == nil {
			return nil, fmt.Errorf("playlist cover representative missing")
		}
		result[id] = group.Representative.Artwork
	}
	return result, nil
}
