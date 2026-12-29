package catalog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

// referenceBrowseSearch 是 search3 改成分层取页之前的规范化搜索：物化全部命中，给每个命中组选代表，再整体排序。
// 每行是“等级 实体 ID”。bySearchTitle 只把同级次序从原标题换成同一对象的规范化标题，其余写法不动。
func referenceBrowseSearch(plan searchPlan, bySearchTitle bool) string {
	order := func(title, subject string) string {
		if !bySearchTitle {
			return `lower(` + title + `) COLLATE "C"`
		}
		return `COALESCE((SELECT s.search_title FROM catalog_projection_subject_state s
 WHERE s.subject_id=` + subject + ` AND s.search_applied_generation=$7),'') COLLATE "C"`
	}
	query := "WITH " + plan.hits + `, subjects AS MATERIALIZED (
 SELECT release_id,track_id,min(match_rank) AS match_rank FROM hits GROUP BY release_id,track_id
 ), matches AS MATERIALIZED (
 SELECT h.release_id,h.track_id,h.match_rank FROM subjects h WHERE h.release_id IS NOT NULL
 UNION ALL
 SELECT m.release_id,t.id,h.match_rank FROM subjects h JOIN tracks t ON t.id=h.track_id
 JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'
 ), matched_groups AS (
 SELECT DISTINCT r.group_id FROM matches h JOIN releases r ON r.id=h.release_id
 ), representatives AS MATERIALIZED (
 SELECT representative.* FROM matched_groups g CROSS JOIN LATERAL (
 SELECT releases.group_id,releases.id,releases.title FROM ` + releasesql.ReleaseSource + `
 WHERE releases.group_id=g.group_id AND ` + searchReleaseVisiblePredicate + `
 ORDER BY ` + releasesql.ReleaseGroupMemberOrder + ` LIMIT 1
 ) representative
 ), representative_hits AS (
 SELECT r.group_id,r.id,r.title,h.track_id,h.match_rank FROM representatives r JOIN matches h ON h.release_id=r.id
 )`
	if plan.kind == "tracks" {
		query += `, song_hits AS (
 SELECT track_id,match_rank FROM representative_hits WHERE track_id IS NOT NULL
 UNION ALL
 SELECT t.id,h.match_rank FROM representative_hits h JOIN media m ON m.release_id=h.id
 JOIN tracks t ON t.medium_id=m.id WHERE h.track_id IS NULL AND t.source_status='present'
 ), songs AS (
 SELECT track_id,min(match_rank) AS match_rank FROM song_hits GROUP BY track_id
 ) SELECT s.match_rank||' '||s.track_id FROM songs s JOIN track_effective t ON t.id=s.track_id
 ORDER BY s.match_rank,` + order("t.title", "t.id") + `,s.track_id`
	} else {
		query += ` SELECT min(match_rank)||' '||group_id FROM representative_hits
 GROUP BY group_id,id,title ORDER BY min(match_rank),` + order("title", "id") + `,group_id`
	}
	return plan.withArtistAliases(query)
}

// browseSearchFixture 是 search3 的对照夹具。albums、songs 记着每个词应当命中的专辑与歌曲（按名字）及其等级，
// 与参照 SQL 各自独立；names 把实体 ID 换回名字。
type browseSearchFixture struct {
	*searchParityFixture
	names map[string]string
}

type browseSong struct{ title, artist, status string }

