// Package inbox 汇总管理员待处理和已处理的对象。
package inbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/revisioncache"
)

var categories = map[string][]string{
	"open": apicontract.InboxOpenCategories(), "done": apicontract.InboxDoneCategories(),
}

func ValidFilter(view, category string) bool {
	values, ok := categories[view]
	return ok && (category == "" || slices.Contains(values, category))
}

type ReleaseItem struct {
	Release catalog.ReleaseSummary `json:"release"`
	GroupID string                 `json:"group_id"`
	Edition *string                `json:"edition"`
}
type Item struct {
	Key  string    `json:"key"`
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
	*ReleaseItem
	Report json.RawMessage        `json:"report,omitempty"`
	Claim  *governance.ClaimEntry `json:"claim,omitempty"`
	Artist any                    `json:"artist,omitempty"`
	Open   json.RawMessage        `json:"open"`
	Done   json.RawMessage        `json:"done"`
}
type pagination struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}
type Page struct {
	Items      []Item     `json:"items"`
	Summary    summary    `json:"summary"`
	Pagination pagination `json:"pagination"`
}

// Reader 读取待处理列表。索引按修订号缓存，在内存里过滤、分页和计数；一页的项再按键现查，已处理的立即消失。
type Reader struct {
	db         *sql.DB
	governance *governance.Store
	rule       int16
	lifecycle  context.Context
	limit      int
	// gap 是两次重建索引的最小间隔。
	gap time.Duration

	mu sync.Mutex
	// cache 里的索引按 switches 这组来源开关算出，开关一变就换一份新缓存。
	cache    *revisioncache.Cache[*index]
	switches string
}

// NewReader 返回读取 db 的 Reader。store 是读取同一连接池的治理 Store，认领项取自它的待认领集合；rule 是当前识别规则版本。
func NewReader(db *sql.DB, store *governance.Store, rule int16) *Reader {
	return &Reader{db: db, governance: store, rule: rule, lifecycle: context.Background(), limit: indexLimit, gap: indexRefreshGap}
}

func newCache(gap time.Duration) *revisioncache.Cache[*index] {
	return &revisioncache.Cache[*index]{Wait: indexRefreshWait, Gap: gap, RebuildFailed: func(err error) {
		slog.Warn("待处理索引重建失败，继续使用旧索引", "event", "inbox_index_rebuild_failed", "module", "inbox", "error", err)
	}}
}

// cacheFor 返回来源开关为 switches 时的缓存。
func (r *Reader) cacheFor(switches string) *revisioncache.Cache[*index] {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cache == nil || r.switches != switches {
		r.cache, r.switches = newCache(r.gap), switches
	}
	return r.cache
}

// WithLifecycle 让索引的后台重建随应用停机取消，在开始读取之前调用。
func (r *Reader) WithLifecycle(ctx context.Context) *Reader {
	r.lifecycle = ctx
	return r
}

// WithRefreshGap 设置两次重建索引的最小间隔，在开始读取之前调用。
func (r *Reader) WithRefreshGap(gap time.Duration) *Reader {
	r.gap = gap
	return r
}

// List 返回一页。可能等待后台重建，调用方不能占着数据库连接。
func (r *Reader) List(ctx context.Context, view, category string, page, size int) (Page, error) {
	var latest int64
	var switches string
	if err := r.db.QueryRowContext(ctx, stateSQL).Scan(&latest, &switches); err != nil {
		return Page{}, err
	}
	index, _, err := r.cacheFor(switches).Get(ctx, r.lifecycle, latest, r.build)
	if err != nil {
		return Page{}, err
	}
	var claims governance.ClaimSet
	if !index.overflow {
		if claims, err = r.governance.ClaimSet(ctx); err != nil {
			return Page{}, err
		}
	}
	return catalog.ReadWithLocalJITOff(ctx, r.db, func(tx *sql.Tx) (Page, error) {
		var keys []string
		var counts summary
		if index.overflow {
			if keys, counts, err = r.currentPage(ctx, tx, view, category, page, size); err != nil {
				return Page{}, err
			}
		} else {
			keys, counts = index.page(claims, view, category, page, size)
		}
		items, err := r.loadItems(ctx, tx, view, category, keys)
		if err != nil {
			return Page{}, err
		}
		filter := category
		if filter == "" {
			filter = "all"
		}
		return Page{Items: items, Summary: counts, Pagination: pagination{Page: page, PageSize: size, Total: counts[view][filter]}}, nil
	})
}

