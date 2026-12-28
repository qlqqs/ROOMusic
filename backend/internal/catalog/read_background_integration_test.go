package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
)

func TestPostgreSQLSearch3EmptyPagePlan(t *testing.T) {
	f := newPlacementFixture(t)
	rep, alt := f.release("代表"), f.release("其他版本")
	f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, rep.groupID, alt.releaseID)
	f.exec(`UPDATE release_groups SET default_release_id=$1 WHERE id=$2`, rep.releaseID, rep.groupID)
	for i := 0; i < 65; i++ {
		f.track(rep, fmt.Sprintf("曲目 %03d", i), "present", 180)
	}
	f.track(rep, "缺失", "missing", 180)
	f.track(alt, "非代表", "present", 180)
	publishSearchFixture(t, f)
	late := []string{f.track(rep, "晚到 1", "present", 180), f.track(rep, "晚到 2", "present", 180)}
	testsupport.RefreshFieldLayers(t, f.database, rep.releaseID)
	slices.Sort(late)

	ctx := t.Context()
	// 改前同步入口按有效标题排序；本任务允许改变顺序，但翻页集合必须相同。
	want, err := f.store.artistIDs(ctx, "WITH "+browseReleases+`
 SELECT t.id::text FROM representatives r JOIN media m ON m.release_id=r.id
 JOIN track_effective t ON t.medium_id=m.id WHERE t.source_status='present'
 ORDER BY lower(t.title) COLLATE "C",t.id`)
	if err != nil || len(want) != 67 {
		t.Fatalf("旧查询返回 %d 首，期望 67 首，错误 %v", len(want), err)
	}
	const size = 4
	var got []string
	for offset := 0; offset <= len(want)+size; offset += size {
		result, err := f.store.BrowseSearch(ctx, BrowseSearchParams{Songs: BrowsePage{Limit: size, Offset: offset}})
		if err != nil {
			t.Fatalf("偏移 %d：%v", offset, err)
		}
		if n := min(size, max(0, len(want)-offset)); len(result.Songs) != n {
			t.Fatalf("偏移 %d 得到 %d 首，期望 %d 首", offset, len(result.Songs), n)
		}
		for _, item := range result.Songs {
			got = append(got, item.TrackID)
		}
	}
	if !slices.Equal(got[65:], late) {
		t.Errorf("跨段页未按 ID 补入未投影曲目：%v，期望 %v", got[65:], late)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatal("逐页合并后的曲目与旧查询的集合不同")
	}

	// 首页负责建缓存和全库顺序；之后每一页，不论多深，选曲都只核对一次目录修订号，不再对全库重算。
	capture := &explainCapture{Queryer: f.database}
	store := NewStore(capture)
	selectPage := func(offset int) ([]string, []explainedRead) {
		t.Helper()
		capture.reads = nil
		ids, err := store.syncSongIDs(ctx, BrowsePage{Limit: size, Offset: offset})
		if err != nil {
			t.Fatalf("偏移 %d 选曲：%v", offset, err)
		}
		return ids, capture.reads
	}
	_, reads := selectPage(0)
	orders := 0
	for _, read := range reads {
		if strings.Contains(read.query, "catalog_projection_subject_state") {
			orders++
		}
	}
	if orders != 2 {
		t.Fatalf("首页执行了 %d 条全库顺序查询，期望有投影、没有投影各一条", orders)
	}
	var ids []string
	for _, offset := range []int{0, 4, 32, 64, len(want), 10 * len(want)} {
		page, reads := selectPage(offset)
		if n := min(size, max(0, len(want)-offset)); len(page) != n {
			t.Errorf("偏移 %d 选出 %d 首，期望 %d 首", offset, len(page), n)
		}
		if len(reads) != 1 || !strings.Contains(reads[0].query, "FROM catalog_read_versions") {
			t.Errorf("偏移 %d 的选曲执行了 %d 条语句，期望只核对修订号：%+v", offset, len(reads), reads)
		}
		if offset == 64 {
			ids = page
		}
	}
	if len(ids) != 3 || !slices.Equal(ids[1:], late) {
		t.Fatalf("跨段页选曲 %v", ids)
	}

	// 显示字段只为页内曲目读取。
	capture.reads = nil
	if _, err := store.browseTracks(ctx, ids); err != nil {
		t.Fatal(err)
	}
	display := 0
	for _, read := range capture.reads {
		for _, arg := range read.args {
			if batch, ok := arg.([]string); ok {
				display++
				if len(batch) > len(ids) {
					t.Fatalf("显示字段读取 %d 个 ID，页面仅有 %d 首", len(batch), len(ids))
				}
			}
		}
		plan := explainReadBackground(t, f, read)
		if plan.ActualRows > float64(len(ids)) {
			t.Errorf("显示字段计划返回了 %g 行，页面仅有 %d 首", plan.ActualRows, len(ids))
		}
		for _, node := range plan.Plans {
			if node.Subplan == "CTE selected_tracks" && node.ActualRows != float64(len(ids)) {
				t.Errorf("曲目摘要物化 %g 行，期望 %d 行", node.ActualRows, len(ids))
			}
		}
	}
	if display == 0 {
		t.Fatal("未捕获显示字段查询")
	}
}

