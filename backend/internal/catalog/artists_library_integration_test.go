package catalog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// artistBuildStatement 只出现在艺人缓存的整库构建里，用来数构建次数或卡住构建。
const artistBuildStatement = "SELECT uuid_send(p.artist_id),p.initial_group,c.albums"

// albumBy 建一张专辑，每首在场曲目用一个艺人名；missing 里的曲目不在场。
func (f *placementFixture) albumBy(title, artist, albumArtist string, present, missing []string) (placementRelease, []string) {
	f.t.Helper()
	r := f.release(title)
	f.exec(`UPDATE releases SET artist=$2,album_artist=$3 WHERE id=$1`, r.releaseID, artist, albumArtist)
	var ids []string
	for i, name := range slices.Concat(present, missing) {
		status := "present"
		if i >= len(present) {
			status = "missing"
		}
		id := f.track(r, fmt.Sprintf("%s %d", title, i), status, 180)
		f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, id, name)
		ids = append(ids, id)
	}
	return r, ids
}

func (f *placementFixture) artistNamed(spelling string) string {
	f.t.Helper()
	var id string
	if err := f.database.QueryRow(`SELECT k.initial_artist_id::text FROM artist_names n JOIN artist_name_keys k ON k.id=n.key_id WHERE n.spelling=$1`, spelling).Scan(&id); err != nil {
		f.t.Fatalf("查找艺人 %q：%v", spelling, err)
	}
	return id
}

// newArtistLibraryFixture 建一个小曲库，每位艺人代表一种计数、可见性、排序或名字匹配的情况。
func newArtistLibraryFixture(t *testing.T) *placementFixture {
	t.Helper()
	f := newPlacementFixture(t)
	// 合辑艺人只有发行级署名。
	for i := range 4 {
		f.albumBy(fmt.Sprintf("合辑 %d", i), "合辑厂牌", "合辑厂牌", []string{"歌手甲", "歌手乙"}, []string{"歌手甲"})
	}
	// 同一发行既有发行级又有曲目级署名：并集是 3 首，相加会得到 4 首。
	f.albumBy("自己的专辑", "兼署艺人", "兼署艺人", []string{"兼署艺人", "客座", "客座"}, []string{"兼署艺人"})
	f.albumBy("只有发行署名", "仅发行艺人", "专辑方", []string{"歌手甲"}, nil)
	representative, _ := f.albumBy("代表版", "版本主", "版本主", []string{"版本主"}, nil)
	alternate, _ := f.albumBy("别版", "版本主", "版本主", []string{"版本客座"}, nil)
	f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, representative.groupID, alternate.releaseID)
	f.exec(`UPDATE release_groups SET default_release_id=$1 WHERE id=$2`, representative.releaseID, representative.groupID)
	f.albumBy("全部缺失", "缺失艺人", "缺失艺人", nil, []string{"缺失艺人", "缺失艺人"})
	_, tracks := f.albumBy("名字集", "名字集主人", "名字集主人", []string{
		"Same Key", "Same Key!", "9 Lives", "Alpha One", "Éclair Zoë", "ＦＵＬＬ Width", "あいみょん",
		"100% Pure", "under_score", "tilde~name", "周杰倫", "改名之前", "被合并的人", "迟到合并",
	}, nil)
	for role, name := range map[string]string{"lyricist": "作词人", "composer": "只作曲", "arranger": "编曲人", "conductor": "指挥家", "performer": "演奏者", "producer": "制作人"} {
		f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1,$2,$3,1),($4,$2,'歌手甲',1)`, tracks[0], role, name, tracks[1])
	}
	f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'composer','只作曲',1)`, tracks[2])
	publishArtistReadFixture(t, f)
	// 人工显示名与发布前完成的合并都进投影。
	f.exec(`INSERT INTO artist_overrides(artist_id,display_name) VALUES($1,'全新显示名')`, f.artistNamed("改名之前"))
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, f.artistNamed("被合并的人"), f.artistNamed("歌手乙"))
	publishArtistReadFixture(t, f)
	// 重定向之后署名还没刷新：仍有在场参与，但不能再列出。
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, f.artistNamed("迟到合并"), f.artistNamed("歌手甲"))
	return f
}

// 依次是单字、两字、三字以上、字面的通配符与转义符、只命中别名、只命中人工显示名、变音与全角折叠、空白、没有结果。
var artistLibraryQueries = []string{"歌", "手甲", "ke", "key", "same key", "%", "_", "~", "100%", "r_s", "e~n", "Jay Chou", "chou",
	"全新显示名", "改名之前", "eclair", "Zoë", "full w", "  ", "没有这个人"}