// loadItems 按键现查各项，沿用 keys 的次序。不再属于 view 与 category 的项去掉，不往后补。
func (r *Reader) loadItems(ctx context.Context, tx *sql.Tx, view, category string, keys []string) ([]Item, error) {
	ids := map[string][]string{}
	for _, key := range keys {
		kind, id, _ := strings.Cut(key, ":")
		ids[kind] = append(ids[kind], id)
	}
	found := make(map[string]Item, len(keys))
	if err := r.loadReleases(ctx, tx, view, category, ids["release"], found); err != nil {
		return nil, err
	}
	if err := loadReports(ctx, tx, ids["report"], found); err != nil {
		return nil, err
	}
	claims, err := governance.NewStore(tx).ReadInboxClaims(ctx, ids["claim"])
	if err != nil {
		return nil, err
	}
	for id, claim := range claims {
		item := Item{Claim: claim.Entry}
		if err := json.Unmarshal(claim.At, &item.At); err != nil {
			return nil, err
		}
		found["claim:"+id] = item
	}
	artists, err := governance.ReadInboxArtists(ctx, tx, view == "done", ids["artist"])
	if err != nil {
		return nil, err
	}
	for id, artist := range artists {
		item := Item{Artist: artist.Item}
		if err := json.Unmarshal(artist.At, &item.At); err != nil {
			return nil, err
		}
		if view == "done" {
			if item.Done, err = json.Marshal([]ignoredDetail{{At: artist.At, By: artist.HandledBy, Count: 1, Category: "ignored"}}); err != nil {
				return nil, err
			}
		}
		found["artist:"+id] = item
	}
	items := make([]Item, 0, len(keys))
	for _, key := range keys {
		if item, ok := found[key]; ok {
			item.Key = key
			item.Kind, _, _ = strings.Cut(key, ":")
			items = append(items, item)
		}
	}
	return items, nil
}

// ignoredDetail 是已忽略候选的处理情况，字段次序与发行的 done 一致。
type ignoredDetail struct {
	At       json.RawMessage `json:"at"`
	By       json.RawMessage `json:"by"`
	Count    int             `json:"count"`
	Category string          `json:"category"`
}

func (r *Reader) loadReleases(ctx context.Context, tx *sql.Tx, view, category string, ids []string, found map[string]Item) error {
	if len(ids) == 0 {
		return nil
	}
	query := openReleasesSQL
	if view == "done" {
		query = doneReleasesSQL
	}
	rows, err := tx.QueryContext(ctx, query, r.rule, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	current := map[string]Item{}
	for rows.Next() {
		var id, names string
		var at, detail []byte
		if err := rows.Scan(&id, &at, &names, &detail); err != nil {
			return err
		}
		if category != "" && !slices.Contains(strings.Split(names, ","), category) {
			continue
		}
		item := Item{Open: detail}
		if view == "done" {
			item.Open, item.Done = nil, detail
		}
		if err := json.Unmarshal(at, &item.At); err != nil {
			return err
		}
		current[id] = item
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	summaries, err := catalog.NewStore(tx).LoadMetadataReleaseSummaries(ctx, slices.Collect(maps.Keys(current)))
	if err != nil {
		return err
	}
	for id, item := range current {
		release, ok := summaries[id]
		if !ok {
			return errors.New("missing inbox release")
		}
		item.ReleaseItem = &ReleaseItem{release.ReleaseSummary, release.GroupID, release.Edition}
		found["release:"+id] = item
	}
	return nil
}

func loadReports(ctx context.Context, tx *sql.Tx, ids []string, found map[string]Item) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, reportsSQL, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at, report []byte
		if err := rows.Scan(&id, &at, &report); err != nil {
			return err
		}
		item := Item{Report: report}
		if err := json.Unmarshal(at, &item.At); err != nil {
			return err
		}
		found["report:"+id] = item
	}
	return rows.Err()
}