// edition 建一个发行；into 不为空时并进它的组。同组里年份最早的可见发行是代表，除非另外指定。
func (f *browseSearchFixture) edition(name, title, artist string, year int, into *placementRelease, songs ...browseSong) placementRelease {
	f.t.Helper()
	r := f.release(title)
	f.exec(`UPDATE releases SET year=$2 WHERE id=$1::uuid`, r.releaseID, year)
	if artist != "" {
		f.exec(`UPDATE releases SET artist=$2,album_artist=$2 WHERE id=$1::uuid`, r.releaseID, artist)
	}
	if into != nil {
		f.exec(`UPDATE releases SET group_id=$1::uuid WHERE id=$2::uuid`, into.groupID, r.releaseID)
		r.groupID = into.groupID
	} else {
		f.names[r.groupID] = name
	}
	for _, song := range songs {
		status := song.status
		if status == "" {
			status = "present"
		}
		id := f.track(r, song.title, status, 180)
		f.names[id] = song.title
		if song.artist != "" {
			f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1::uuid`, id, song.artist)
		}
	}
	return r
}

func newBrowseSearchFixture(t *testing.T) *browseSearchFixture {
	t.Helper()
	f := &browseSearchFixture{searchParityFixture: &searchParityFixture{placementFixture: newPlacementFixture(t)}, names: map[string]string{}}
	song := func(title string) browseSong { return browseSong{title: title} }
	missing := func(title string) browseSong { return browseSong{title: title, status: "missing"} }

	// 六个等级各一张专辑，发行级命中展开成歌曲；“前 并列”另有自身等级更好的一首，“并列”里有自身等级更差的一首。
	f.edition("一级", "并列", "", 2000, nil, song("一级甲"), song("前 并列 后"))
	f.edition("二级", "《并列》", "", 2000, nil, song("二级甲"))
	f.edition("四级", "《并》列 尾", "", 2000, nil, song("四级甲"))
	f.edition("五级", "前 并列", "", 2000, nil, song("五级甲"), song("并列 五级"))
	f.edition("六级", "前并·列后", "", 2000, nil, song("六级甲"))
	// 曲目与所在发行在同一等级都命中，不能重复。
	f.edition("三级", "并列 三级", "", 2000, nil, song("并列 三级曲"), song("三级甲"), missing("三级缺失"))
	// 同级标题规范化前后次序不同，歌曲与专辑各一套；再加规范化标题完全相同、只能靠 ID 分先后的。
	for i, title := range browseSearchTies {
		f.edition("专辑 "+title, title, "", 2000, nil, song(fmt.Sprintf("填充 %02d", i)))
		f.edition("曲壳 "+title, fmt.Sprintf("曲壳 %02d", i), "", 2000, nil, song(title), song(fmt.Sprintf("壳内 %02d", i)))
	}
	for i := range 4 {
		f.edition(fmt.Sprintf("同名 %d", i), "并列 同名", "", 2000, nil, song("同名曲"))
	}

	// 只有非代表成员命中：两栏都不出现。
	only := f.edition("只有非代表命中", "代表甲", "", 1990, nil, song("甲一"))
	f.edition("", "并列 乙版", "", 2000, &only, song("并列 乙版曲"))
	// 代表版本有发行级命中：歌曲栏是代表版本的全部在场曲目，非代表的更好等级不算。
	whole := f.edition("代表发行命中", "并列 整版", "", 1990, nil, song("整版一"), song("整版二"), missing("整版缺失"))
	f.edition("", "并列", "", 2000, &whole, song("整版别版"))
	// 代表版本上只有一首曲目命中。
	single := f.edition("代表曲目命中", "代表丙", "", 1990, nil, song("丙 并列"), song("丙二"))
	f.edition("", "并列", "", 2000, &single, song("并列 丙别版"))
	// 最早的版本曲目全部缺失，代表换成下一个，命中跟着新代表走。
	replaced := f.edition("换代表后命中", "并列", "", 1980, nil, missing("并列 旧曲"))
	f.edition("", "新代表", "", 2000, &replaced, song("并列 新曲"), song("新二"))
	f.edition("", "并列", "", 2010, &replaced, song("更晚的版本"))
	lost := f.edition("换代表后不命中", "并列", "", 1980, nil, missing("并列 旧曲二"))
	f.edition("", "无关新代表", "", 2000, &lost, song("无关新曲"))
	// 人工指定的默认版本压过年份更早的版本。
	chosen := f.edition("指定默认版本", "并列", "", 1980, nil, song("早版曲"))
	picked := f.edition("", "指定版", "", 2010, &chosen, song("指定 并列"), song("指定二"))
	f.exec(`UPDATE release_groups SET default_release_id=$1::uuid WHERE id=$2::uuid`, picked.releaseID, chosen.groupID)
	unchosen := f.edition("指定后不命中", "并列", "", 1980, nil, song("并列 早版"))
	picked = f.edition("", "指定无关", "", 2010, &unchosen, song("指定无关曲"))
	f.exec(`UPDATE release_groups SET default_release_id=$1::uuid WHERE id=$2::uuid`, picked.releaseID, unchosen.groupID)
	// 发行没有命中，只有缺失曲目命中。
	f.edition("只有缺失曲目命中", "缺失壳", "", 2000, nil, song("在场曲"), missing("并列 缺失曲"))

	// 只靠艺人别名命中：曲目署名、发行署名，以及只有非代表成员带这位艺人。
	f.edition("别名曲目", "别名壳", "", 2000, nil, browseSong{title: "别名一", artist: "周杰伦"}, song("别名二"))
	f.edition("别名发行", "别名整版", "周杰伦", 2000, nil, song("别名三"), song("别名四"), missing("别名缺失"))
	aliased := f.edition("别名非代表", "别名代表", "", 1990, nil, song("别名五"))
	f.edition("", "别名别版", "周杰伦", 2000, &aliased, song("别名六"))
	return f
}

// 按规范化标题的次序排列：全角字母、带变音的拉丁字母、片假名分别排在对应的半角、不带变音、平假名写法之间。
var browseSearchTies = []string{"并列 ＡＢ", "并列 ac", "并列 éa", "并列 ez", "并列 カ", "并列 き"}

type browseSearchWord struct {
	query         string
	albums, songs map[string]int
}

func browseSearchWords(aliases bool) []browseSearchWord {
	if aliases {
		// 没有艺人名字命中的词不展开别名，与别名开关关闭时是同一条语句，不重复跑。
		albums, songs := map[string]int{"别名曲目": 0, "别名发行": 0}, map[string]int{"别名一": 0, "别名三": 0, "别名四": 0}
		return []browseSearchWord{{"Jay Chou", albums, songs}, {"周杰伦", albums, songs}}
	}
	main := browseSearchWord{"并列", map[string]int{
		"一级": 0, "二级": 1, "三级": 2, "四级": 3, "五级": 2, "六级": 5, "代表发行命中": 2, "代表曲目命中": 4, "换代表后命中": 2, "指定默认版本": 4,
	}, map[string]int{
		"一级甲": 0, "前 并列 后": 0, "二级甲": 1, "并列 三级曲": 2, "三级甲": 2, "四级甲": 3, "五级甲": 4, "并列 五级": 2, "六级甲": 5,
		"整版一": 2, "整版二": 2, "丙 并列": 4, "并列 新曲": 2, "指定 并列": 4,
	}}
	for i, title := range browseSearchTies {
		main.albums["专辑 "+title], main.albums["曲壳 "+title] = 2, 2
		main.songs[fmt.Sprintf("填充 %02d", i)], main.songs[title] = 2, 2
	}
	for i := range 4 {
		main.albums[fmt.Sprintf("同名 %d", i)] = 2
	}
	main.songs["同名曲"] = 2
	return []browseSearchWord{main, {"Jay Chou", map[string]int{}, map[string]int{}}}
}

// search3 带词搜索的专辑栏与歌曲栏，经真实入口取的每一页都与改前的整体排序逐项相同（只有同级次序换成规范化标题），
// 成员与等级与原样的旧写法相同。稀疏路、密集路和两路混用各走一遍。
func TestPostgreSQLBrowseSearchMatchesReference(t *testing.T) {
	f := newBrowseSearchFixture(t)
	for _, mode := range []string{"normalized", "aliases"} {
		if mode == "normalized" {
			publishSearchFixture(t, f.placementFixture)
		} else {
			publishArtistReadFixture(t, f.placementFixture)
		}
		postgrestest.AnalyzeSchema(t, t.Context(), f.database)
		for _, word := range browseSearchWords(mode == "aliases") {
			// 各层的命中数从一两条到几十条，阈值 3 时有的层走稀疏路，有的层走密集路。
			for _, limit := range []int{rawHitProbeLimit, 3, 0} {
				t.Run(fmt.Sprintf("%s/%s/limit=%d", mode, word.query, limit), func(t *testing.T) {
					setProbeLimit(t, limit)
					f.requireBrowseSearch(t, mode == "aliases", word)
				})
			}
		}
	}
}

func (f *browseSearchFixture) requireBrowseSearch(t *testing.T, aliases bool, word browseSearchWord) {
	want := map[string][]string{}
	for kind, expected := range map[string]map[string]int{"albums": word.albums, "tracks": word.songs} {
		plan := f.plan(t, kind, word.query)
		if plan.mode != "normalized" || plan.artistAliases != aliases {
			t.Fatalf("搜索模式 %s、别名 %v 与夹具阶段不符", plan.mode, plan.artistAliases)
		}
		rows := func(query string, args ...any) []string {
			t.Helper()
			got, err := f.store.artistIDs(t.Context(), query, args...)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		reference := rows(referenceBrowseSearch(plan, true), plan.args...)
		original := rows(referenceBrowseSearch(plan, false), plan.args...)
		read := f.browseSearchRead(t, kind, word.query, BrowsePage{Limit: 100000})
		ranked := strings.Replace(read.query, "SELECT entity_id::text FROM page", "SELECT match_rank||' '||entity_id FROM page", 1)
		if ranked == read.query {
			t.Fatal("取页语句的写法变了，读不到等级")
		}
		got := rows(ranked, read.args...)
		if !slices.Equal(got, reference) {
			t.Errorf("%s 全部命中的等级与次序：\n得到 %v\n参照 %v", kind, f.describe(got), f.describe(reference))
		}
		if word.query == "并列" && slices.Equal(reference, original) {
			t.Errorf("%s 的同级次序没有随规范化标题变化，夹具分不出新旧次序", kind)
		}
		sorted := slices.Sorted(slices.Values(got))
		if !slices.Equal(sorted, slices.Sorted(slices.Values(original))) {
			t.Errorf("%s 的成员或等级与改前不同：\n得到 %v\n改前 %v", kind, f.describe(got), f.describe(original))
		}
		if len(slices.Compact(sorted)) != len(got) {
			t.Errorf("%s 有重复的实体：%v", kind, f.describe(got))
		}
		f.requireExpected(t, kind, got, expected)
		if word.query == "并列" {
			f.requireTieOrder(t, kind, got)
		}
		for _, row := range reference {
			want[kind] = append(want[kind], strings.SplitN(row, " ", 2)[1])
		}
	}

	pages := func(ids []string) []BrowsePage {
		n := len(ids)
		if n == 0 {
			return []BrowsePage{{Limit: 1}, {Limit: 500, Offset: 9}}
		}
		return []BrowsePage{{Limit: 1}, {Limit: 5}, {Limit: 7}, {Limit: 500}, {Limit: 7, Offset: 7}, {Limit: 5, Offset: n / 2},
			{Limit: 1, Offset: max(n-1, 0)}, {Limit: 7, Offset: max(n-7, 0)}, {Limit: 5, Offset: max(n-2, 0)}, {Limit: 500, Offset: n}, {Limit: 1, Offset: n + 9}}
	}
	albumPages, songPages := pages(want["albums"]), pages(want["tracks"])
	for i := range albumPages {
		result, err := f.store.BrowseSearch(t.Context(), BrowseSearchParams{Query: word.query, Albums: albumPages[i], Songs: songPages[i]})
		if err != nil {
			t.Fatal(err)
		}
		var albums, songs []string
		for _, album := range result.Albums {
			albums = append(albums, album.ID)
		}
		for _, song := range result.Songs {
			songs = append(songs, song.TrackID)
		}
		if expected := pageOf(want["albums"], albumPages[i]); !slices.Equal(albums, expected) {
			t.Errorf("专辑栏 %+v：\n得到 %v\n参照 %v", albumPages[i], f.describe(albums), f.describe(expected))
		}
		if expected := pageOf(want["tracks"], songPages[i]); !slices.Equal(songs, expected) {
			t.Errorf("歌曲栏 %+v：\n得到 %v\n参照 %v", songPages[i], f.describe(songs), f.describe(expected))
		}
	}
}

// requireExpected 用手写的名字与等级核对，不经过参照 SQL：同名歌曲的等级必须一致。
func (f *browseSearchFixture) requireExpected(t *testing.T, kind string, rows []string, expected map[string]int) {
	t.Helper()
	got := map[string]int{}
	for _, row := range rows {
		rank, id, _ := strings.Cut(row, " ")
		got[f.names[id]], _ = strconv.Atoi(rank)
	}
	if !maps.Equal(got, expected) {
		t.Errorf("%s 命中的名字与等级：\n得到 %v\n期望 %v", kind, got, expected)
	}
}

// requireTieOrder 核对同一等级里写法不同的标题按规范化标题排，规范化标题相同的按 ID 排。
func (f *browseSearchFixture) requireTieOrder(t *testing.T, kind string, rows []string) {
	t.Helper()
	prefix, same := "", "同名曲"
	if kind == "albums" {
		prefix, same = "专辑 ", "同名 "
	}
	var ties, equal []string
	for _, row := range rows {
		_, id, _ := strings.Cut(row, " ")
		name := f.names[id]
		if title := strings.TrimPrefix(name, prefix); slices.Contains(browseSearchTies, title) && name == prefix+title {
			ties = append(ties, title)
		}
		if strings.HasPrefix(name, same) {
			equal = append(equal, id)
		}
	}
	if !slices.Equal(ties, browseSearchTies) {
		t.Errorf("%s 同级标题次序 %v，期望 %v", kind, ties, browseSearchTies)
	}
	if len(equal) != 4 || !slices.IsSorted(equal) {
		t.Errorf("%s 标题相同时应按 ID 排，得到 %v", kind, equal)
	}
}

func (f *browseSearchFixture) describe(rows []string) []string {
	named := make([]string, len(rows))
	for i, row := range rows {
		rank, id, ranked := strings.Cut(row, " ")
		if !ranked {
			rank, id = "", row
		}
		named[i] = strings.TrimSpace(rank + " " + f.names[id])
	}
	return named
}

// browseSearchRead 捕获 search3 某一栏实际执行的取页语句。
func (f *searchParityFixture) browseSearchRead(t *testing.T, kind, query string, page BrowsePage) explainedRead {
	t.Helper()
	read, err := readWithLocalJITOff(t.Context(), f.database, func(tx *sql.Tx) (explainedRead, error) {
		capture := &explainCapture{Queryer: tx}
		store := NewStore(capture)
		state, generation, err := store.searchState(t.Context())
		if err != nil {
			return explainedRead{}, err
		}
		if _, err := store.browseSearchIDs(t.Context(), query, kind, page, state, generation); err != nil {
			return explainedRead{}, err
		}
		return capture.reads[len(capture.reads)-1], nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read.query, "tier5_page") {
		t.Fatalf("捕获到的不是分层取页语句：%s", read.query)
	}
	return read
}

// explainBrowseSearch 在与应用相同的连接设置（jit=off）下执行取页语句，返回实际执行计划。
// ordered 关掉排序与顺序扫描：小样本上整体扫描再排序总是更便宜，关掉才看得出语句能不能沿标题索引走。
func (f *searchParityFixture) explainBrowseSearch(t *testing.T, read explainedRead, ordered bool) planNode {
	t.Helper()
	plan, err := readWithLocalJITOff(t.Context(), f.database, func(tx *sql.Tx) (planNode, error) {
		var jit string
		if err := tx.QueryRowContext(t.Context(), `SHOW jit`).Scan(&jit); err != nil || jit != "off" {
			return planNode{}, fmt.Errorf("连接的 jit 为 %q，应与应用相同：%w", jit, err)
		}
		if ordered {
			if _, err := tx.ExecContext(t.Context(), `SET LOCAL enable_sort=off; SET LOCAL enable_seqscan=off`); err != nil {
				return planNode{}, err
			}
		}
		var raw []byte
		if err := tx.QueryRowContext(t.Context(), "EXPLAIN (ANALYZE, FORMAT JSON) "+read.query, read.args...).Scan(&raw); err != nil {
			return planNode{}, err
		}
		var explained []struct{ Plan planNode }
		if err := json.Unmarshal(raw, &explained); err != nil {
			return planNode{}, err
		}
		return explained[0].Plan, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// cte 返回计划里名为 name 的物化集合。
func (n planNode) cte(t *testing.T, name string) planNode {
	t.Helper()
	var found []planNode
	n.walk(func(node planNode) {
		if node.Subplan == "CTE "+name {
			found = append(found, node)
		}
	})
	if len(found) != 1 {
		t.Fatalf("计划里有 %d 个 %s", len(found), name)
	}
	return found[0]
}

// 密集词每层只探测到阈值加一行，不物化命中，沿标题索引凑满一页就停；稀疏词的代表版本每个命中组只选一次。
func TestPostgreSQLBrowseSearchPlans(t *testing.T) {
	f := &searchParityFixture{placementFixture: newPlacementFixture(t)}
	// 300 张专辑、每张 3 首，每 10 张里有两张同组。命中来自署名，标题是散列，命中的实体均匀散在标题次序里：
	// 一半发行与三分之一曲目以搜索词开头，另有十分之一发行中间含有它。
	f.exec(`INSERT INTO release_groups(id) SELECT md5('g'||i)::uuid FROM generate_series(1,300) i WHERE i%10<>1`)
	f.exec(`INSERT INTO releases(id,group_id,title,artist,album_artist,year,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 SELECT md5('r'||i)::uuid,md5('g'||CASE WHEN i%10=1 THEN i+1 ELSE i END)::uuid,md5('title'||i),a.name,a.name,1990+i%30,$1::uuid,'d'||i,'a'||i,'ordinary_directory'
 FROM generate_series(1,300) i CROSS JOIN LATERAL (SELECT CASE WHEN i%2=0 THEN '常见 组合' WHEN i%10=5 THEN '后 常见' ELSE '其他' END AS name) a`, f.rootID)
	f.exec(`INSERT INTO media(id,release_id,position,title) SELECT md5('m'||i)::uuid,md5('r'||i)::uuid,1,'Medium' FROM generate_series(1,300) i`)
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at,source_kind)
 SELECT md5('t'||i)::uuid,md5('m'||(1+i%300))::uuid,1+i/300,md5('song'||i),CASE WHEN i%7<2 THEN '常见 歌手' ELSE '其他' END,$1::uuid,'t'||i||'.flac','present',now(),'physical'
 FROM generate_series(0,899) i`, f.rootID)
	publishLibraryTracksExplainProjection(t, f.placementFixture)
	postgrestest.AnalyzeSchema(t, t.Context(), f.database)

	const limit = 30
	page := BrowsePage{Limit: 5}
	// 稀疏路从命中展开时物化的集合；密集层里都应当是空的。
	materialized := map[string][]string{
		"albums": {"tier2_subjects", "tier2_hits", "tier2_representatives"},
		"tracks": {"tier2_subjects", "tier2_hits", "tier2_representatives", "tier2_entities"},
	}
	for _, kind := range []string{"albums", "tracks"} {
		t.Run("密集/"+kind, func(t *testing.T) {
			setProbeLimit(t, limit)
			read := f.browseSearchRead(t, kind, "常见", page)
			// 阈值调低时探测上限仍按常量写进语句，一并换小才看得出它读到上限就停。
			full := fmt.Sprintf("LIMIT %d) raw_probe", rawHitProbeLimit+1)
			if n := strings.Count(read.query, full); n != 6 {
				t.Fatalf("应有六层各探测一次，实际 %d 次", n)
			}
			read.query = strings.ReplaceAll(read.query, full, fmt.Sprintf("LIMIT %d) raw_probe", limit+1))
			plan := f.explainBrowseSearch(t, read, true)
			probed := func(tier int) (rows float64) {
				plan.cte(t, fmt.Sprintf("tier%d_probe", tier)).walk(func(node planNode) {
					if node.Relation == "catalog_search_values" {
						rows += node.Rows * node.Loops
					}
				})
				return rows
			}
			for tier := range 6 {
				if n := probed(tier); n > limit+1 {
					t.Errorf("第 %d 层探测取了 %.0f 条命中，最多应取 %d 条", tier, n, limit+1)
				}
			}
			var hits int
			if err := f.database.QueryRowContext(t.Context(), `SELECT count(*) FROM catalog_search_values WHERE original_value LIKE '常见%'`).Scan(&hits); err != nil {
				t.Fatal(err)
			}
			if n := probed(2); n != limit+1 || hits < 10*limit {
				t.Fatalf("开头相同这一层有 %d 条命中，探测取了 %.0f 条，应到 %d 条就停", hits, n, limit+1)
			}
			for _, part := range materialized[kind] {
				if node := plan.cte(t, part); node.Rows*node.Loops > 0 {
					t.Errorf("密集层物化了 %s：%.0f 行", part, node.Rows*node.Loops)
				}
			}
			// 沿标题索引只走到凑满一页；更低的层已不需要，一行都不走。
			walked := func(tier int) (rows float64, scans int) {
				plan.cte(t, fmt.Sprintf("tier%d_page", tier)).walk(func(node planNode) {
					if node.Index == "catalog_projection_title_order_idx" {
						rows += node.Rows * node.Loops
						scans++
					}
				})
				return rows, scans
			}
			// 增量排序成批读入（每批至少 32 行，最多叠两层），走过的行数比取的条数多，但不随命中数增长。
			if rows, scans := walked(2); scans != 1 || rows < float64(page.Limit) || rows*4 > float64(hits) {
				t.Errorf("取 %d 条沿标题索引走了 %.0f 行（%d 处扫描），这一层共有 %d 条命中，应凑满就停", page.Limit, rows, scans, hits)
			}
			for tier := 3; tier < 6; tier++ {
				if rows, scans := walked(tier); scans != 1 || rows != 0 {
					t.Errorf("上层已满，第 %d 层仍走了 %.0f 行（%d 处扫描）", tier, rows, scans)
				}
			}
		})
		t.Run("稀疏/"+kind, func(t *testing.T) {
			var groups, subjects float64
			if err := f.database.QueryRowContext(t.Context(), `SELECT count(DISTINCT r.group_id),count(*) FROM releases r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id
 WHERE r.artist LIKE '常见%' OR t.artist LIKE '常见%'`).Scan(&groups, &subjects); err != nil {
				t.Fatal(err)
			}
			if subjects < groups*2 {
				t.Fatalf("夹具命中 %.0f 组、%.0f 首，分不出按组还是按曲目选代表", groups, subjects)
			}
			plan := f.explainBrowseSearch(t, f.browseSearchRead(t, kind, "常见", page), false)
			for _, part := range materialized[kind] {
				if node := plan.cte(t, part); node.Rows*node.Loops == 0 {
					t.Errorf("稀疏层的 %s 是空的", part)
				}
			}
			var picks []float64
			plan.cte(t, "tier2_representatives").walk(func(node planNode) {
				if node.Type == "Limit" {
					picks = append(picks, node.Loops)
				}
			})
			if !slices.Equal(picks, []float64{groups}) {
				t.Errorf("选代表版本的子查询执行了 %v 次，应等于命中组数 %.0f", picks, groups)
			}
		})
	}
}
