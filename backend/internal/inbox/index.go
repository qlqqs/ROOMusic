package inbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
)

const (
	indexRefreshWait = time.Second
	// 扫描期间修订号一直变，每次重建都要算出全部待处理与已处理的对象。新出现的项与计数最多晚这么久（重建较慢时为耗时的两倍）。
	indexRefreshGap = 30 * time.Second
	// 超过这么多项时不缓存，每次现算。
	indexLimit = 200_000
)

// revisionSQL 是索引的修订号。来源开关不在这四个域里，见 stateSQL。
const revisionSQL = `SELECT catalog+indexes+merge_inputs+inbox FROM catalog_read_versions WHERE id`

// stateSQL 取修订号与各来源的开关。开关决定查询失败的来源算不算待处理，改动开关不推进修订号。
const stateSQL = `SELECT (` + revisionSQL + `),
 (SELECT coalesce(string_agg(source||'='||enabled,',' ORDER BY source),'') FROM curation_source_settings)`

// index 是全库待处理与已处理对象的有序索引，不含认领项。它可能落后，用到的项要按键复核；由缓存共享，只读。
type index struct {
	views map[string][]entry
	// counts 是各视图每个类别的项数，all 是全部。
	counts summary
	// overflow 表示项数超过上限，没有缓存。
	overflow bool
}

// entry 只存排序与过滤要用的部分。种类在键的开头，at 是微秒，categories 的各位对应 categories[view] 的次序。
type entry struct {
	key        string
	at         int64
	categories uint16
}

type summary map[string]map[string]int

func newSummary() summary {
	counts := summary{}
	for view, names := range categories {
		counts[view] = map[string]int{"all": 0}
		for _, name := range names {
			counts[view][name] = 0
		}
	}
	return counts
}

func (r *Reader) build(ctx context.Context) (*index, int64, error) {
	var revision int64
	result, err := catalog.ReadWithLocalJITOff(ctx, r.db, func(tx *sql.Tx) (*index, error) {
		if err := tx.QueryRowContext(ctx, revisionSQL).Scan(&revision); err != nil {
			return nil, err
		}
		rows, err := tx.QueryContext(ctx, indexSQL, r.rule, r.limit+1)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		result := &index{views: map[string][]entry{}, counts: newSummary()}
		count := 0
		for rows.Next() {
			var view, names string
			var item entry
			var at time.Time
			if err := rows.Scan(&view, &item.key, &at, &names); err != nil {
				return nil, err
			}
			if count++; count > r.limit {
				return &index{overflow: true}, nil
			}
			item.at = at.UnixMicro()
			for name := range strings.SplitSeq(names, ",") {
				item.categories |= categoryBit(view, name)
				result.counts[view][name]++
			}
			result.counts[view]["all"]++
			result.views[view] = append(result.views[view], item)
		}
		return result, rows.Err()
	})
	return result, revision, err
}

func categoryBit(view, category string) uint16 {
	return 1 << slices.Index(categories[view], category)
}

// page 取一页的键与两个视图的计数。认领项按同样的次序并入。
func (x *index) page(claims governance.ClaimSet, view, category string, page, size int) ([]string, summary) {
	counts := summary{}
	for name, values := range x.counts {
		counts[name] = maps.Clone(values)
	}
	counts["open"]["claim"] += len(claims)
	counts["open"]["all"] += len(claims)

	if view != "open" || category != "" && category != "claim" {
		claims = nil
	}
	var wanted uint16
	if category != "" {
		wanted = categoryBit(view, category)
	}
	items := x.views[view]
	keys := make([]string, 0, size)
	for skip, i, j := (page-1)*size, 0, 0; len(keys) < size; skip-- {
		for i < len(items) && items[i].categories&wanted != wanted {
			i++
		}
		var key string
		if j < len(claims) && (i == len(items) || claimBefore(claims, j, items[i])) {
			id, _ := claims.Entry(j)
			key = claimPrefix + id
			j++
		} else if i < len(items) {
			key = items[i].key
			i++
		} else {
			break
		}
		if skip <= 0 {
			keys = append(keys, key)
		}
	}
	return keys, counts
}

const claimPrefix = "claim:"

func claimBefore(claims governance.ClaimSet, j int, item entry) bool {
	id, lastSeen := claims.Entry(j)
	at := lastSeen.UnixMicro()
	return at > item.at || at == item.at && claimPrefix+id < item.key
}

// currentPage 不经缓存，在 tx 里现算一页的键与两个视图的计数。
func (r *Reader) currentPage(ctx context.Context, tx *sql.Tx, view, category string, page, size int) ([]string, summary, error) {
	var rawKeys, rawCounts []byte
	if err := tx.QueryRowContext(ctx, currentPageSQL, r.rule, view, category, size, (page-1)*size).Scan(&rawKeys, &rawCounts); err != nil {
		return nil, nil, err
	}
	var keys []string
	if err := json.Unmarshal(rawKeys, &keys); err != nil {
		return nil, nil, err
	}
	var found summary
	if err := json.Unmarshal(rawCounts, &found); err != nil {
		return nil, nil, err
	}
	// 查询只返回有项的类别，其余保留 0。
	counts := newSummary()
	for view, values := range counts {
		maps.Copy(values, found[view])
	}
	return keys, counts, nil
}
