package app

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

// artistBuildTrace 数艺人计数的整库构建次数。
type artistBuildTrace struct{ builds atomic.Int32 }

func (p *artistBuildTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "SELECT uuid_send(p.artist_id),p.initial_group,c.albums") {
		p.builds.Add(1)
	}
	return ctx
}
func (*artistBuildTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// 收藏、评分艺人推进 indexes 修订号，不触发整库计数；曲目状态变化推进 catalog，触发一次。
func TestPostgreSQLArtistCountsIgnorePersonalWrites(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	ctx := t.Context()
	conn, err := f.app.database.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var cfg *pgx.ConnConfig
	if err := conn.Raw(func(raw any) error {
		cfg = raw.(*stdlib.Conn).Conn().Config()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	trace := &artistBuildTrace{}
	cfg.Tracer = trace
	traced := stdlib.OpenDB(*cfg)
	defer traced.Close()
	store := catalog.NewStore(traced)
	read := func(name string, artists int, builds int32) {
		t.Helper()
		list, err := store.ListArtists(ctx, catalog.ArtistListParams{Sort: "album_count", Page: 1, PageSize: 50})
		if err != nil || len(list.Items) != artists {
			t.Fatalf("%s：列表 %+v，错误 %v", name, list, err)
		}
		if _, err := store.BrowseArtists(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SearchSuggestions(ctx, "Atlas", 5); err != nil {
			t.Fatal(err)
		}
		if _, err := store.BrowseSearch(ctx, catalog.BrowseSearchParams{Artists: catalog.BrowsePage{Limit: 5}}); err != nil {
			t.Fatal(err)
		}
		if got := trace.builds.Load(); got != builds {
			t.Errorf("%s：构建了 %d 次，期望 %d 次", name, got, builds)
		}
	}
	revisions := func() (catalogRevision, indexes int64) {
		t.Helper()
		if err := f.app.database.QueryRow(`SELECT catalog,indexes FROM catalog_read_versions`).Scan(&catalogRevision, &indexes); err != nil {
			t.Fatal(err)
		}
		return catalogRevision, indexes
	}
	read("首次读取", 6, 1)
	catalogBefore, indexesBefore := revisions()
	atlas := f.artists["Atlas Collective"]
	requireSubsonicOK(t, requestSubsonic(f.app, http.MethodGet, "star", f.params("json", "artistId", atlas)))
	_, starred := revisions()
	read("收藏之后", 6, 1)
	putSubsonicBrowseRating(t, f, &f.admin, "artists", atlas, 4)
	catalogAfter, rated := revisions()
	read("评分之后", 6, 1)
	if catalogAfter != catalogBefore || starred <= indexesBefore || rated <= starred {
		t.Fatalf("收藏与评分应只推进 indexes：catalog %d→%d，indexes %d→%d→%d", catalogBefore, catalogAfter, indexesBefore, starred, rated)
	}
	mustExec(t, f.app, `UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks["Blue Song"])
	read("曲目缺失之后", 5, 2)
}

// 小曲库写入后，各入口的第一次读取就要拿到新的成员与计数。每个入口都单独在一次写入之后第一个读取。
func TestPostgreSQLArtistCountsReadAfterWrite(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	const cedar, zenith = "Cedar Band", "Zenith Group"
	web := func(query string) func() []string {
		return func() []string {
			var page catalog.ArtistPage[catalog.ArtistSummary]
			getJSON(t, f.app, &f.admin, "/api/v1/artists?page_size=50&"+query, &page)
			result := []string{}
			for _, item := range page.Items {
				result = append(result, fmt.Sprintf("%s %d/%d", item.Name, item.AlbumCount, item.TrackCount))
			}
			if int(page.Pagination.Total) != len(result) {
				t.Errorf("艺人列表 %s 总数 %d，列出 %d 位", query, page.Pagination.Total, len(result))
			}
			return result
		}
	}
	summaries := func(items []catalog.SearchArtistItem) []string {
		result := []string{}
		for _, item := range items {
			result = append(result, fmt.Sprintf("%s %d/%d", item.Artist.Name, item.Artist.AlbumCount, item.Artist.TrackCount))
		}
		return result
	}
	protocolArtists := func(items []protocol.Artist) []string {
		result := []string{}
		for _, item := range items {
			result = append(result, fmt.Sprintf("%s %d", item.Name, item.AlbumCount))
		}
		return result
	}
	indexed := func(indexes []protocol.ArtistIndex) []string {
		var all []protocol.Artist
		for _, index := range indexes {
			all = append(all, index.Artists...)
		}
		return protocolArtists(all)
	}
	search3 := func(query string) func() []string {
		return func() []string {
			return protocolArtists(subsonicBrowseResult[protocol.SearchResult](t, f, "json", "search3", "searchResult3", "query", query).Artists)
		}
	}
	entries := []struct {
		name string
		web  bool // 网页的摘要带曲目数，Subsonic 只有专辑数
		read func() []string
	}{
		{"艺人列表", true, web("sort=name")},
		{"按专辑数排序", true, web("sort=album_count")},
		{"艺人列表筛选", true, web("q=e")},
		{"建议框", true, func() []string {
			var got struct {
				Artists struct{ Items []catalog.SearchArtistItem }
			}
			getJSON(t, f.app, &f.admin, "/api/v1/search/suggestions?q=e&limit=8", &got)
			return summaries(got.Artists.Items)
		}},
		{"搜索页", true, func() []string {
			var got struct{ Items []catalog.SearchArtistItem }
			getJSON(t, f.app, &f.admin, "/api/v1/search?type=artists&q=e", &got)
			return summaries(got.Items)
		}},
		{"getArtists", false, func() []string {
			return indexed(subsonicBrowseResult[protocol.Artists](t, f, "json", "getArtists", "artists").Indexes)
		}},
		{"getIndexes", false, func() []string {
			return indexed(subsonicBrowseResult[protocol.Indexes](t, f, "json", "getIndexes", "indexes").Indexes)
		}},
		{"search3 空查询", false, search3("")},
		{"search3", false, search3("e")},
	}
	expect := func(name string, got []string, web bool, artist string, albums, tracks int) {
		t.Helper()
		want := fmt.Sprintf("%s %d", artist, albums)
		if web {
			want += fmt.Sprintf("/%d", tracks)
		}
		listed := slices.ContainsFunc(got, func(item string) bool { return strings.HasPrefix(item, artist+" ") })
		if albums == 0 && listed || albums > 0 && !slices.Contains(got, want) {
			t.Errorf("%s得到 %v，期望 %s", name, got, want)
		}
	}
	const setStatus = `UPDATE tracks SET source_status=$2 WHERE id=ANY($1::uuid[])`
	hidden := []string{f.tracks["Blue Song"], f.tracks["Finale"]}
	for _, entry := range entries {
		const atlas = "Atlas Collective"
		got := entry.read()
		expect(entry.name+"改前", got, entry.web, cedar, 1, 1)
		expect(entry.name+"改前", got, entry.web, atlas, 1, 4)
		mustExec(t, f.app, setStatus, hidden, "missing")
		got = entry.read()
		expect(entry.name+"曲目缺失后", got, entry.web, cedar, 0, 0)
		expect(entry.name+"曲目缺失后", got, entry.web, atlas, 1, 3)
		mustExec(t, f.app, setStatus, hidden, "present")
	}
	// 改标签重扫，专辑在两位艺人之间来回换，每次换一个入口第一个读取。
	for i, at := range []int{1, 3, 5, 7} {
		entry, to := entries[at], zenith
		if i%2 == 1 {
			to = cedar
		}
		writeSyntheticTrack(t, filepath.Join(f.app.allowedRoot, "subsonic-browse", "blue", "05.flac"), 5,
			"TITLE=Blue Song", "ALBUM="+subsonicBlue, "ARTIST="+to, "ALBUMARTIST="+to, "GENRE=Jazz", "DATE=2001",
			"DISCNUMBER=1", "TRACKNUMBER=1", fmt.Sprintf("COMMENT=%0*d", i+1, i))
		runScan(t, f.app, &f.admin)
		got := entry.read()
		if to == zenith {
			expect(entry.name+"改署名后", got, entry.web, zenith, 2, 2)
			expect(entry.name+"改署名后", got, entry.web, cedar, 0, 0)
		} else {
			expect(entry.name+"改署名后", got, entry.web, zenith, 1, 1)
			expect(entry.name+"改署名后", got, entry.web, cedar, 1, 1)
		}
		if at == 1 && got[0] != zenith+" 2/2" {
			t.Errorf("专辑最多的艺人应排第一：%v", got)
		}
	}
}