func artistSummaryIDs(items []ArtistSummary) []string {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}

// 参照是改前的写法（artists_reference_test.go）：每次读取都对全部艺人重算可见性与计数。
func TestPostgreSQLArtistLibraryMatchesLegacyQueries(t *testing.T) {
	f := newArtistLibraryFixture(t)
	ctx, s := t.Context(), f.store
	list := func(params ArtistListParams) []ArtistSummary {
		t.Helper()
		items, err := s.legacyListArtists(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	everyone, err := s.artistIDs(ctx, `SELECT id::text FROM artists ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	summaries, err := s.legacyArtistSummaries(ctx, everyone)
	if err != nil {
		t.Fatal(err)
	}
	named := func(name string) ArtistSummary { t.Helper(); return summaries[f.artistNamed(name)] }

	t.Run("夹具覆盖各种情况", func(t *testing.T) {
		if got := named("合辑厂牌"); got.AlbumCount != 4 || got.TrackCount != 8 || !slices.Equal(got.Roles, []string{"release_artist", "album_artist"}) {
			t.Errorf("合辑艺人 %+v", got)
		}
		if got := named("兼署艺人"); got.AlbumCount != 1 || got.TrackCount != 3 || !slices.Contains(got.Roles, "track_artist") {
			t.Errorf("发行级与曲目级并存的艺人 %+v", got)
		}
		if got := named("仅发行艺人"); !slices.Equal(got.Roles, []string{"release_artist"}) {
			t.Errorf("只有发行级 release_artist 的艺人 %+v", got)
		}
		if got := named("只作曲"); !slices.Equal(got.Roles, []string{"composer"}) || got.TrackCount != 2 {
			t.Errorf("只有作曲署名的艺人 %+v", got)
		}
		if got := named("版本客座"); got.AlbumCount != 1 {
			t.Errorf("只在非代表版本上参与的艺人 %+v", got)
		}
		names, albums := list(ArtistListParams{}), list(ArtistListParams{Sort: "album_count"})
		position := func(items []ArtistSummary, name string) int {
			return slices.Index(artistSummaryIDs(items), f.artistNamed(name))
		}
		if position(names, "缺失艺人") >= 0 || position(names, "迟到合并") >= 0 || !named("迟到合并").Available || named("缺失艺人").Available {
			t.Error("没有在场曲目或已重定向的艺人不该列出")
		}
		digit, letter := named("9 Lives"), named("Alpha One")
		if digit.AlbumCount != letter.AlbumCount || digit.InitialGroup != "#" || letter.InitialGroup != "A" ||
			position(names, "9 Lives") < position(names, "Alpha One") || position(albums, "9 Lives") > position(albums, "Alpha One") {
			t.Errorf("同专辑数、不同首字母的两位艺人区分不出两种顺序：%+v %+v", digit, letter)
		}
		keys, err := s.artistIDs(ctx, `SELECT DISTINCT list_sort_key FROM artist_profiles WHERE artist_id=ANY($1::uuid[])`, []string{f.artistNamed("Same Key"), f.artistNamed("Same Key!")})
		if err != nil || len(keys) != 1 || f.artistNamed("Same Key") == f.artistNamed("Same Key!") {
			t.Errorf("两位艺人的列表键 %v 应当相同，错误 %v", keys, err)
		}
	})

	t.Run("计数语句", func(t *testing.T) {
		type counts struct{ albums, tracks int64 }
		read := func(cte string) map[string]counts {
			t.Helper()
			rows, err := f.database.QueryContext(ctx, "WITH "+cte+" SELECT artist_id::text,albums,tracks FROM counts")
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			result := map[string]counts{}
			for rows.Next() {
				var id string
				var c counts
				if err := rows.Scan(&id, &c.albums, &c.tracks); err != nil {
					t.Fatal(err)
				}
				result[id] = c
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			return result
		}
		const all = "SELECT id FROM artists"
		got, want := read(artistCountsCTE(all)), read(legacyArtistCountsCTE(all))
		if len(want) < 25 || !maps.Equal(got, want) {
			t.Errorf("得到 %v\n期望 %v", got, want)
		}
	})

	t.Run("艺人列表", func(t *testing.T) {
		const size = 4
		check := func(params ArtistListParams) int {
			t.Helper()
			want := list(params)
			for page := 1; (page-2)*size < len(want); page++ {
				params.Page, params.PageSize = page, size
				got, err := s.ListArtists(ctx, params)
				if err != nil {
					t.Fatalf("%+v：%v", params, err)
				}
				items := pageOf(want, BrowsePage{Limit: size, Offset: (page - 1) * size})
				if got.Pagination != (ArtistPagination{Page: page, PageSize: size, Total: int64(len(want))}) || got.Items == nil || !slices.EqualFunc(got.Items, items, func(a, b ArtistSummary) bool { return reflect.DeepEqual(a, b) }) {
					t.Errorf("%+v：\n得到 %+v\n期望 %+v，共 %d 位", params, got, items, len(want))
				}
			}
			return len(want)
		}
		for _, sort := range []string{"", "album_count"} {
			for _, role := range append([]string{""}, artistRoles[:]...) {
				if check(ArtistListParams{Sort: sort, Role: role}) == 0 {
					t.Errorf("夹具里没有角色 %q", role)
				}
			}
			for _, initial := range []string{"A", "S", "Z", "kana", "#"} {
				if check(ArtistListParams{Sort: sort, Initial: initial}) == 0 {
					t.Errorf("夹具里没有首字母 %q", initial)
				}
			}
			for _, query := range artistLibraryQueries {
				if found := check(ArtistListParams{Sort: sort, Query: query}); (found == 0) != (query == "没有这个人") {
					t.Errorf("筛选词 %q 命中 %d 位", query, found)
				}
			}
			check(ArtistListParams{Sort: sort, Query: "歌", Role: "composer"})
			check(ArtistListParams{Sort: sort, Query: "e", Role: "track_artist", Initial: "S"})
			check(ArtistListParams{Sort: sort, Role: "album_artist", Initial: "A"})
		}
	})

	// 列表不再单独匹配 artist_profiles.sort_key：它必然等于搜索名表里的一个值，这一支只会重复命中。
	t.Run("排序键都在搜索名里", func(t *testing.T) {
		var profiles, absent int
		if err := f.database.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER (WHERE NOT EXISTS (
 SELECT FROM artist_search_names n WHERE n.artist_id=p.artist_id AND n.normalized_value=p.sort_key)) FROM artist_profiles p WHERE p.sort_key<>''`).Scan(&profiles, &absent); err != nil || profiles != len(everyone) || absent != 0 {
			t.Fatalf("%d 份资料里 %d 份的排序键不在搜索名里，共 %d 位艺人，错误 %v", profiles, absent, len(everyone), err)
		}
		// 人工显示名没有对应的署名写法，只来自排序键，搜索名里也只有主名那一行。
		id := f.artistNamed("改名之前")
		var fromSort bool
		var names, main int
		if err := f.database.QueryRowContext(ctx, `SELECT (SELECT sort_key LIKE '%'||$2||'%' FROM artist_profiles WHERE artist_id=$1),
 count(*),count(*) FILTER (WHERE name_id IS NULL AND manual_alias_id IS NULL AND source_artist_id IS NULL)
 FROM artist_search_names WHERE artist_id=$1 AND normalized_value LIKE '%'||$2||'%'`, id, searchindex.EscapeLike(textnorm.SearchText("新显示"))).Scan(&fromSort, &names, &main); err != nil || !fromSort || names != 1 || main != 1 {
			t.Fatalf("排序键命中 %t，搜索名 %d 行，其中主名 %d 行，错误 %v", fromSort, names, main, err)
		}
		got, err := s.ListArtists(ctx, ArtistListParams{Query: "新显示", Page: 1, PageSize: 10})
		if err != nil || !slices.Equal(artistSummaryIDs(got.Items), []string{id}) {
			t.Fatalf("按人工显示名筛选得到 %+v，错误 %v", got, err)
		}
	})

	t.Run("摘要与详情", func(t *testing.T) {
		resolved, err := s.ResolveArtists(ctx, everyone)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.LoadArtistSummaries(ctx, everyone)
		if err != nil || len(got) != len(everyone)-2 {
			t.Fatalf("读到 %d 份摘要，共 %d 位艺人，其中两位已合并，错误 %v", len(got), len(everyone), err)
		}
		for id, item := range got {
			if !reflect.DeepEqual(item, summaries[id]) {
				t.Errorf("摘要 %+v，期望 %+v", item, summaries[id])
			}
		}
		for _, id := range everyone {
			detail, err := s.LoadArtist(ctx, id)
			if err != nil || !reflect.DeepEqual(detail.Artist, summaries[id]) {
				t.Errorf("详情 %+v，期望 %+v，错误 %v", detail.Artist, summaries[id], err)
			}
			rows, err := f.database.QueryContext(ctx, `WITH `+artistParticipationCTE+`
 SELECT role,count(DISTINCT track_id),count(DISTINCT track_id) FILTER (WHERE present)
 FROM artist_participation GROUP BY role ORDER BY `+artistRoleOrder, []string{id})
			if err != nil {
				t.Fatal(err)
			}
			roles := []ArtistRoleCount{}
			for rows.Next() {
				var count ArtistRoleCount
				if err := rows.Scan(&count.Role, &count.Total, &count.Present); err != nil {
					t.Fatal(err)
				}
				roles = append(roles, count)
			}
			if err := rows.Err(); err != nil || !slices.Equal(detail.RoleCounts, roles) {
				t.Errorf("%s 的角色计数 %+v，期望 %+v，错误 %v", summaries[id].Name, detail.RoleCounts, roles, err)
			}
			want := summaries[resolved[id]]
			albums, err := s.BrowseArtistAlbums(ctx, id)
			if !want.Available {
				if !errors.Is(err, ErrArtistNotFound) {
					t.Errorf("%s 没有在场曲目，getArtist 得到 %+v，错误 %v", want.Name, albums, err)
				}
			} else if err != nil || !reflect.DeepEqual(albums.Artist.ArtistSummary, want) || int64(len(albums.Albums)) != want.AlbumCount {
				t.Errorf("getArtist %+v 和 %d 张专辑，期望 %+v，错误 %v", albums.Artist, len(albums.Albums), want, err)
			}
		}
	})

	t.Run("建议框与搜索页艺人栏", func(t *testing.T) {
		for _, query := range artistLibraryQueries {
			want, pagination, err := s.legacySearchArtistsOffset(ctx, query, 1, 3, 0, false)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.SearchSuggestions(ctx, query, 3)
			if err != nil || got.Artists.HasMore != pagination.HasMore || !reflect.DeepEqual(got.Artists.Items, want) {
				t.Errorf("建议框 %q：%+v，期望 %+v，错误 %v", query, got.Artists, want, err)
			}
			const size = 4
			for page, last := 1, false; !last; page++ {
				want, pagination, err := s.legacySearchArtistsOffset(ctx, query, page, size, (page-1)*size, true)
				if err != nil {
					t.Fatal(err)
				}
				got, err := s.Search(ctx, SearchParams{Type: "artists", Query: query, Page: page, PageSize: size})
				if err != nil || got.Pagination != pagination || !reflect.DeepEqual(got.Items, want) {
					t.Errorf("搜索页 %q 第 %d 页：%+v，期望 %+v %+v，错误 %v", query, page, got, want, pagination, err)
				}
				last = len(want) == 0
			}
		}
	})

	t.Run("search3 与专辑艺人索引", func(t *testing.T) {
		fields := func(items []ArtistSummary) []BrowseArtist {
			t.Helper()
			result, err := s.browseArtistFields(ctx, items)
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		all := fields(list(ArtistListParams{}))
		const size = 5
		for offset := 0; offset < len(all)+2*size; offset += size {
			page := BrowsePage{Limit: size, Offset: offset}
			got, err := s.BrowseSearch(ctx, BrowseSearchParams{Artists: page})
			if want := pageOf(all, page); err != nil || len(got.Artists) != len(want) || len(want) > 0 && !reflect.DeepEqual(got.Artists, want) {
				t.Errorf("空查询偏移 %d：%+v，期望 %+v，错误 %v", offset, got.Artists, want, err)
			}
			for _, query := range artistLibraryQueries {
				if strings.TrimSpace(query) == "" {
					continue
				}
				hits, _, err := s.legacySearchArtistsOffset(ctx, query, 1, size, offset, false)
				if err != nil {
					t.Fatal(err)
				}
				items := make([]ArtistSummary, len(hits))
				for i, hit := range hits {
					items[i] = hit.Artist
				}
				got, err := s.BrowseSearch(ctx, BrowseSearchParams{Query: query, Artists: page})
				if want := fields(items); err != nil || !reflect.DeepEqual(got.Artists, want) {
					t.Errorf("%q 偏移 %d：%+v，期望 %+v，错误 %v", query, offset, got.Artists, want, err)
				}
			}
		}
		index, err := s.BrowseArtists(ctx)
		if want := fields(list(ArtistListParams{Role: "album_artist"})); err != nil || len(want) < 6 || !reflect.DeepEqual(index.Artists, want) {
			t.Errorf("专辑艺人索引 %+v，期望 %+v，错误 %v", index.Artists, want, err)
		}
	})

	// 改前按 release_id 非空限定 release_artist，缓存只看角色。署名都由 artist_credits 抄入，约束不允许曲目级的 release_artist，两种写法等价。
	t.Run("曲目级不能署 release_artist", func(t *testing.T) {
		_, err := f.database.ExecContext(ctx, `INSERT INTO artist_credits(id,track_id,role,name_id,position,layer)
 SELECT gen_random_uuid(),track_id,'release_artist',name_id,99,layer FROM artist_credits WHERE track_id IS NOT NULL LIMIT 1`)
		var violation *pgconn.PgError
		if !errors.As(err, &violation) || violation.ConstraintName != "artist_credits_check1" {
			t.Errorf("写入曲目级 release_artist 得到 %v", err)
		}
	})
}

// artistCacheTest 在假时钟里用独立连接池运行 run：数据库读写期间时钟不走，等重建、等上限都不占真实时间。
func artistCacheTest(t *testing.T, f *placementFixture, run func(*testing.T, *Store, *queryTrace)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s, trace := newTracedStore(t, f)
		lifecycle, stop := context.WithCancel(t.Context())
		s.WithLifecycle(lifecycle)
		run(t, s, trace)
		// 已排定的重建立即以取消结束，然后才关连接池。
		stop()
		synctest.Wait()
	})
}

