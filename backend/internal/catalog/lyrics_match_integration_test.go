package catalog

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

// legacyMatchTrackForLyrics 是改前的写法，原样留作参照：求出包含匹配的全部命中，再逐批比对。
func legacyMatchTrackForLyrics(ctx context.Context, s *Store, artist, title string) (TrackSummary, error) {
	normalize := func(value string) string { return strings.ToLower(strings.Join(strings.Fields(value), " ")) }
	if textnorm.LoadEmbedded() == nil {
		normalize = textnorm.Text
	}
	artistKey, titleKey := normalize(artist), normalize(title)
	query := title
	if titleKey == "" {
		query = artist
	}
	return searchSnapshot(ctx, s, func(snapshot *Store, state CatalogState, generation int64) (TrackSummary, error) {
		plan := newSearchPlan(query, "tracks", state.SearchMode, generation)
		if plan.empty {
			return TrackSummary{}, ErrTrackNotFound
		}
		plan.artistAliases = state.ArtistsState == "ready"
		plan, err := snapshot.prepareSearchPlan(ctx, plan)
		if err != nil {
			return TrackSummary{}, err
		}
		// 在同一快照中只求一次命中集合；沿原搜索顺序分批读取安全摘要。
		querySQL := "WITH " + plan.hits + ", " + plan.entityHitsSQL() + `, matches AS (
 SELECT entity_id,min(match_rank) rank FROM entity_hits GROUP BY entity_id)
 SELECT m.entity_id::text FROM matches m `
		if plan.mode == "normalized" {
			querySQL += `LEFT JOIN catalog_projection_subject_state s ON s.subject_kind='track'
 AND s.subject_id=m.entity_id AND s.search_applied_generation=$7
 ORDER BY m.rank,coalesce(s.search_title,'') COLLATE "C",m.entity_id`
		} else {
			querySQL += `JOIN track_effective t ON t.id=m.entity_id ORDER BY lower(t.title),lower(t.artist),t.id`
		}
		ids, err := snapshot.artistIDs(ctx, plan.withArtistAliases(querySQL), plan.args...)
		if err != nil {
			return TrackSummary{}, err
		}
		for len(ids) > 0 {
			n := min(50, len(ids))
			summaries, err := snapshot.LoadTrackSummaries(ctx, ids[:n])
			if err != nil {
				return TrackSummary{}, err
			}
			for _, id := range ids[:n] {
				hit, ok := summaries[id]
				if !ok || !hit.Present {
					return TrackSummary{}, fmt.Errorf("%w: missing lyrics candidate", ErrQuery)
				}
				if (titleKey == "" || normalize(hit.Title) == titleKey) && (artistKey == "" || normalize(hit.lyricsMatchArtist) == artistKey) {
					return hit, nil
				}
			}
			ids = ids[n:]
		}
		return TrackSummary{}, ErrTrackNotFound
	})
}

type lyricsQuery struct{ artist, title string }

// lyricsMatchFixture 记录对照所用的 Store 与语句，tracks 按名字找到手工安排的曲目。
type lyricsMatchFixture struct {
	*placementFixture
	traced  *Store
	trace   *queryTrace
	tracks  map[string]string
	queries []lyricsQuery
}

const lyricsCandidateStatement = "matches AS ("

// match 用新写法取一首并与改前的写法比较，返回曲目、候选语句数与其中包含匹配的语句数。没有命中时曲目为空。
func (f *lyricsMatchFixture) match(q lyricsQuery) (id string, candidates, contains int) {
	f.t.Helper()
	want, wantErr := legacyMatchTrackForLyrics(f.t.Context(), f.store, q.artist, q.title)
	f.trace.reset()
	got, err := f.traced.MatchTrackForLyrics(f.t.Context(), q.artist, q.title)
	for _, e := range []error{wantErr, err} {
		if e != nil && !errors.Is(e, ErrTrackNotFound) {
			f.t.Fatalf("艺人 %q 标题 %q：%v", q.artist, q.title, e)
		}
	}
	if (wantErr == nil) != (err == nil) || !reflect.DeepEqual(got, want) {
		f.t.Errorf("艺人 %q 标题 %q：得到 %s %q（%v），改前 %s %q（%v）", q.artist, q.title, got.TrackID, got.Title, err, want.TrackID, want.Title, wantErr)
	}
	statements := f.trace.matching(lyricsCandidateStatement)
	for _, statement := range statements {
		// 前两层按 md5 索引定位，包含匹配没有这个条件。
		if !strings.Contains(statement, "md5(") {
			contains++
		}
	}
	return got.TrackID, len(statements), contains
}

