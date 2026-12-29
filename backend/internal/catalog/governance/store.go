// Package governance 提供发行修正、归组、默认版本、问题核对与认领的执行器和读取投影。
package governance

import (
	"context"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// Store 提供治理相关的只读投影；写入由执行器经 operations.Run 完成，鉴权由传输层负责。
type Store struct {
	database catalog.Queryer
	// claims 缓存待认领集合，只有读取连接池的 Store 才有。
	claims *claimCache
	// candidates 缓存艺人候选的待处理计数，只有读取连接池的 Store 才有。
	candidates *artistCandidateReads
}

// NewStore 返回读取 database 的治理 Store。
func NewStore(database catalog.Queryer) *Store {
	store := &Store{database: database}
	if pool, ok := database.(catalog.ReadTransactionBeginner); ok {
		store.claims = newClaimCache(pool)
		store.candidates = newArtistCandidateReads(pool)
	}
	return store
}

// WithLifecycle 让待认领集合的后台重建随应用停机取消，在开始读取之前调用；只用于读取连接池的 Store。
func (s *Store) WithLifecycle(ctx context.Context) *Store {
	s.claims.lifecycle = ctx
	return s
}

// WithClaimRefreshGap 设置两次重建待认领集合的最小间隔，在开始读取之前调用；只用于读取连接池的 Store。
func (s *Store) WithClaimRefreshGap(gap time.Duration) *Store {
	s.claims.set.Gap = gap
	return s
}