// 首次构建卡住时，只补计数的读取等满上限就改为现算；构建完成后直接用缓存。
func TestPostgreSQLArtistCountsComputedWhileFirstBuildRuns(t *testing.T) {
	f := newArtistLibraryFixture(t)
	want, pagination, err := f.store.legacySearchArtistsOffset(t.Context(), "歌手", 1, 5, 0, true)
	if err != nil || len(want) != 2 || want[0].Artist.TrackCount == 0 {
		t.Fatalf("参照 %+v，错误 %v", want, err)
	}
	artistCacheTest(t, f, func(t *testing.T, s *Store, trace *queryTrace) {
		release := make(chan struct{})
		trace.setIntercept(func(ctx context.Context, statement string) context.Context {
			if strings.Contains(statement, artistBuildStatement) {
				<-release
			}
			return ctx
		})
		check := func(name string, wait time.Duration) {
			t.Helper()
			for entry, read := range map[string]func() (any, any, error){
				"建议框": func() (any, any, error) {
					got, err := s.SearchSuggestions(t.Context(), "歌手", 5)
					return got.Artists.Items, want, err
				},
				"搜索页": func() (any, any, error) {
					got, err := s.Search(t.Context(), SearchParams{Type: "artists", Query: "歌手", Page: 1, PageSize: 5})
					if got.Pagination != pagination {
						t.Errorf("%s：搜索页分页 %+v，期望 %+v", name, got.Pagination, pagination)
					}
					return got.Items, want, err
				},
				"search3": func() (any, any, error) {
					got, err := s.BrowseSearch(t.Context(), BrowseSearchParams{Query: "歌手", Artists: BrowsePage{Limit: 5}})
					items := []ArtistSummary{}
					for _, artist := range got.Artists {
						items = append(items, artist.ArtistSummary)
					}
					return items, []ArtistSummary{want[0].Artist, want[1].Artist}, err
				},
			} {
				start := time.Now()
				got, want, err := read()
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s，%s：%+v，期望 %+v，错误 %v", name, entry, got, want, err)
				}
				if waited := time.Since(start); waited != wait {
					t.Errorf("%s，%s等了 %v，期望 %v", name, entry, waited, wait)
				}
			}
		}
		check("构建未完成", browseRefreshWait)
		// 请求自己取消时不再现算。
		cancelled, cancel := context.WithTimeout(t.Context(), browseRefreshWait/10)
		defer cancel()
		if _, err := s.SearchSuggestions(cancelled, "歌手", 5); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("取消的请求得到 %v", err)
		}
		close(release)
		check("构建完成", 0)
		if got := len(trace.matching(artistBuildStatement)); got != 1 {
			t.Errorf("构建了 %d 次，期望一次", got)
		}
	})
}

