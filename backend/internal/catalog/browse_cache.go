package catalog

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/revisioncache"
)

const (
	// 目录有写入时，请求最多为新缓存等这么久，等不到就用旧缓存。
	browseRefreshWait = time.Second
	// 两次重建的最小间隔。要明显短于 browseRefreshWait，小曲库写入后立即读取才等得到新缓存。
	browseRefreshGap = 250 * time.Millisecond
)

// browseCaches 由连接池上的 Store 持有。重建在后台另开只读快照，不占用请求的连接。
type browseCaches struct {
	lifecycle context.Context
	library   *revisioncache.Cache[*browseLibrary]
	artists   *revisioncache.Cache[[]BrowseArtist]
	// artistLibrary 只按 catalog 修订号更新，收藏、评分和操作记录不会触发重算。
	artistLibrary *revisioncache.Cache[*artistLibrary]
	// 两份整库计数也按小曲库写入后立即读取取值；大曲库的重建间隔由“上次耗时的两倍”决定。
	stats         *revisioncache.Cache[CatalogStats]
	presentTracks *revisioncache.Cache[int64]
	// syncUsed 表示上次重建之后有客户端翻过同步曲目，下次重建时一并生成顺序，翻页不必在换代时再等。
	syncUsed atomic.Bool
}

func newBrowseCache[T any](name string) *revisioncache.Cache[T] {
	return &revisioncache.Cache[T]{Wait: browseRefreshWait, Gap: browseRefreshGap, RebuildFailed: func(err error) {
		slog.Warn("浏览缓存重建失败，继续使用旧缓存", "event", "catalog_browse_cache_rebuild_failed", "module", "catalog", "cache", name, "error", err)
	}}
}

// WithLifecycle 让后台重建随应用停机取消，在开始读取之前调用。
func (s *Store) WithLifecycle(ctx context.Context) *Store {
	s.browse.lifecycle = ctx
	return s
}
