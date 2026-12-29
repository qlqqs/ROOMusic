package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

// 改前的写法原样留作参照：歌曲从全部在场曲目出发，逐行判断曲目或所属发行有没有命中。
const (
	referenceTrackHits = `(EXISTS (SELECT 1 FROM hit_subjects h WHERE h.track_id=t.id)
 OR EXISTS (SELECT 1 FROM hit_subjects h WHERE h.release_id=m.release_id))`
	referenceTracks = ` FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present' AND ` + referenceTrackHits
)

// 只在命中集合里展开艺人别名，排序仍用曲目本身的署名。
func referenceHitSubjects(plan searchPlan) string {
	return plan.withArtistAliases("WITH " + plan.hits + `, hit_subjects AS MATERIALIZED (
 SELECT release_id,track_id FROM hits)`)
}

// referenceTrackSearch 返回改前写法下某种排序的全部命中曲目；seed 不为空时按随机播放的次序。
func referenceTrackSearch(ctx context.Context, s *Store, plan searchPlan, sort string, seed *string) ([]string, error) {
	prefix, args := referenceHitSubjects(plan), slices.Clone(plan.args)
	var query string
	switch {
	case seed != nil:
		args = append(args, *seed)
		query = prefix + ` SELECT t.id::text` + referenceTracks + ` ORDER BY ` + randomTrackOrder(len(args))
	case sort == LibraryTrackSortAddedAtDesc:
		query = prefix + ` SELECT u.id::text FROM (
 (SELECT t.id,t.source_created_at AS added,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track` + referenceTracks + ` AND t.source_created_at IS NOT NULL)
 UNION ALL
 (SELECT t.id,r.created_at,m.release_id,m.position,COALESCE(t.sort_position,t.position)
  FROM releases r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id WHERE t.source_status='present' AND t.source_created_at IS NULL AND ` + referenceTrackHits + `)
) u ORDER BY u.added DESC,u.release_id,u.medium,u.track,u.id`
	case sort == LibraryTrackSortArtist:
		query = prefix + ` SELECT u.id::text FROM (
 (SELECT t.id,a.normalized_value COLLATE "C" AS artist,` + releaseTitleOrder + ` AS album,m.release_id,m.position AS medium,COALESCE(t.sort_position,t.position) AS track
  FROM catalog_search_values a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + `
  WHERE a.field='track_artist' AND a.position=1 AND t.source_status='present' AND ` + referenceTrackHits + `)
 UNION ALL
 (SELECT t.id,(SELECT lower(et.artist) FROM track_effective et WHERE et.id=t.id) COLLATE "C",` + releaseTitleOrder + `,m.release_id,m.position,COALESCE(t.sort_position,t.position)
  FROM tracks t JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + `
  WHERE t.source_status='present' AND NOT EXISTS(SELECT FROM catalog_search_values a WHERE a.track_id=t.id AND a.field='track_artist' AND a.position=1) AND ` + referenceTrackHits + `)
) u ORDER BY u.artist,u.album,u.release_id,u.medium,u.track,u.id`
	default:
		// 标题排序是命中等级在前、标题在后；规范化搜索的分层取页必须与一次排完全部命中相同。
		query = plan.withArtistAliases("WITH " + plan.hits + ", " + plan.entityHitsSQL() + `, ranked AS (
 SELECT entity_id,min(match_rank) AS match_rank FROM entity_hits GROUP BY entity_id
 ) SELECT t.id::text FROM ranked h JOIN track_effective t ON t.id=h.entity_id
 LEFT JOIN catalog_projection_subject_state s ON s.subject_kind='track' AND s.subject_id=t.id
 ORDER BY h.match_rank,COALESCE(s.search_title,` + map[bool]string{true: `''`, false: `lower(t.title)`}[plan.mode == "normalized"] + `) COLLATE "C",t.id`)
	}
	return s.artistIDs(ctx, query, args...)
}