// 缓存落后时：成员与计数是旧的，已没有在场曲目的、刚重定向的艺人略去，缓存里没有的艺人现算；
// 专辑艺人索引报告落后的修订号，艺人缓存更新后随之重建。
func TestPostgreSQLArtistLibraryBehindWrites(t *testing.T) {
	f := newPlacementFixture(t)
	add := func(title, artist string) placementRelease {
		t.Helper()
		r, _ := f.albumBy(title, artist, artist, []string{artist}, nil)
		return r
	}
	first, second := add("专辑一", "Artist A"), add("专辑二", "Artist B")
	add("专辑三", "Artist C")
	publishArtistReadFixture(t, f)
	artistCacheTest(t, f, func(t *testing.T, s *Store, trace *queryTrace) {
		ctx := t.Context()
		describe := func(items []ArtistSummary) string {
			slices.SortFunc(items, func(a, b ArtistSummary) int { return cmp.Compare(a.Name, b.Name) })
			parts := []string{}
			for _, item := range items {
				parts = append(parts, fmt.Sprintf("%s %d/%d", item.Name, item.AlbumCount, item.TrackCount))
			}
			return strings.Join(parts, "，")
		}
		listed := func(name, want string, total int64) {
			t.Helper()
			got, err := s.ListArtists(ctx, ArtistListParams{Page: 1, PageSize: 10})
			if err != nil || got.Pagination.Total != total || describe(got.Items) != want {
				t.Errorf("%s：列表 %s，总数 %d；期望 %s，总数 %d，错误 %v", name, describe(got.Items), got.Pagination.Total, want, total, err)
			}
		}
		suggested := func(name, want string) {
			t.Helper()
			got, err := s.SearchSuggestions(ctx, "Artist", 10)
			items := []ArtistSummary{}
			for _, item := range got.Artists.Items {
				items = append(items, item.Artist)
			}
			if err != nil || describe(items) != want {
				t.Errorf("%s：建议框 %s，期望 %s，错误 %v", name, describe(items), want, err)
			}
		}
		// indexed 返回索引落后目录多少个修订号。
		indexed := func(name, want string) int64 {
			t.Helper()
			index, err := s.BrowseArtists(ctx)
			items := []ArtistSummary{}
			for _, artist := range index.Artists {
				items = append(items, artist.ArtistSummary)
			}
			if err != nil || describe(items) != want {
				t.Errorf("%s：索引 %s，期望 %s，错误 %v", name, describe(items), want, err)
			}
			latest, err := s.ArtistIndexRevision(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return latest - index.Revision
		}
		const before = "Artist A 1/1，Artist B 1/1，Artist C 1/1"
		listed("首次构建", before, 3)
		if behind := indexed("首次构建", before); behind != 0 {
			t.Errorf("最新的索引落后 %d", behind)
		}

		f.exec(`UPDATE tracks SET artist='Artist A' WHERE id=$1`, f.track(first, "新曲目", "present", 180))
		f.exec(`UPDATE tracks SET source_status='missing' WHERE medium_id=$1`, second.mediumID)
		add("专辑四", "Artist D")
		publishArtistReadFixture(t, f)
		s.browse.artistLibrary.Wait = time.Nanosecond
		listed("缓存落后", "Artist A 1/1，Artist C 1/1", 3)
		suggested("缓存落后", "Artist A 1/1，Artist C 1/1，Artist D 1/1")
		f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, f.artistNamed("Artist C"), f.artistNamed("Artist A"))
		listed("落后期间合并", "Artist A 1/1", 2)
		if got := len(trace.matching(artistBuildStatement)); got != 1 {
			t.Fatalf("还没等过重建就构建了 %d 次", got)
		}
		if behind := indexed("缓存落后", "Artist A 1/1"); behind <= 0 {
			t.Errorf("用旧计数建的索引应报告落后的修订号，实际落后 %d", behind)
		}

		s.browse.artistLibrary.Wait = browseRefreshWait
		const after = "Artist A 1/2，Artist D 1/1"
		if behind := indexed("缓存更新后", after); behind != 0 {
			t.Errorf("更新后的索引仍落后 %d", behind)
		}
		listed("缓存更新后", after, 2)
		suggested("缓存更新后", after)
		if got := len(trace.matching(artistBuildStatement)); got != 2 {
			t.Errorf("共构建 %d 次，期望两次", got)
		}
	})
}
