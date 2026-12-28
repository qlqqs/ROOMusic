package catalog

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// newBrowseCompareFixture 建一个小而杂的曲库：同名专辑、多版本组、修正过的专辑名、缺年份、缺失曲目、多碟，
// 以及没有搜索投影的曲目。
func newBrowseCompareFixture(t *testing.T) *placementFixture {
	t.Helper()
	f := newPlacementFixture(t)
	genres := []string{"Rock", "Jazz", "古典", "ambient"}
	var first placementRelease
	var renamed []string
	for i := range 24 {
		title := []string{"The Same", "same", "Älbum 2", "album 10", "合成专辑", "!Odd"}[i%6]
		r := f.release(title)
		for j := range i%5 + 1 {
			f.track(r, fmt.Sprintf("Track %02d", (i*7+j*3)%19), "present", 180)
		}
		f.track(r, "缺失", "missing", 180)
		var year any
		if i%5 != 0 {
			year = 1990 + i%4
		}
		// 发行艺人与专辑艺人次序相反，两种标题排序用错艺人列会得到不同顺序。
		f.exec(`UPDATE releases SET genres=$2,year=$3,artist=$4,album_artist=$5,created_at=TIMESTAMPTZ '2020-01-01'+($6::int*INTERVAL '1 day') WHERE id=$1`,
			r.releaseID, []string{genres[i%4], genres[(i/4)%4]}, year, fmt.Sprintf("Artist %d", i%3), fmt.Sprintf("Owner %d", 9-i%4), i%7)
		switch {
		case i == 0:
			first = r
		case i == 9 || i == 10:
			f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, first.groupID, r.releaseID)
		case i%6 == 3:
			renamed = append(renamed, r.releaseID)
		}
		if i == 10 {
			f.exec(`UPDATE release_groups SET default_release_id=$1 WHERE id=$2`, r.releaseID, first.groupID)
		}
		if i == 13 {
			// 第二张碟排在前面，曲序不能按曲目 ID 或写入次序。
			second := placementRelease{releaseID: r.releaseID, mediumID: uuid.New()}
			f.exec(`UPDATE media SET position=2 WHERE id=$1`, r.mediumID)
			f.exec(`INSERT INTO media(id,release_id,position,title) VALUES($1::uuid,$2::uuid,1,'Medium')`, second.mediumID, r.releaseID)
			f.track(second, "碟一", "present", 180)
			f.track(second, "碟一之二", "present", 180)
		}
	}
	f.track(f.release("全部缺失"), "缺失", "missing", 180)
	publishArtistReadFixture(t, f)
	publishSearchFixture(t, f)
	// 发布之后才到的专辑没有搜索投影，也没有艺人署名，艺人排序退回发行上的文字。
	late := f.release("晚到")
	f.exec(`UPDATE releases SET genres=ARRAY['Rock'],year=1991 WHERE id=$1`, late.releaseID)
	f.track(late, "late b", "present", 180)
	f.track(late, "late a", "present", 180)
	testsupport.RefreshFieldLayers(t, f.database, late.releaseID)
	// Subsonic 按显示的专辑名排序，网页按发行标题排序，两者必须分别取键。
	for i, id := range renamed {
		f.exec(`UPDATE catalog_field_layers SET shown=false WHERE release_id=$1 AND track_id IS NULL AND field='album_title'`, id)
		f.exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,'album_title','synthetic','synthetic',1,to_jsonb($2::text),true,true)`, id, fmt.Sprintf("Zz 显示名 %d", 9-i))
	}
	return f
}

// 改前的写法原样留在用例里做参照：每次读取都对全库重算。缓存里的各种顺序、翻页和取样必须与它逐项一致。
func TestPostgreSQLBrowseCacheMatchesLegacyQueries(t *testing.T) {
	f := newBrowseCompareFixture(t)
	ctx, s := t.Context(), f.store
	legacy := func(query string, args ...any) []string {
		t.Helper()
		got, err := s.artistIDs(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	same := func(name string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s：\n得到 %v\n期望 %v", name, got, want)
		}
	}
	const title = `catalog_list_sort_key(r.title) COLLATE "C",r.group_id`
	groups := func(rest string) []string {
		t.Helper()
		return legacy("WITH " + browseReleases + " SELECT r.group_id::text FROM representatives r " + rest)
	}
	allGroups := groups("ORDER BY " + title)
	if len(allGroups) != 23 {
		t.Fatalf("夹具有 %d 个可见组", len(allGroups))
	}

	t.Run("专辑顺序与翻页", func(t *testing.T) {
		from, to := 1990, 1992
		artist := `LEFT JOIN LATERAL (SELECT p.list_sort_key FROM artist_effective_credits c JOIN artist_profiles p ON p.artist_id=c.artist_id
 WHERE c.release_id=r.id AND c.role IN ('album_artist','release_artist') AND ` + releasesql.ArtistRefsReady + `
 ORDER BY (c.role='album_artist') DESC,c.position,c.artist_id LIMIT 1) a ON true
 ORDER BY coalesce(a.list_sort_key,catalog_list_sort_key(r.artist)) COLLATE "C",`
		for _, tc := range []struct {
			name string
			p    BrowseAlbumParams
			want []string
		}{
			{"标题", BrowseAlbumParams{}, allGroups},
			{"最新", BrowseAlbumParams{Sort: BrowseAlbumSortNewest}, groups("ORDER BY r.added_at DESC,r.group_id DESC")},
			{"艺人", BrowseAlbumParams{Sort: BrowseAlbumSortArtist}, groups(artist + title)},
			{"流派", BrowseAlbumParams{Sort: BrowseAlbumSortGenre, Genre: "Rock"}, groups("WHERE 'Rock'=ANY(r.genres) ORDER BY " + title)},
			{"年份升序", BrowseAlbumParams{Sort: BrowseAlbumSortYear, FromYear: &from, ToYear: &to}, groups("WHERE r.year BETWEEN 1990 AND 1992 ORDER BY r.year," + title)},
			{"年份降序", BrowseAlbumParams{Sort: BrowseAlbumSortYear, FromYear: &to, ToYear: &from}, groups("WHERE r.year BETWEEN 1990 AND 1992 ORDER BY r.year DESC," + title)},
		} {
			if len(tc.want) < 6 || tc.name != "标题" && slices.Equal(tc.want, allGroups) {
				t.Fatalf("%s的参照不足以区分顺序：%v", tc.name, tc.want)
			}
			var got []string
			for offset := 0; offset < len(tc.want)+10; offset += 5 {
				tc.p.BrowsePage = BrowsePage{Limit: 5, Offset: offset}
				page, err := s.browseAlbumIDs(ctx, tc.p)
				if err != nil {
					t.Fatal(tc.name, err)
				}
				same(fmt.Sprintf("%s偏移 %d", tc.name, offset), page, pageOf(tc.want, tc.p.BrowsePage))
				got = append(got, page...)
			}
			same(tc.name, got, tc.want)
		}
		var want []string
		for _, at := range samplePositions(len(allGroups), 3, 9, 42) {
			want = append(want, allGroups[at])
		}
		got, err := s.browseAlbumIDs(ctx, BrowseAlbumParams{BrowsePage: BrowsePage{Limit: 9, Offset: 3}, Sort: BrowseAlbumSortRandom, Seed: 42})
		if err != nil {
			t.Fatal(err)
		}
		same("随机专辑", got, want)
	})

	t.Run("流派计数", func(t *testing.T) {
		rows, err := f.database.QueryContext(ctx, "WITH "+browseReleases+`
 SELECT g,count(*),sum((SELECT count(*) FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='present'))
 FROM representatives r CROSS JOIN LATERAL (SELECT DISTINCT unnest(r.genres) g) g GROUP BY g ORDER BY lower(g) COLLATE "C",g COLLATE "C"`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var want []GenreCount
		for rows.Next() {
			var g GenreCount
			if err := rows.Scan(&g.Name, &g.AlbumCount, &g.SongCount); err != nil {
				t.Fatal(err)
			}
			want = append(want, g)
		}
		got, err := s.ListGenres(ctx)
		if err := errors.Join(err, rows.Err()); err != nil || !slices.Equal(got, want) {
			t.Fatalf("流派 %+v，期望 %+v，错误 %v", got, want, err)
		}
	})

	t.Run("随机歌曲", func(t *testing.T) {
		from, to := 1991, 1992
		for name, p := range map[string]RandomTrackParams{
			"全库":    {},
			"流派":    {Genre: "Rock"},
			"起始年份":  {FromYear: &from},
			"流派与年份": {Genre: "Jazz", FromYear: &from, ToYear: &to},
		} {
			candidates := legacy("WITH "+browseReleases+` SELECT t.id::text FROM representatives r JOIN media m ON m.release_id=r.id
 JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 WHERE ($1='' OR $1=ANY(r.genres)) AND ($2::int IS NULL OR r.year>=$2) AND ($3::int IS NULL OR r.year<=$3) ORDER BY `+title+`,t.id`,
				p.Genre, p.FromYear, p.ToYear)
			for _, seed := range []int64{1, 42} {
				p.Limit, p.Seed = 7, seed
				var want []string
				for _, at := range samplePositions(len(candidates), 0, p.Limit, p.Seed) {
					want = append(want, candidates[at])
				}
				if len(want) != p.Limit {
					t.Fatalf("%s只有 %d 首候选", name, len(candidates))
				}
				got, err := s.RandomTracks(ctx, p)
				if err != nil {
					t.Fatal(name, err)
				}
				same(name, browseTrackIDs(got), want)
			}
		}
	})

	t.Run("按流派取歌", func(t *testing.T) {
		releases := legacy("WITH " + browseReleases + ` SELECT r.id::text FROM representatives r WHERE 'Jazz'=ANY(r.genres) ORDER BY ` + title)
		all := legacy(`SELECT t.id::text FROM unnest($1::uuid[]) WITH ORDINALITY AS r(id,ord)
 JOIN media m ON m.release_id=r.id JOIN track_effective t ON t.medium_id=m.id AND t.source_status='present'
 ORDER BY r.ord,m.position,m.id,COALESCE(t.sort_position,t.position),t.id`, releases)
		if len(releases) < 5 || len(all) < 12 {
			t.Fatalf("夹具只有 %d 个发行、%d 首", len(releases), len(all))
		}
		for _, limit := range []int{0, 1, 4, 9, 500} {
			for offset := range len(all) + 3 {
				page := BrowsePage{Limit: limit, Offset: offset}
				items, err := s.SongsByGenre(ctx, "Jazz", page)
				if err != nil || items == nil {
					t.Fatal(page, items, err)
				}
				same(fmt.Sprintf("流派 %+v", page), browseTrackIDs(items), pageOf(all, page))
			}
		}
	})

	t.Run("search3 空查询三栏", func(t *testing.T) {
		representatives := legacy("WITH " + browseReleases + " SELECT id::text FROM representatives")
		projected := legacy(`SELECT s.subject_id::text FROM catalog_projection_subject_state s WHERE s.subject_kind='track' AND EXISTS(
 SELECT FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=s.subject_id AND t.source_status='present' AND m.release_id=ANY($1::uuid[]) OFFSET 0)
 ORDER BY left(s.search_title,128) COLLATE "C",s.search_title COLLATE "C",s.subject_id`, representatives)
		tail := legacy(`SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present' AND m.release_id=ANY($1::uuid[])
 AND NOT EXISTS (SELECT FROM catalog_projection_subject_state s WHERE s.subject_kind='track' AND s.subject_id=t.id) ORDER BY t.id`, representatives)
		if len(projected) < 40 || len(tail) != 2 {
			t.Fatalf("有投影 %d 首，没有投影 %d 首", len(projected), len(tail))
		}
		songs := append(projected, tail...)
		artists := legacy(selectedArtistsCTE()+` SELECT id::text FROM selected ORDER BY CASE initial_group WHEN 'kana' THEN 'ZZ' WHEN '#' THEN 'ZZZ' ELSE initial_group END COLLATE "C",sort_key COLLATE "C",id`, "", "", "")
		if len(artists) < 5 {
			t.Fatalf("夹具只有 %d 位艺人", len(artists))
		}
		for offset := 0; offset < len(songs)+14; offset += 7 {
			page := BrowsePage{Limit: 7, Offset: offset}
			got, err := s.BrowseSearch(ctx, BrowseSearchParams{Artists: page, Albums: page, Songs: page})
			if err != nil {
				t.Fatal(err)
			}
			var artistIDs, albumIDs []string
			for _, a := range got.Artists {
				artistIDs = append(artistIDs, a.ID)
			}
			for _, a := range got.Albums {
				albumIDs = append(albumIDs, a.ID)
			}
			same(fmt.Sprintf("艺人栏偏移 %d", offset), artistIDs, pageOf(artists, page))
			same(fmt.Sprintf("专辑栏偏移 %d", offset), albumIDs, pageOf(allGroups, page))
			same(fmt.Sprintf("歌曲栏偏移 %d", offset), browseTrackIDs(got.Songs), pageOf(songs, page))
		}
	})

	t.Run("网页专辑页与最近新增", func(t *testing.T) {
		titles, err := s.listReleaseGroupsLegacy(ctx, ListParams{Page: 1, PageSize: 100})
		if err != nil {
			t.Fatal(err)
		}
		var byWebTitle []string
		for _, item := range titles.Items {
			byWebTitle = append(byWebTitle, item.ID)
		}
		if slices.Equal(byWebTitle, allGroups) {
			t.Fatal("夹具里网页与 Subsonic 的标题顺序相同，区分不出排序键")
		}
		for _, sort := range []ReleaseGroupSort{"", ReleaseGroupSortTitle, ReleaseGroupSortAddedAtDesc} {
			for _, size := range []int{1, 5, 48} {
				for page := 1; (page-2)*size < len(allGroups); page++ {
					params := ListParams{Sort: sort, Page: page, PageSize: size}
					want, err := s.listReleaseGroupsLegacy(ctx, params)
					if err != nil {
						t.Fatal(err)
					}
					got, err := s.ListReleaseGroups(ctx, params)
					if err != nil || got.Total != int64(len(allGroups)) || !reflect.DeepEqual(got, want) {
						t.Errorf("排序 %q 每页 %d 第 %d 页，错误 %v：\n得到 %+v\n期望 %+v", sort, size, page, err, got, want)
					}
				}
			}
		}
		rows, err := f.database.QueryContext(ctx, "WITH "+releaseGroupRankedCTE(false)+" SELECT "+releaseGroupSummaryProjection+
			" FROM ranked JOIN "+releasesql.ReleaseSource+" ON releases.id = ranked.id"+releasesql.ReleaseSummaryArtworkJoin+
			" WHERE ranked.member_rank = 1 ORDER BY ranked.added_at DESC, ranked.group_id DESC LIMIT 8")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var want []ReleaseGroupSummary
		for rows.Next() {
			item, err := scanReleaseGroupSummary(rows)
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, item)
		}
		got, err := s.ListRecentlyAddedReleaseGroups(ctx)
		if err := errors.Join(err, rows.Err()); err != nil || len(got) != 8 || !reflect.DeepEqual(got, want) {
			t.Errorf("最近新增，错误 %v：\n得到 %+v\n期望 %+v", err, got, want)
		}
	})

	t.Run("专辑艺人索引", func(t *testing.T) {
		want, err := s.browseArtistPage(ctx, "album_artist", nil)
		if err != nil {
			t.Fatal(err)
		}
		index, err := s.BrowseArtists(ctx)
		if err != nil || len(want) < 3 || !reflect.DeepEqual(index.Artists, want) {
			t.Errorf("艺人索引，错误 %v：\n得到 %+v\n期望 %+v", err, index.Artists, want)
		}
		if revision, err := s.ArtistIndexRevision(ctx); err != nil || index.Revision != revision {
			t.Errorf("索引修订号 %d，目录 %d，错误 %v", index.Revision, revision, err)
		}
	})
}

func browseTrackIDs(tracks []BrowseTrack) []string {
	ids := make([]string, len(tracks))
	for i, track := range tracks {
		ids[i] = track.TrackID
	}
	return ids
}

// 重建赶不上等待上限的大曲库：写后读立即返回旧缓存，后台重建完成后的下一次请求拿到新数据。
func TestPostgreSQLBrowseCacheSlowRebuildServesStale(t *testing.T) {
	f := newPlacementFixture(t)
	ctx, s := t.Context(), f.store
	add := func(title string, year int) placementRelease {
		r := f.release(title)
		f.exec(`UPDATE releases SET created_at=make_timestamptz($2,1,1,0,0,0) WHERE id=$1`, r.releaseID, year)
		f.track(r, title, "present", 180)
		return r
	}
	first, second := add("甲", 2020), add("乙", 2021)
	publishArtistReadFixture(t, f)
	newest := func() []string {
		t.Helper()
		page, err := s.ListReleaseGroups(ctx, ListParams{Sort: ReleaseGroupSortAddedAtDesc, Page: 1, PageSize: 10})
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{fmt.Sprint(page.Total)}
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		return ids
	}
	if got := newest(); !slices.Equal(got, []string{"2", second.groupID, first.groupID}) {
		t.Fatalf("首次构建得到 %v", got)
	}
	artists, err := s.BrowseArtists(ctx)
	if err != nil {
		t.Fatal(err)
	}
	third := add("丙", 2022)
	publishArtistReadFixture(t, f)
	f.exec(`UPDATE tracks SET source_status='missing' WHERE medium_id=$1`, second.mediumID)

	// 艺人索引落后时给出的是它自己的修订号，getIndexes 才知道下次还要重新比对。
	s.browse.artists.mu.Lock()
	s.browse.artists.cost, s.browse.artists.finished = 10*time.Second, time.Now().Add(-time.Hour)
	s.browse.artists.mu.Unlock()
	if latest, err := s.ArtistIndexRevision(ctx); err != nil || latest <= artists.Revision {
		t.Fatalf("写入后艺人修订号 %d，之前 %d，错误 %v", latest, artists.Revision, err)
	}
	if stale, err := s.BrowseArtists(ctx); err != nil || !reflect.DeepEqual(stale, artists) {
		t.Errorf("来不及重建时艺人索引 %+v，期望旧索引 %+v，错误 %v", stale, artists, err)
	}

	cache := &s.browse.library
	cache.mu.Lock()
	cache.cost, cache.finished = 10*time.Second, time.Now().Add(-time.Hour)
	cache.mu.Unlock()
	start := time.Now()
	// 顺序和总数来自旧缓存，已不可见的专辑在补摘要时略去。
	if got := newest(); !slices.Equal(got, []string{"2", first.groupID}) {
		t.Fatalf("来不及重建时得到 %v", got)
	}
	if waited := time.Since(start); waited >= browseRefreshWait {
		t.Errorf("估计赶不上仍等了 %v", waited)
	}
	cache.mu.Lock()
	flight := cache.flight
	cache.mu.Unlock()
	if flight != nil {
		select {
		case <-flight.done:
		case <-time.After(30 * time.Second):
			t.Fatal("后台重建没有完成")
		}
	}
	if got := newest(); !slices.Equal(got, []string{"2", third.groupID, first.groupID}) {
		t.Fatalf("后台重建后得到 %v", got)
	}
}
