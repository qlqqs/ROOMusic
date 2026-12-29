package governance

import (
	"context"
	"database/sql"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
)

type ArtistCandidateCounts struct {
	Name         int64 `json:"name"`
	SameExternal int64 `json:"same_external"`
	Identity     int64 `json:"identity"`
}

type ArtistCandidateQueue struct {
	Items      any                      `json:"items"`
	Pagination catalog.ArtistPagination `json:"pagination"`
	Summary    ArtistCandidateCounts    `json:"summary"`
}

const visibleCandidateArtistsSQL = `WITH visible_artists AS NOT MATERIALIZED (
 SELECT a.id FROM artists a JOIN artist_profiles p ON p.artist_id=a.id
 WHERE NOT EXISTS (SELECT FROM artist_overrides o WHERE o.artist_id=a.id AND o.redirect_artist_id IS NOT NULL)
 AND EXISTS (SELECT FROM artist_effective_credits c WHERE c.artist_id=a.id AND (
 EXISTS (SELECT FROM tracks t WHERE t.id=c.track_id AND t.source_status='present') OR
 EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=c.release_id AND t.source_status='present'))))`

// artistCandidateReads 保存候选列表用的连接池与三个待处理计数。键对应计数读到的全部内容，同一个键的结果不会变，有效期只用来清掉旧键。
type artistCandidateReads struct {
	pool   catalog.ReadTransactionBeginner
	counts shortcache.Cache[ArtistCandidateCounts]
}

func newArtistCandidateReads(pool catalog.ReadTransactionBeginner) *artistCandidateReads {
	return &artistCandidateReads{pool: pool, counts: shortcache.Cache[ArtistCandidateCounts]{TTL: time.Minute}}
}

// artistCandidateCountsKeySQL 对应计数读到的内容。
// 名字键、绑定、作用域覆盖、两张信号表、忽略和不同身份名字对不推进修订号，但只随四个域里的表同事务写入。
// 模型建议在采纳开始和放弃时单独改状态，所以待决定的艺人身份建议另算一份摘要。
const artistCandidateCountsKeySQL = `SELECT concat_ws('/',catalog+indexes+merge_inputs+inbox,
 (SELECT md5(string_agg(x.id::text,',' ORDER BY x.id)) FROM curation_model_exceptions x WHERE x.status='open' AND x.tool='resolve_artist_identity'))
 FROM catalog_read_versions WHERE id`

func readArtistCandidateCounts(ctx context.Context, tx *sql.Tx) (ArtistCandidateCounts, error) {
	var counts ArtistCandidateCounts
	for _, count := range []struct {
		query string
		into  *int64
	}{
		{sameExternalPairsSQL + " SELECT count(*) FROM pairs", &counts.SameExternal},
		{identityCandidatesSQL + " SELECT count(*) FROM candidates", &counts.Identity},
		{artistCandidatesGroupedSQL + " SELECT count(*) FROM grouped", &counts.Name},
	} {
		if err := tx.QueryRowContext(ctx, count.query).Scan(count.into); err != nil {
			return ArtistCandidateCounts{}, err
		}
	}
	return counts, nil
}

// ReadArtistCandidateQueue 在同一快照中读取计数的键与当前页，计数没有缓存时也在这个快照里现算。名字计数只含待处理项。
// 只用于读取连接池的 Store。
func (s *Store) ReadArtistCandidateQueue(ctx context.Context, kind string, ignored bool, page, size int) (ArtistCandidateQueue, error) {
	result := ArtistCandidateQueue{Pagination: catalog.ArtistPagination{Page: page, PageSize: size}}
	if page < 1 || size < 1 || size > 100 || (kind != "name" && kind != "same_external" && kind != "identity") || (ignored && kind != "name") {
		return result, invalidArtistScope()
	}
	// 计数由同时到达的请求共用，发起者离开时不取消。
	shared := context.WithoutCancel(ctx)
	tx, err := s.candidates.pool.BeginTx(shared, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err := checkCandidateReady(ctx, tx); err != nil {
		return result, err
	}
	var key string
	if err := tx.QueryRowContext(ctx, artistCandidateCountsKeySQL).Scan(&key); err != nil {
		return result, err
	}
	result.Summary, err = s.candidates.counts.Get(key, func() (ArtistCandidateCounts, error) { return readArtistCandidateCounts(shared, tx) })
	if err != nil {
		return result, err
	}
	switch {
	case ignored:
		names := catalog.ArtistPage[ArtistCandidate]{Pagination: result.Pagination}
		err = readNameCandidates(ctx, tx, &names, true)
		result.Items, result.Pagination = names.Items, names.Pagination
	case kind == "name":
		result.Pagination.Total = result.Summary.Name
		list := nameCandidates(false)
		// 列表项不带收件箱的时间，不必计算。
		list.at = "NULL::timestamptz"
		window, args := candidateWindow("grouped g", list.order, page, size)
		result.Items, _, err = loadNameCandidates(ctx, tx, artistCandidateResolvedSQL, list, window, args...)
	case kind == "same_external":
		result.Pagination.Total = result.Summary.SameExternal
		result.Items, err = readSameExternal(ctx, tx, page, size)
	case kind == "identity":
		result.Pagination.Total = result.Summary.Identity
		result.Items, err = readIdentityCandidates(ctx, tx, page, size)
	}
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