type readBackgroundPlan struct {
	NodeType    string   `json:"Node Type"`
	ActualRows  float64  `json:"Actual Rows"`
	Subplan     string   `json:"Subplan Name"`
	ActualLoops float64  `json:"Actual Loops"`
	SortKey     []string `json:"Sort Key"`
	Plans       []readBackgroundPlan
}

func explainReadBackground(t *testing.T, f *placementFixture, read explainedRead) readBackgroundPlan {
	t.Helper()
	var raw []byte
	if err := f.database.QueryRowContext(t.Context(),
		"EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, FORMAT JSON) "+read.query, read.args...).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var result []struct{ Plan readBackgroundPlan }
	if err := json.Unmarshal(raw, &result); err != nil || len(result) != 1 {
		t.Fatalf("解析执行计划：%v，%s", err, raw)
	}
	return result[0].Plan
}

type artistAlbumQueryTrace struct {
	reads []explainedRead
}

func (p *artistAlbumQueryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "LEFT JOIN counts c ON c.artist_id=selected.id") ||
		strings.Contains(q.SQL, "representatives AS") && strings.Contains(q.SQL, "artist_participation AS") {
		p.reads = append(p.reads, explainedRead{q.SQL, append([]any(nil), q.Args...)})
	}
	return ctx
}
func (*artistAlbumQueryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestPostgreSQLArtistAlbumOrderDetailsAndArtwork(t *testing.T) {
	f := newPlacementFixture(t)
	rep, alt, other := f.release("A 代表"), f.release("Z 署名版"), f.release("B 独立专辑")
	f.track(rep, "代表版曲目", "present", 180)
	f.track(alt, "客席版曲目", "present", 180)
	f.track(other, "独立曲目", "present", 180)
	unrelated := f.release("0 不相关")
	unrelatedTrack := f.track(unrelated, "不相关曲目", "present", 180)
	f.exec(`UPDATE tracks SET artist='Unrelated Artist' WHERE id=$1`, unrelatedTrack)
	f.exec(`UPDATE releases SET artist='Unrelated Artist',album_artist='Unrelated Artist' WHERE id=$1`, unrelated.releaseID)
	f.artwork(unrelated, "unrelated.jpg")
	f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, rep.groupID, alt.releaseID)
	f.exec(`UPDATE release_groups SET default_release_id=$1 WHERE id=$2`, rep.releaseID, rep.groupID)
	f.exec(`UPDATE releases SET artist='Album Guest',album_artist='Album Guest' WHERE id=ANY($1::uuid[])`, []string{alt.releaseID, other.releaseID})
	zero := f.track(other, "缺失曲目", "missing", 180)
	f.exec(`UPDATE tracks SET artist='Absent Artist' WHERE id=$1`, zero)
	f.artwork(rep, "representative.jpg")
	f.artwork(alt, "alternate.jpg")
	f.artwork(other, "other.jpg")
	publishArtistReadFixture(t, f)
	guest := findArtistReadFixture(t, f, "album guest")
	absent := findArtistReadFixture(t, f, "absent artist")
	ctx := t.Context()
	conn, err := f.database.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var cfg *pgx.ConnConfig
	if err := conn.Raw(func(raw any) error {
		cfg = raw.(*stdlib.Conn).Conn().Config()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	trace := &artistAlbumQueryTrace{}
	cfg.Tracer = trace
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	store := NewStore(db)

	legacy, err := f.store.artistIDs(ctx, selectedArtistsCTE()+`, album_counts AS (
 SELECT s.id,count(DISTINCT r.group_id) AS album_count FROM selected s
 JOIN artist_effective_credits e ON e.artist_id=s.id
 JOIN media m ON m.release_id=e.release_id OR m.id=(SELECT t.medium_id FROM tracks t WHERE t.id=e.track_id)
 JOIN releases r ON r.id=m.release_id WHERE EXISTS(SELECT 1 FROM tracks t WHERE t.medium_id=m.id
 AND t.source_status='present' AND (e.track_id IS NULL OR t.id=e.track_id)) GROUP BY s.id)
 SELECT id::text FROM selected
 ORDER BY COALESCE((SELECT album_count FROM album_counts c WHERE c.id=selected.id),0) DESC,sort_key COLLATE "C",id`, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.ListArtists(ctx, ArtistListParams{Sort: "album_count", Page: 1, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range list.Items {
		got = append(got, item.ID)
	}
	if !slices.Equal(got, legacy) || len(got) < 2 || got[0] != guest || list.Items[0].AlbumCount != 2 {
		t.Fatalf("专辑数排序 %v，旧口径 %v，摘要 %+v", got, legacy, list.Items)
	}
	summaries, err := f.store.LoadArtistSummaries(ctx, []string{absent})
	if item := summaries[absent]; err != nil || item.ID != absent || item.AlbumCount != 0 || item.Available || slices.Contains(got, absent) {
		t.Fatalf("缺失曲目艺人的零专辑口径：%+v，%v", item, err)
	}

	legacyGroups, err := f.store.artistIDs(ctx, "WITH "+artistParticipationCTE+", "+browseReleases+`
 SELECT r.group_id::text FROM representatives r WHERE r.group_id IN (SELECT group_id FROM artist_participation WHERE present)
 ORDER BY catalog_list_sort_key(r.title) COLLATE "C",r.group_id`, []string{guest})
	if err != nil {
		t.Fatal(err)
	}
	want, err := f.store.LoadBrowseAlbums(ctx, legacyGroups)
	if err != nil || len(want) != 2 {
		t.Fatalf("旧艺人详情 %+v，错误 %v", want, err)
	}
	detail, err := store.BrowseArtistAlbums(ctx, guest)
	if err != nil || !reflect.DeepEqual(detail.Albums, want) {
		t.Fatalf("艺人专辑 %+v，期望 %+v，错误 %v", detail.Albums, want, err)
	}
	var oldArtwork string
	if err := f.database.QueryRowContext(ctx, "WITH "+artistParticipationCTE+", "+browseReleases+`
 SELECT release_artwork.storage_key FROM representatives releases `+releasesql.ReleaseSummaryArtworkJoin+`
 WHERE releases.group_id IN (SELECT group_id FROM artist_participation WHERE present)
 AND release_artwork.storage_key IS NOT NULL ORDER BY lower(releases.title) COLLATE "C",releases.group_id LIMIT 1`, []string{guest}).Scan(&oldArtwork); err != nil {
		t.Fatal(err)
	}
	if key, err := store.ArtistArtwork(ctx, guest); err != nil || key != oldArtwork || key != "representative.jpg" {
		t.Fatalf("艺人图片 %q，旧版 %q，错误 %v", key, oldArtwork, err)
	}
	if _, err := f.store.BrowseArtistAlbums(ctx, absent); !errors.Is(err, ErrArtistNotFound) {
		t.Errorf("缺失艺人的专辑详情：%v", err)
	}
	if _, err := f.store.ArtistArtwork(ctx, absent); !errors.Is(err, ErrArtistNotFound) {
		t.Errorf("缺失艺人的图片：%v", err)
	}
	if len(trace.reads) != 3 {
		t.Fatalf("捕获了 %d 条排序、详情和图片 SQL，期望 3 条", len(trace.reads))
	}
	var checkPlan func(readBackgroundPlan, bool)
	checkPlan = func(node readBackgroundPlan, albumCount bool) {
		if albumCount && node.NodeType == "Aggregate" && node.ActualLoops > 1 && strings.HasPrefix(node.Subplan, "SubPlan") {
			t.Errorf("专辑计数包含逐艺人执行的聚合子计划：%+v", node)
		}
		if !albumCount && node.NodeType == "Unique" && len(node.Plans) == 1 {
			keys := node.Plans[0].SortKey
			if len(keys) > 0 && strings.HasSuffix(keys[0], ".group_id") && node.ActualRows > float64(len(legacyGroups)) {
				t.Errorf("代表发行去重处理了不相关组：%+v", node)
			}
		}
		for _, child := range node.Plans {
			checkPlan(child, albumCount)
		}
	}
	for i, read := range trace.reads {
		checkPlan(explainReadBackground(t, f, read), i == 0)
	}
}

func TestPostgreSQLRandomTracksNoReplacementMatchesLegacyCandidates(t *testing.T) {
	f := newPlacementFixture(t)
	rock, other, jazz := f.release("Rock 2001"), f.release("Rock 1995"), f.release("Jazz 2001")
	f.exec(`UPDATE releases SET genres=ARRAY['Rock'],year=2001 WHERE id=$1`, rock.releaseID)
	f.exec(`UPDATE releases SET genres=ARRAY['Rock'],year=1995 WHERE id=$1`, other.releaseID)
	f.exec(`UPDATE releases SET genres=ARRAY['Jazz'],year=2001 WHERE id=$1`, jazz.releaseID)
	for i := 0; i < 6; i++ {
		f.track(rock, fmt.Sprintf("Rock %d", i), "present", 180)
	}
	f.track(rock, "Missing", "missing", 180)
	f.track(other, "Outside year", "present", 180)
	f.track(jazz, "Outside genre", "present", 180)
	testsupport.RefreshFieldLayers(t, f.database)
	const seed = 31
	from, to := 2000, 2002
	ctx := t.Context()
	legacy, err := f.store.artistIDs(ctx, "WITH "+browseReleases+`
 SELECT t.id::text FROM representatives r JOIN media m ON m.release_id=r.id
 JOIN track_effective t ON t.medium_id=m.id AND t.source_status='present'
 WHERE ($1='' OR $1=ANY(r.genres)) AND ($2::int IS NULL OR r.year >= $2)
 AND ($3::int IS NULL OR r.year <= $3) ORDER BY hashtextextended(t.id::text,$4),t.id LIMIT $5`,
		"Rock", from, to, seed, 10)
	if err != nil || len(legacy) != 6 {
		t.Fatalf("旧随机候选为 %v，错误 %v", legacy, err)
	}
	params := RandomTrackParams{Limit: 10, Seed: seed, Genre: "Rock", FromYear: &from, ToYear: &to}
	all, err := f.store.RandomTracks(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, item := range all {
		ids = append(ids, item.TrackID)
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	slices.Sort(legacy)
	if !slices.Equal(sorted, legacy) {
		t.Fatalf("随机候选集合 %v，旧版 %v", sorted, legacy)
	}
	params.Limit = 3
	got, err := f.store.RandomTracks(ctx, params)
	if err != nil || !reflect.DeepEqual(got, all[:3]) {
		t.Fatalf("无放回抽样的固定种子前三首不符：%+v，错误 %v", got, err)
	}
}

func TestPostgreSQLLyricsMatchAcrossBatches(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("合成歌词")
	const count = 53
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 SELECT ('00000000-0000-4000-8000-' || lpad(i::text,12,'0'))::uuid,$1,i,'Same Title',
 CASE WHEN i<$3 THEN '早期候选' ELSE '精确艺人' END,1,$2,'synthetic-'||i||'.flac','present',NOW(),'physical'
 FROM generate_series(1,$3::int) i`, release.mediumID, f.rootID, count)
	publishSearchFixture(t, f)
	want := fmt.Sprintf("00000000-0000-4000-8000-%012d", count)
	// 改前按普通曲目搜索顺序逐页检查艺人和标题。
	first, err := f.store.Search(t.Context(), SearchParams{Query: "Same Title", Type: "tracks", Page: 1, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if items := first.Items.([]SearchTrackItem); len(items) != 50 || slices.ContainsFunc(items, func(item SearchTrackItem) bool {
		return item.TrackID == want
	}) {
		t.Fatal("旧搜索顺序未将精确匹配送入第二批")
	}
	second, err := f.store.Search(t.Context(), SearchParams{Query: "Same Title", Type: "tracks", Page: 2, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	items := second.Items.([]SearchTrackItem)
	if len(items) != 3 || items[2].TrackID != want || items[2].lyricsMatchArtist != "精确艺人" {
		t.Fatalf("旧搜索的第二批结果 %+v", items)
	}
	got, err := f.store.MatchTrackForLyrics(t.Context(), "精确艺人", "Same Title")
	if err != nil || got.TrackID != want {
		t.Fatalf("第二批精确匹配 %s，期望 %s，错误 %v", got.TrackID, want, err)
	}
	if _, err := f.store.MatchTrackForLyrics(t.Context(), "其他艺人", "Same Title"); !errors.Is(err, ErrTrackNotFound) {
		t.Errorf("穷尽所有批次后返回 %v", err)
	}
}