func (f *lyricsMatchFixture) requireMode(want string) {
	f.t.Helper()
	state, err := f.store.LoadCatalogState(f.t.Context())
	if err != nil || state.SearchMode != want {
		f.t.Fatalf("搜索模式 %q，期望 %q，错误 %v", state.SearchMode, want, err)
	}
}

func newLyricsMatchFixture(t *testing.T) *lyricsMatchFixture {
	t.Helper()
	f := &lyricsMatchFixture{placementFixture: newPlacementFixture(t), tracks: map[string]string{}}
	add := func(name string, release placementRelease, title, artist string) {
		id := f.track(release, title, "present", 180)
		f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, id, artist)
		f.tracks[name] = id
	}
	// 常见歌名：同名 300 首，艺人各不相同，分在三张专辑里。
	for i := range 3 {
		f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 SELECT md5('lyrics-'||n)::uuid,$1,n,CASE WHEN n%3=0 THEN 'INTRO' ELSE 'Intro' END,'Band '||n,1,$2,'intro/'||n||'.flac','present',now(),'physical'
 FROM generate_series($3::int,$3::int+99) n`, f.release("合集").mediumID, f.rootID, i*100+1)
	}
	plain := f.release("普通专辑")
	add("别人的 Intro", plain, "Intro (Live)", "Band 7")
	add("撇号", plain, "Don't Stop", "甲")
	add("没有撇号", plain, "Dont Stop", "甲")
	add("同名第二首", plain, "Dont Stop", "乙")
	add("紧写", plain, "Tick-Tock", "甲")
	add("加号", plain, "A+B", "甲")
	// 专辑名恰好是查询的写法，只有包含匹配能从专辑名找到写法不同的曲目。
	story := f.release("The AC / DC Story")
	add("斜杠紧写", story, "AC/DC", "甲")
	add("斜杠带空格", plain, "AC / DC", "乙")
	add("只有符号", f.release("Say ! !! Loud"), "!!!", "甲")
	// 专辑名也与查询完全相同时，专辑里写法不同的曲目与曲目名完全相同的同在第一层，再按标题键排在前面。
	add("专辑同名", f.release("A-B"), "A - B", "甲")
	add("曲目同名", plain, "A-B", "甲")
	// 两种写法合并成同一位艺人，按其中一种写法查询时经别名命中。
	add("别名", plain, "S.H.E", "S.H.E")
	add("别名第二种写法", plain, "Super Star", "S. H. E")
	add("不是别名", plain, "S.H. E", "丙")
	add("唯一艺人", plain, "Solo", "Solo-Act")
	missing := f.track(plain, "Gone", "missing", 180)
	f.exec(`UPDATE tracks SET artist='甲' WHERE id=$1`, missing)

	// 随机拼接的标题，字符种类与 textnorm 的关系用例一致；查询再改写大小写、全半角与空白。
	r := rand.New(rand.NewPCG(20261228, 2))
	pieces := []string{"-", "－", "/", ".", "'", "ʼ", "+", "&", "$", "★", "(", "）", "!", "a", "Ｂ", "é", "ß", "İ", "カ", "が", "樂", "가", " ", "  ", "\u3000"}
	artists := []string{"甲", "乙", "A/B", "S.H.E"}
	pick := func(values []string) string { return values[r.IntN(len(values))] }
	respell := func(title string) string {
		var out strings.Builder
		for _, c := range strings.NewReplacer("樂", "乐", "カ", "か", "ß", "SS", "é", "E", "/", "／", "-", "－").Replace(strings.ToUpper(title)) {
			if strings.ContainsRune("-－/／.'&(）!", c) && r.IntN(2) == 0 {
				fmt.Fprintf(&out, " %c\t", c)
			} else {
				out.WriteRune(c)
			}
		}
		return out.String()
	}
	for len(f.queries) < 240 {
		title := ""
		for range 2 + r.IntN(4) {
			title += pick(pieces)
		}
		if strings.TrimSpace(title) == "" {
			continue
		}
		artist := pick(artists)
		release := plain
		if r.IntN(3) == 0 {
			release = f.release("选集 " + respell(title) + " 其他")
		}
		id := f.track(release, title, "present", 180)
		f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, id, artist)
		f.queries = append(f.queries, lyricsQuery{artist, title}, lyricsQuery{artist, respell(title)}, lyricsQuery{pick(artists), respell(title)}, lyricsQuery{"", respell(title)})
	}
	for _, title := range []string{"Intro", "intro ( live)", "Dont Stop", "Don ' t Stop", "Tick - Tock", "AC/DC", "AC / DC", "a -b", "A+B", "A + B", "! !!", "S. H. E", "s.h.e", "Gone", "Stop", "Nothing Here"} {
		for _, artist := range append([]string{"", "Band 7", "band　250", "无此人"}, artists...) {
			f.queries = append(f.queries, lyricsQuery{artist, title})
		}
	}
	for _, artist := range []string{"甲", "Band 7", "band", "A / B", "S. H. E", "s.h.e", "无此人", "无此-人", "", "-", " "} {
		f.queries = append(f.queries, lyricsQuery{artist, ""})
	}
	f.traced, f.trace = newTracedStore(t, f.placementFixture)
	return f
}

// compareAll 逐个比较全部查询，核对数据里既有命中也有未命中。
func (f *lyricsMatchFixture) compareAll(mode string, queries []lyricsQuery) {
	f.t.Helper()
	f.requireMode(mode)
	found, missed, fallback, rescued := 0, 0, 0, 0
	for _, q := range queries {
		id, candidates, contains := f.match(q)
		if id == "" {
			missed++
		} else {
			found++
		}
		if mode == "normalized" && contains > 0 {
			fallback++
			if id != "" {
				rescued++
			}
		}
		if mode == "legacy" && candidates > 1 {
			f.t.Errorf("艺人 %q 标题 %q：搜索投影未发布时执行了 %d 条候选语句", q.artist, q.title, candidates)
		}
	}
	f.t.Logf("%s：%d 组查询，命中 %d，未命中 %d；前两层没有而退回包含匹配 %d 组，其中找到 %d 组", mode, len(queries), found, missed, fallback, rescued)
	if found < len(queries)/5 || missed < len(queries)/5 || mode == "normalized" && rescued == 0 {
		f.t.Errorf("对照数据不足以区分两种写法")
	}
}

func TestPostgreSQLLyricsMatchSameAsContainsSearch(t *testing.T) {
	f := newLyricsMatchFixture(t)
	testsupport.RefreshFieldLayers(t, f.database)
	// 刚写入的表没有统计信息，未发布时的查询会慢上几倍。
	postgrestest.AnalyzeSchema(t, t.Context(), f.database, "releases", "media", "tracks", "catalog_field_layers")
	var sampled []lyricsQuery
	for i := 0; i < len(f.queries); i += 7 {
		sampled = append(sampled, f.queries[i])
	}
	t.Run("搜索投影未发布", func(t *testing.T) { f.at(t).compareAll("legacy", sampled) })
	publishArtistReadFixture(t, f.placementFixture)
	t.Run("搜索投影已发布", func(t *testing.T) { f.at(t).compareAll("normalized", f.queries) })
	t.Run("指定命中与语句", func(t *testing.T) { f.at(t).checkLyricsTiers() })
	t.Run("还没有搜索投影的曲目", func(t *testing.T) { f.at(t).checkUnprojectedLyrics() })
	t.Run("重建进行到一半", func(t *testing.T) {
		f := f.at(t)
		f.rebuildHalf()
		f.compareAll("legacy", sampled)
	})
}

// at 让子用例的失败记在自己名下。
func (f *lyricsMatchFixture) at(t *testing.T) *lyricsMatchFixture {
	placement, copied := *f.placementFixture, *f
	placement.t, copied.placementFixture = t, &placement
	return &copied
}

// checkLyricsTiers 核对每种情况的命中，以及执行了哪些候选语句。
func (f *lyricsMatchFixture) checkLyricsTiers() {
	f.requireMode("normalized")
	var band250 string
	if err := f.database.QueryRow(`SELECT id::text FROM tracks WHERE artist='Band 250'`).Scan(&band250); err != nil {
		f.t.Fatal(err)
	}
	f.tracks["Band 250"] = band250
	for _, tc := range []struct {
		name, artist, title, want string
		candidates, contains      int
	}{
		{"常见歌名", "Band 250", "Intro", "Band 250", 1, 0},
		{"只差大小写与空白", " band  250 ", "\tiNTRO ", "Band 250", 1, 0},
		{"常见歌名但艺人不符", "无此人", "Intro", "", 1, 0},
		{"无标点而没有命中", "甲", "Nothing Here", "", 1, 0},
		{"无标点的符号", "甲", "A + B", "", 1, 0},
		{"只差撇号是另一首", "甲", "Dont Stop", "没有撇号", 1, 0},
		{"同名另一位艺人", "乙", "Dont Stop", "同名第二首", 1, 0},
		{"标点旁多了空白", "甲", "Tick -  Tock", "紧写", 1, 0},
		{"撇号旁多了空白", "甲", "Don ' t Stop", "撇号", 1, 0},
		{"专辑名完全相同时的次序", "甲", "A-B", "专辑同名", 1, 0},
		{"斜杠写法相同", "乙", "AC / DC", "斜杠带空格", 1, 0},
		{"斜杠写法不同要靠包含匹配", "甲", "AC / DC", "斜杠紧写", 2, 1},
		{"只有标点要靠包含匹配", "甲", "! !!", "只有符号", 2, 1},
		{"含标点而没有命中", "甲", "Nothing - Here", "", 2, 1},
		{"别名命中", "S.H.E", "S. H. E", "别名", 1, 0},
		{"缺失的曲目", "甲", "Gone", "", 1, 0},
		{"别名提前了次序", "", "S. H. E", "别名", 1, 0},
		{"只给艺人", "Solo - Act", "", "唯一艺人", 1, 0},
		{"只给不存在的艺人", "无此人", "", "", 2, 1},
		{"都不给", " ", "\t", "", 0, 0},
	} {
		got, candidates, contains := f.match(lyricsQuery{tc.artist, tc.title})
		if got != f.tracks[tc.want] {
			f.t.Errorf("%s：得到 %q，期望 %s %q", tc.name, got, tc.want, f.tracks[tc.want])
		}
		if candidates != tc.candidates || contains != tc.contains {
			f.t.Errorf("%s：执行 %d 条候选语句、其中 %d 条包含匹配，期望 %d、%d", tc.name, candidates, contains, tc.candidates, tc.contains)
		}
	}
	f.match(lyricsQuery{"S.H.E", "S. H. E"})
	if len(f.trace.matching("matching_artist_names AS MATERIALIZED")) == 0 {
		f.t.Error("查询没有经过艺人别名")
	}
}

// 搜索仍为已发布、曲目刚入库还没有投影状态时，经专辑名命中的曲目不能被标题预筛去掉。
func (f *lyricsMatchFixture) checkUnprojectedLyrics() {
	var release placementRelease
	if err := f.database.QueryRow(`SELECT m.release_id::text,m.id::text FROM media m JOIN releases r ON r.id=m.release_id WHERE r.title='A-B'`).Scan(&release.releaseID, &release.mediumID); err != nil {
		f.t.Fatal(err)
	}
	late := f.track(release, "A -B", "present", 180)
	f.exec(`UPDATE tracks SET artist='晚到' WHERE id=$1`, late)
	testsupport.RefreshFieldLayers(f.t, f.database, release.releaseID)
	f.requireMode("normalized")
	if got, _, _ := f.match(lyricsQuery{"晚到", "A-B"}); got != late {
		f.t.Errorf("没有投影的曲目得到 %q，期望 %q", got, late)
	}
}

// rebuildHalf 与 maintenance.Initialize 相同地登记新一代，再按生产写法刷新一半曲目。
func (f *lyricsMatchFixture) rebuildHalf() {
	ctx := f.t.Context()
	f.exec(`UPDATE catalog_projection_state SET target_generation=target_generation+1,build_id=gen_random_uuid(),status='building',catalog_epoch=catalog_epoch+1,manifest_sealed=FALSE WHERE capability='search'`)
	half, err := f.store.artistIDs(ctx, `SELECT id::text FROM tracks WHERE source_status='present' AND position%2=0 ORDER BY id`)
	if err != nil {
		f.t.Fatal(err)
	}
	tx, err := f.database.BeginTx(ctx, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	for _, id := range half {
		if err := searchindex.RefreshTrack(ctx, tx, id); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
	applied, err := f.store.artistIDs(ctx, `SELECT s.subject_id::text FROM catalog_projection_subject_state s JOIN catalog_projection_state p ON p.capability='search' AND s.search_applied_generation=p.target_generation
 WHERE s.subject_kind='track' ORDER BY 1`)
	if err != nil || !slices.Equal(applied, half) {
		f.t.Fatalf("新一代已处理 %d 首，期望 %d 首，错误 %v", len(applied), len(half), err)
	}
}