// referenceGroupsByAddedAt 是改前专辑页“筛选词加按加入时间排序”的写法：对全部可见组算窗口函数，再逐组匹配、排序。
func referenceGroupsByAddedAt(ctx context.Context, s *Store, plan searchPlan, attention bool) ([]ReleaseGroupSummary, error) {
	query := "WITH " + releaseGroupRankedCTE(false) + " SELECT " + releaseGroupSummaryProjection +
		" FROM ranked JOIN " + releasesql.ReleaseSource + " ON releases.id=ranked.id" + releasesql.ReleaseSummaryArtworkJoin +
		" WHERE ranked.member_rank=1 AND " + plan.normalizedEntityMatchSQL("ranked.group_id", "", plan.matchPredicate)
	if attention {
		query += " AND " + releaseGroupAttentionExpression + ">0"
	}
	rows, err := s.database.QueryContext(ctx, plan.withArtistAliases(query+" ORDER BY "+releaseGroupOrder(ReleaseGroupSortAddedAtDesc)), plan.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ReleaseGroupSummary{}
	for rows.Next() {
		item, err := scanReleaseGroupSummary(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// setProbeLimit 临时改小选路用的原始命中阈值，用少量数据走到密集路径；探测本身仍最多读 rawHitProbeLimit+1 条。
func setProbeLimit(t *testing.T, limit int) {
	previous := rawHitProbeLimitSQL
	rawHitProbeLimitSQL = strconv.Itoa(limit)
	t.Cleanup(func() { rawHitProbeLimitSQL = previous })
}

// searchParityFixture 是一座小曲库：同一加入时间并列、多成员组、不可见成员（含组内最早的一个）、多碟、
// 文件建立时间有无混合、两种艺人写法与六千多条重复命中。
type searchParityFixture struct {
	*placementFixture
	releases []placementRelease
}

func newSearchParityFixture(t *testing.T) *searchParityFixture {
	t.Helper()
	f := &searchParityFixture{placementFixture: newPlacementFixture(t)}
	for i := range 32 {
		title := fmt.Sprintf("合成专辑 %02d", i%29)
		switch i {
		case 5:
			title += " 发行独有"
		case 7:
			title = "重叠词"
		case 20:
			title = "密词 专辑"
		}
		r := f.release(title)
		f.releases = append(f.releases, r)
		f.exec(`UPDATE releases SET created_at=TIMESTAMPTZ '2026-01-01'+$2::int*INTERVAL '1 day' WHERE id=$1::uuid`, r.releaseID, i%6)
		for j := range 5 {
			name := fmt.Sprintf("曲目 %d", (i*3+j)%11)
			switch {
			case j == 1 && i < 3:
				name = "稀疏曲"
			case j == 2 && (i == 7 || i == 8):
				name = "重叠词 现场"
			}
			id := f.track(r, name, "present", 180)
			f.exec(`UPDATE tracks SET artist=$2,sort_position=NULLIF($3::int,0),source_created_at=CASE WHEN $4 THEN TIMESTAMPTZ '2026-01-01'+$5::int*INTERVAL '1 day' END WHERE id=$1::uuid`,
				id, []string{"合成艺人", "Zulu", "alpha", "Beta"}[(i+j)%4], []int{0, 3, 2}[j%3], j%3 == 0, i%4)
			if i == 11 && j < 2 {
				f.exec(`UPDATE tracks SET artist='周杰倫' WHERE id=$1::uuid`, id)
			}
			if i == 12 && j == 0 {
				f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1::uuid,'composer','周杰伦',1)`, id)
			}
			if i >= 21 && i < 23 && j == 0 {
				f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1::uuid,'composer',$2,1)`, id, []string{"密词", "密词 后缀"}[i-21])
			}
		}
		f.track(r, "稀疏曲 重叠词 缺失", "missing", 180)
		if i == 3 {
			second := placementRelease{releaseID: r.releaseID, mediumID: "c0000000-0000-4000-8000-000000000001"}
			f.exec(`INSERT INTO media(id,release_id,position,title) VALUES($1::uuid,$2::uuid,2,'Medium')`, second.mediumID, r.releaseID)
			f.track(second, "第二碟", "present", 180)
		}
	}
	f.exec(`UPDATE releases SET artist='周杰伦',album_artist='周杰伦' WHERE id=$1::uuid`, f.releases[10].releaseID)
	// 组 1：成员都可见，最早的不是代表；组 5、7、21：最早的成员不可见，不能决定加入时间，自己的命中也不算。
	f.exec(`UPDATE releases SET group_id=$1::uuid WHERE id=$2::uuid`, f.releases[1].groupID, f.releases[6].releaseID)
	f.exec(`UPDATE releases SET group_id=$1::uuid WHERE id=$2::uuid`, f.releases[1].groupID, f.releases[8].releaseID)
	for _, i := range []int{5, 7, 21} {
		hidden := f.release("合成专辑 不可见")
		f.track(hidden, "稀疏曲", "missing", 180)
		f.exec(`UPDATE releases SET group_id=$1::uuid,created_at='2020-01-01' WHERE id=$2::uuid`, f.releases[i].groupID, hidden.releaseID)
	}
	f.track(f.release("合成专辑 全缺"), "稀疏曲", "missing", 180)
	// 一半的发行没有待关注问题。
	var complete []string
	for i, r := range f.releases {
		if i%2 == 0 {
			complete = append(complete, r.releaseID)
		}
	}
	testsupport.CompleteAttentionFixture(t, f.database, complete...)
	return f
}

// dropArtistProjections 去掉几首由发行字段命中的曲目的首位艺人投影：排序要退回有效艺人文本，不能把它们漏掉。
func (f *searchParityFixture) dropArtistProjections() {
	f.t.Helper()
	var releases []string
	for _, i := range []int{5, 7, 10} {
		releases = append(releases, f.releases[i].releaseID)
	}
	f.exec(`DELETE FROM catalog_search_values v USING tracks t JOIN media m ON m.id=t.medium_id
 WHERE v.track_id=t.id AND v.field='track_artist' AND m.release_id=ANY($1::uuid[]) AND t.sort_position IS NOT NULL`, releases)
}

// 歌曲页计数、三种排序、播放全部与随机播放，以及专辑页“筛选词加按加入时间排序”，在旧搜索、规范化搜索、
// 带别名的规范化搜索下都与改前写法逐项一致；规范化搜索把阈值定在恰好等于和刚好低于命中数，两条路径各走一遍。
func TestPostgreSQLFilteredListsMatchReference(t *testing.T) {
	f := newSearchParityFixture(t)
	testsupport.RefreshFieldLayers(t, f.database)
	words := []struct {
		query  string
		tracks int
	}{
		{"稀疏曲", 3}, {"发行独有", 5}, {"重叠词", 6}, {"合成", 150}, {"周杰伦", 5}, {"Jay Chou", 0}, {"密词", 5}, {"不存在的词", 0},
	}
	for _, mode := range []string{"legacy", "normalized", "aliases"} {
		switch mode {
		case "normalized":
			publishSearchFixture(t, f.placementFixture)
		case "aliases":
			publishArtistReadFixture(t, f.placementFixture)
		}
		if mode != "legacy" {
			// “密词”在完全相同与开头相同两层各有 4,200 条命中，合计介于新旧阈值之间。
			for _, i := range []int{21, 22} {
				id, err := f.store.artistIDs(t.Context(), `SELECT track_id::text FROM track_credits c JOIN tracks t ON t.id=c.track_id WHERE t.medium_id=$1::uuid`, f.releases[i].mediumID)
				if err != nil || len(id) != 1 {
					t.Fatalf("密词署名：%v %v", id, err)
				}
				repeatCreditHits(f.placementFixture, id[0], 4200)
			}
			f.dropArtistProjections()
		}
		postgrestest.AnalyzeSchema(t, t.Context(), f.database)
		t.Run(mode, func(t *testing.T) {
			for _, word := range words {
				if mode == "aliases" && !slices.Contains([]string{"合成", "周杰伦", "Jay Chou"}, word.query) {
					continue // 没有艺人名字命中的词与 normalized 阶段是同一条语句
				}
				t.Run(word.query, func(t *testing.T) { f.requireParity(t, mode, word.query, word.tracks) })
			}
			if mode != "aliases" {
				t.Run("从命中出发", f.requireHitDrivenPlans)
			}
			if mode == "normalized" {
				t.Run("密集路凑满就停", f.requireDenseEarlyStop)
				t.Run("新旧阈值之间", f.requireRaisedLimitParity)
			}
		})
	}
}

func (f *searchParityFixture) plan(t *testing.T, kind, query string) searchPlan {
	t.Helper()
	plan, err := searchSnapshot(t.Context(), f.store, func(snapshot *Store, state CatalogState, generation int64) (searchPlan, error) {
		plan := newSearchPlan(query, kind, state.SearchMode, generation)
		plan.artistAliases = state.ArtistsState == "ready"
		return snapshot.prepareSearchPlan(t.Context(), plan)
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func (f *searchParityFixture) requireParity(t *testing.T, mode, query string, atLeast int) {
	ctx := t.Context()
	plan := f.plan(t, "tracks", query)
	if (plan.mode == "normalized") != (mode != "legacy") || (query == "Jay Chou" && plan.artistAliases != (mode == "aliases")) {
		t.Fatalf("搜索模式 %s 与夹具阶段 %s 不符，别名 %v", plan.mode, mode, plan.artistAliases)
	}
	if mode == "aliases" && query == "Jay Chou" {
		atLeast = 6
	}
	seed := "b0000000-0000-4000-8000-000000000001"
	want := map[string][]string{}
	for _, sort := range []string{LibraryTrackSortTitle, LibraryTrackSortAddedAtDesc, LibraryTrackSortArtist, "random"} {
		var random *string
		if sort == "random" {
			random = &seed
		}
		ids, err := referenceTrackSearch(ctx, f.store, plan, sort, random)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) < atLeast || (atLeast == 0 && len(ids) != 0) {
			t.Fatalf("参照的 %s 排序只有 %d 首，期望至少 %d 首", sort, len(ids), atLeast)
		}
		want[sort] = ids
	}
	total := int64(len(want["random"]))
	groups := map[bool][]ReleaseGroupSummary{}
	limits := []int{rawHitProbeLimit}
	if mode != "legacy" {
		for _, attention := range []bool{false, true} {
			items, err := referenceGroupsByAddedAt(ctx, f.store, f.plan(t, "albums", query), attention)
			if err != nil {
				t.Fatal(err)
			}
			groups[attention] = items
			groupIDs := make([]string, len(items))
			for i, item := range items {
				groupIDs[i] = item.ID
			}
			// 标签写回按筛选词圈定的发行与专辑页命中的组是同一批。
			members, err := f.store.artistIDs(ctx, `SELECT releases.id::text FROM releases WHERE releases.group_id=ANY($1::uuid[]) AND `+releasesql.ReleaseVisiblePredicate+` ORDER BY 1`, groupIDs)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := f.store.WritebackReleaseIDs(ctx, ListParams{Search: query, AttentionRequired: attention}); err != nil || !slices.Equal(got, members) {
				t.Errorf("写回范围 attention=%v：\n得到 %v\n期望 %v，错误 %v", attention, got, members, err)
			}
		}
		if total > 0 && (len(groups[false]) == 0 || len(groups[true]) > len(groups[false])) {
			t.Fatalf("参照的专辑有 %d 组，待关注 %d 组", len(groups[false]), len(groups[true]))
		}
		var raw int
		if err := f.database.QueryRowContext(ctx, plan.withArtistAliases("WITH probe AS ("+rawHitProbeSQL(plan.matchPredicate)+") SELECT n FROM probe"), plan.args...).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		// 恰好等于命中数仍走稀疏路，少一条就改走密集路。
		if raw > 0 {
			limits = []int{raw, raw - 1}
		}
	}
	for _, limit := range limits {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			setProbeLimit(t, limit)
			for _, bounded := range []bool{false, true} {
				if got, err := f.store.countSearch(ctx, plan, bounded); err != nil || got != total {
					t.Errorf("曲目计数 bounded=%v 为 %d，改前 %d，错误 %v", bounded, got, total, err)
				}
			}
			for _, sort := range []string{LibraryTrackSortTitle, LibraryTrackSortAddedAtDesc, LibraryTrackSortArtist} {
				for _, page := range []LibraryTrackParams{{Page: 1, PageSize: 50}, {Page: 3, PageSize: 50}, {Page: 2, PageSize: 2}, {Page: int(total)/50 + 2, PageSize: 50}} {
					page.Query, page.Sort = query, sort
					got, err := f.store.ListLibraryTracks(ctx, page)
					if err != nil {
						t.Fatal(err)
					}
					pageIDs := pageOf(want[sort], BrowsePage{Limit: page.PageSize, Offset: (page.Page - 1) * page.PageSize})
					if ids := libraryTrackSummaryIDs(got.Items); !slices.Equal(ids, pageIDs) {
						t.Errorf("%s 第 %d 页（每页 %d）：\n得到 %v\n改前 %v", sort, page.Page, page.PageSize, ids, pageIDs)
					}
					if got.SearchPagination != ExactPagination(page.Page, page.PageSize, total) {
						t.Errorf("%s 第 %d 页分页 %+v，总数应为 %d", sort, page.Page, got.SearchPagination, total)
					}
				}
				f.requireQueue(t, LibraryQueueParams{Query: query, Sort: sort}, want[sort])
			}
			f.requireQueue(t, LibraryQueueParams{Query: query, Order: "random", Seed: &seed}, want["random"])
			if mode == "legacy" {
				return
			}
			for attention, items := range groups {
				for _, page := range [][2]int{{1, 50}, {1, 3}, {2, 3}, {len(items)/3 + 2, 3}} {
					got, err := f.store.ListReleaseGroups(ctx, ListParams{Search: query, Sort: ReleaseGroupSortAddedAtDesc, AttentionRequired: attention, Page: page[0], PageSize: page[1]})
					if err != nil {
						t.Fatal(err)
					}
					if got.SearchPagination != ExactPagination(page[0], page[1], int64(len(items))) {
						t.Errorf("专辑 attention=%v 分页 %+v，总数应为 %d", attention, got.SearchPagination, len(items))
					}
					start := min((page[0]-1)*page[1], len(items))
					requireSameJSON(t, fmt.Sprintf("专辑 attention=%v 第 %d 页（每页 %d）", attention, page[0], page[1]), got.Items, items[start:min(start+page[1], len(items))])
				}
			}
		})
	}
}

func (f *searchParityFixture) requireQueue(t *testing.T, params LibraryQueueParams, want []string) {
	t.Helper()
	queue, err := f.store.LoadLibraryQueue(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	if ids := libraryTrackSummaryIDs(queue.Items); !slices.Equal(ids, want) || queue.Total != int64(len(want)) || queue.Truncated {
		t.Errorf("播放全部 %s%s 总数 %d：\n得到 %v\n改前 %v", params.Order, params.Sort, queue.Total, ids, want)
	}
}

func requireSameJSON(t *testing.T, name string, got, want any) {
	t.Helper()
	left, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	right, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(left) != string(right) {
		t.Errorf("%s：\n得到 %s\n改前 %s", name, left, right)
	}
}

// 原始命中介于旧阈值 4,096 与新阈值之间的词换了执行路径，计数与分层取页结果不能变。
// 这几条语句改前改后只差阈值，把阈值换回 4,096 就是改前的写法。
func (f *searchParityFixture) requireRaisedLimitParity(t *testing.T) {
	previous := func(query string) string {
		return strings.NewReplacer(rawHitProbeLimitSQL, "4096", strconv.Itoa(rawHitProbeLimit+1), "4097").Replace(query)
	}
	for _, kind := range []string{"albums", "releases", "tracks"} {
		t.Run(kind, func(t *testing.T) {
			plan := f.plan(t, kind, "密词")
			var raw int
			if err := f.database.QueryRowContext(t.Context(), rawHitProbeSQL(plan.matchPredicate), plan.args...).Scan(&raw); err != nil || raw <= 8192 || raw > rawHitProbeLimit {
				t.Fatalf("原始命中 %d，应介于新旧阈值之间，错误 %v", raw, err)
			}
			rows := func(query string, args ...any) []string {
				t.Helper()
				got, err := f.store.artistIDs(t.Context(), `SELECT row_to_json(result)::text FROM (`+query+`) result`, append(slices.Clone(plan.args), args...)...)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			for _, attention := range []bool{false, true} {
				if attention && kind == "tracks" {
					continue // 曲目没有待关注筛选
				}
				count := plan.countSQL(true, attention)
				if got, want := rows(count), rows(previous(count)); !slices.Equal(got, want) || got[0] == `{"count":0}` {
					t.Errorf("计数 attention=%v 为 %v，改前 %v", attention, got, want)
				}
				page := plan.pageSQL(attention)
				seen := 0
				for _, window := range [][2]int{{51, 0}, {2, 0}, {2, 1}, {2, 2}, {51, 100}} {
					got, want := rows(page, window[0], window[1]), rows(previous(page), window[0], window[1])
					if !slices.Equal(got, want) {
						t.Errorf("attention=%v 取页 %v：\n得到 %v\n改前 %v", attention, window, got, want)
					}
					seen += len(got)
				}
				if seen == 0 {
					t.Errorf("attention=%v 没有取到任何命中", attention)
				}
			}
		})
	}
}

// planNode 是 EXPLAIN (ANALYZE, FORMAT JSON) 里用到的几项；行数是每次循环的平均值。
type planNode struct {
	Type     string     `json:"Node Type"`
	Relation string     `json:"Relation Name"`
	Index    string     `json:"Index Name"`
	CTE      string     `json:"CTE Name"`
	Parent   string     `json:"Parent Relationship"`
	Subplan  string     `json:"Subplan Name"`
	Rows     float64    `json:"Actual Rows"`
	Loops    float64    `json:"Actual Loops"`
	Filtered float64    `json:"Rows Removed by Filter"`
	Rechecks float64    `json:"Rows Removed by Index Recheck"`
	Plans    []planNode `json:"Plans"`
}

func (n planNode) walk(visit func(planNode)) {
	visit(n)
	for _, child := range n.Plans {
		child.walk(visit)
	}
}

// read 是扫描某张表（或物化集合）时读过的行数，包括被过滤掉的。
func (n planNode) read(name string) float64 {
	total := 0.0
	n.walk(func(node planNode) {
		if node.Relation == name || node.CTE == name {
			total += (node.Rows + node.Filtered + node.Rechecks) * node.Loops
		}
	})
	return total
}

// explainSearchReads 执行一次目录读取，返回其中符合条件的语句的实际执行计划。
// 小样本上顺序扫描总是更便宜，关掉它才看得出语句能不能只从命中出发。
func (f *searchParityFixture) explainSearchReads(t *testing.T, run func(*Store) error, match func(string) bool) []planNode {
	t.Helper()
	plans, err := readWithLocalJITOff(t.Context(), f.database, func(tx *sql.Tx) ([]planNode, error) {
		if _, err := tx.ExecContext(t.Context(), `SET LOCAL enable_seqscan=off`); err != nil {
			return nil, err
		}
		capture := &explainCapture{Queryer: tx}
		if err := run(NewStore(capture)); err != nil {
			return nil, err
		}
		var plans []planNode
		for _, read := range capture.reads {
			if !match(read.query) {
				continue
			}
			var raw []byte
			if err := tx.QueryRowContext(t.Context(), "EXPLAIN (ANALYZE, FORMAT JSON) "+read.query, read.args...).Scan(&raw); err != nil {
				return nil, err
			}
			var explained []struct{ Plan planNode }
			if err := json.Unmarshal(raw, &explained); err != nil {
				return nil, err
			}
			plans = append(plans, explained[0].Plan)
		}
		return plans, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) == 0 {
		t.Fatal("没有捕获到要核对的语句")
	}
	return plans
}

func (f *searchParityFixture) explainTrackPage(t *testing.T, params LibraryTrackParams, match func(string) bool) []planNode {
	t.Helper()
	return f.explainSearchReads(t, func(s *Store) error {
		state, generation, err := s.searchState(t.Context())
		if err != nil {
			return err
		}
		_, err = s.listLibraryTracks(t.Context(), params, nil, state, generation)
		return err
	}, match)
}

// 只命中几首歌的词，计数与取页只读命中的曲目，也不对每首曲目重扫命中集合。改前的写法要读完全部 170 多首曲目。
func (f *searchParityFixture) requireHitDrivenPlans(t *testing.T) {
	plan := f.plan(t, "tracks", "发行独有")
	reference := f.explainSearchReads(t, func(s *Store) error {
		_, err := referenceTrackSearch(t.Context(), s, plan, LibraryTrackSortAddedAtDesc, nil)
		return err
	}, func(string) bool { return true })
	if read := reference[0].read("tracks"); read < 150 {
		t.Fatalf("改前写法只读了 %.0f 行曲目，这个样本分不出新旧写法", read)
	}
	for _, sort := range []string{LibraryTrackSortAddedAtDesc, LibraryTrackSortArtist} {
		for _, exact := range []bool{false, true} {
			plans := f.explainTrackPage(t, LibraryTrackParams{Query: "发行独有", Sort: sort, Page: 1, PageSize: 50, exactTotal: exact},
				func(query string) bool { return strings.Contains(query, "matching_tracks") })
			if len(plans) != 2 {
				t.Fatalf("应有计数与取页两条语句从命中集合出发，实际 %d 条", len(plans))
			}
			for i, node := range plans {
				// 旧搜索要逐首比对标题，全部曲目各读一遍避免不了，只核对命中集合。
				if read := node.read("tracks"); plan.mode == "normalized" && read > 30 {
					t.Errorf("%s exact=%v 第 %d 条语句读了 %.0f 行曲目", sort, exact, i+1, read)
				}
				node.walk(func(node planNode) {
					if node.Parent == "SubPlan" && node.Subplan != "" && !strings.HasPrefix(node.Subplan, "CTE ") && (node.read("hit_subjects") > 0 || node.read("hits") > 0) {
						t.Errorf("%s exact=%v 第 %d 条语句对每行判断命中集合：%s", sort, exact, i+1, node.Subplan)
					}
				})
			}
		}
	}
}

// 密集路的两路各自只排出一页所需的行数就停，不把全部命中排完再截取。
func (f *searchParityFixture) requireDenseEarlyStop(t *testing.T) {
	setProbeLimit(t, 1)
	for _, sort := range []string{LibraryTrackSortAddedAtDesc, LibraryTrackSortArtist} {
		plans := f.explainTrackPage(t, LibraryTrackParams{Query: "合成", Sort: sort, Page: 1, PageSize: 3},
			func(query string) bool { return strings.HasSuffix(query, "LIMIT $14 OFFSET $15") })
		limits := []float64{}
		plans[0].walk(func(union planNode) {
			if union.Type != "Append" && union.Type != "Merge Append" {
				return
			}
			union.walk(func(node planNode) {
				if node.Type == "Limit" && node.Loops > 0 {
					limits = append(limits, node.Rows*node.Loops)
				}
			})
		})
		// 有投影与缺投影（或有无文件建立时间）各一路，每路最多取 3+1 行。
		if len(limits) != 2 || slices.Max(limits) != 4 {
			t.Errorf("%s 密集路各路截取的行数为 %v，应有两路且最多 4 行", sort, limits)
		}
	}
}
