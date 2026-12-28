package zones

import (
	"context"
	"maps"
	"sync"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

// summaryCacheLimit 是摘要缓存的曲目上限，超过时清空重建。
const summaryCacheLimit = 50_000

// summaryRevisionSQL 覆盖曲目摘要读到的全部表所属的域。向量（sonic）不进摘要，不放进来。
const summaryRevisionSQL = `SELECT catalog+indexes+merge_inputs+inbox FROM catalog_read_versions WHERE id`

// summaryCache 按目录的读取修订号复用曲目摘要，所有用户共用；摘要不含个人状态。
// 摘要的指针字段与各播放区共享，交给调用方外部前须经 cloneTrack 复制。
type summaryCache struct {
	mu       sync.Mutex
	revision int64
	tracks   map[string]catalog.TrackSummary
}

// take 返回该修订号下已有的摘要与仍需读库的 ID；修订号不同时先清空。
func (c *summaryCache) take(revision int64, ids []string) (map[string]catalog.TrackSummary, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.revision != revision {
		c.revision, c.tracks = revision, nil
	}
	found := make(map[string]catalog.TrackSummary, len(ids))
	var missing []string
	for _, id := range ids {
		if track, ok := c.tracks[id]; ok {
			found[id] = track
		} else {
			missing = append(missing, id)
		}
	}
	return found, missing
}

// put 存入在 revision 之后读到的摘要；读取期间缓存已换到别的修订号时放弃，避免把旧内容记成新的。
func (c *summaryCache) put(revision int64, loaded map[string]catalog.TrackSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.revision != revision {
		return
	}
	if c.tracks == nil || len(c.tracks)+len(loaded) > summaryCacheLimit {
		c.tracks = make(map[string]catalog.TrackSummary, len(loaded))
	}
	maps.Copy(c.tracks, loaded)
}

// loadSummaries 返回调用方独占的映射，可以往里补充曲目。
func (s *Service) loadSummaries(ctx context.Context, entries []queue.Entry) (map[string]catalog.TrackSummary, error) {
	ids := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !seen[e.TrackID] {
			seen[e.TrackID] = true
			ids = append(ids, e.TrackID)
		}
	}
	if len(ids) == 0 {
		return map[string]catalog.TrackSummary{}, nil
	}
	// 修订号先于摘要读取：其间提交的目录变化只会让缓存多清一次，不会留下旧内容。
	var revision int64
	if err := s.db.QueryRowContext(ctx, summaryRevisionSQL).Scan(&revision); err != nil {
		return nil, databaseError(err)
	}
	out, missing := s.summaries.take(revision, ids)
	if len(missing) == 0 {
		return out, nil
	}
	loaded := make(map[string]catalog.TrackSummary, len(missing))
	for start := 0; start < len(missing); start += 1000 {
		batch, err := catalog.NewStore(s.db).LoadTrackSummaries(ctx, missing[start:min(start+1000, len(missing))])
		if err != nil {
			return nil, databaseError(err)
		}
		maps.Copy(loaded, batch)
	}
	s.summaries.put(revision, loaded)
	maps.Copy(out, loaded)
	return out, nil
}
