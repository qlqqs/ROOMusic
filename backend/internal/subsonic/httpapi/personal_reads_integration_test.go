package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

// favorites 收藏前若干张专辑和曲目，以及 artists 个艺人；末尾五个艺人并入最前面五个，合并后剩 artists-5 个。
// 收藏时间分段相同，同一时间内按 ID 排序；评分只覆盖一部分条目。
func (f *personalReadsFixture) favorites(artists, albums, tracks int) {
	f.t.Helper()
	artist, group, release := fixtureIDExpr(artistKind, "i"), fixtureIDExpr(groupKind, "i"), fixtureIDExpr(releaseKind, "i")
	track := fixtureIDExpr(trackKind, "i")
	const at = `'2026-11-01T00:00:00.123456Z'::timestamptz+(i*31%400)*interval '1 minute'`
	user := f.member.ID
	f.exec(`INSERT INTO artists(id,initial_name) SELECT `+artist+`,'艺人 '||i FROM generate_series(1,$1::int) i`, artists)
	f.exec(`INSERT INTO artist_profiles(artist_id,auto_display_name,effective_display_name,sort_key,initial_group,version)
 SELECT `+artist+`,'艺人 '||i,'艺人 '||i,'艺人 '||i,'#',1 FROM generate_series(1,$1::int) i`, artists)
	// 前 60 个艺人有专辑署名，摘要里才有专辑数，专辑也才带艺人引用。
	f.exec(`WITH source AS (SELECT i,` + artist + ` AS artist,` + release + ` AS release,gen_random_uuid() AS key_id,gen_random_uuid() AS name_id,gen_random_uuid() AS credit_id,
 sha256(convert_to('艺人 '||i,'UTF8')) AS hash FROM generate_series(1,60) i),
 keys AS (INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id) SELECT key_id,1,'艺人 '||i,hash,artist FROM source),
 names AS (INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin) SELECT name_id,key_id,'艺人 '||i,hash,'scan' FROM source),
 credits AS (INSERT INTO artist_credits(id,release_id,role,name_id,position,layer) SELECT credit_id,release,'album_artist',name_id,1,'scan' FROM source)
 INSERT INTO artist_effective_credits(credit_id,release_id,role,name_id,artist_id,position) SELECT credit_id,release,'album_artist',name_id,artist,1 FROM source`)
	f.artistsReady()

	f.exec(`INSERT INTO personal_favorite_state(user_id,revision) VALUES($1,9)`, user)
	f.exec(`INSERT INTO artist_favorites(user_id,artist_id,resolved_artist_id,created_at) SELECT $1,`+artist+`,`+artist+`,`+at+` FROM generate_series(1,$2::int) i`, user, artists)
	f.exec(`INSERT INTO favorite_albums(user_id,group_id,created_at,saved_title,saved_artist)
 SELECT $1,`+group+`,`+at+`,CASE WHEN i%80=0 THEN '' ELSE '保存的标题 '||i END,'保存的艺人' FROM generate_series(1,$2::int) i`, user, albums)
	f.exec(`INSERT INTO favorite_tracks(user_id,track_id,created_at) SELECT $1,`+track+`,`+at+` FROM generate_series(1,$2::int) i`, user, tracks)
	f.exec(`INSERT INTO rating_artists(user_id,artist_id,resolved_artist_id,rating,rated_at) SELECT $1,`+artist+`,`+artist+`,1+i%5,`+at+` FROM generate_series(1,$2::int) i WHERE i%3=0 OR i>$2::int-5`, user, artists)
	f.exec(`INSERT INTO rating_albums(user_id,group_id,rating) SELECT $1,`+group+`,1+i%5 FROM generate_series(1,$2::int) i WHERE i%4=0`, user, albums)
	f.exec(`INSERT INTO rating_tracks(user_id,track_id,rating) SELECT $1,`+track+`,1+i%5 FROM generate_series(1,$2::int) i WHERE i%6=0`, user, tracks)

	// 合并的艺人里，前三个的原锚点收藏更晚，后两个更早。
	mapping := map[string]string{}
	for i := range 5 {
		source, target := fixtureID(artistKind, artists-4+i), fixtureID(artistKind, 1+i)
		mapping[source] = target
		sourceAt := mergedLatest
		if i >= 3 {
			sourceAt = mergedEarliest
		}
		f.exec(`UPDATE artist_favorites SET created_at=$2 WHERE artist_id=$1`, source, sourceAt)
		f.exec(`UPDATE artist_favorites SET created_at=$2 WHERE artist_id=$1`, target, mergedMiddle)
	}
	ctx := f.t.Context()
	tx, err := f.database.BeginTx(ctx, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	if err := catalog.AcquireArtistWriteGate(ctx, tx); err != nil {
		f.t.Fatal(err)
	}
	for _, source := range slices.Sorted(maps.Keys(mapping)) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, source, mapping[source]); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := personal.RefreshArtistResolution(ctx, tx, mapping); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
}

var (
	mergedEarliest = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	mergedMiddle   = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	mergedLatest   = time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
)

// 收藏跨过 1,000 条的分批边界，响应与逐页读取逐字节相同，全部语句在同一个只读事务里。
func TestPostgreSQLSubsonicStarred2MatchesPagedReads(t *testing.T) {
	f := newPersonalReadsFixture(t)
	f.library(1200, 3)
	f.favorites(255, 1200, 2500)
	response, current, legacy := f.requireSameResponse(f.request(f.member), f.handlers.getStarred2, f.handlers.legacyStarred2, "json", "xml")

	starred := response.Starred2
	if starred == nil || len(starred.Artists) != 250 || len(starred.Albums) != 1200 || len(starred.Songs) != 2500 {
		t.Fatalf("收藏数量不符，错误为 %+v", response.Error)
	}
	artistTimes, unavailable, missing, rated := map[string]string{}, 0, 0, 0
	for i, artist := range starred.Artists {
		artistTimes[artist.ID] = artist.Starred
		if artist.UserRating != nil {
			rated++
		}
		if i > 0 && artist.Starred > starred.Artists[i-1].Starred {
			t.Fatalf("第 %d 个艺人的收藏时间晚于前一个", i+1)
		}
	}
	for i := range 5 {
		want := mergedLatest
		if i >= 3 {
			want = mergedMiddle
		}
		if got := artistTimes[fixtureID(artistKind, 1+i)]; got != want.Format(time.RFC3339Nano) {
			t.Errorf("第 %d 个合并艺人的收藏时间为 %s，期望最新的 %s", i+1, got, want.Format(time.RFC3339Nano))
		}
		if _, ok := artistTimes[fixtureID(artistKind, 251+i)]; ok {
			t.Errorf("已并入的第 %d 个艺人仍单独列出", 251+i)
		}
	}
	for _, album := range starred.Albums {
		if album.SongCount == 0 {
			unavailable++
		}
	}
	for _, song := range starred.Songs {
		if song.Suffix == "" {
			missing++
		}
	}
	if unavailable != 30 || missing == 0 || rated == 0 {
		t.Fatalf("夹具没有覆盖不可用专辑（%d）、缺失曲目（%d）或艺人评分（%d）", unavailable, missing, rated)
	}

	if current.count(beginStatement) != 1 || !strings.HasPrefix(current.statements[0].sql, beginStatement) ||
		current.statements[len(current.statements)-1].sql != "commit" {
		t.Errorf("收藏应在一个只读事务里读完，实际开始了 %d 个事务", current.count(beginStatement))
	}
	if !strings.Contains(current.statements[0].sql, "repeatable read read only") {
		t.Errorf("事务应为只读快照：%s", current.statements[0].sql)
	}
	if groups, tracks := current.count(groupSummariesStatement), current.count(trackSummariesStatement); groups != 2 || tracks != 3 {
		t.Errorf("1,200 张专辑、2,500 首曲目应分别读 2 批、3 批摘要，实际 %d、%d", groups, tracks)
	}
	if len(current.statements)*5 > len(legacy.statements) {
		t.Errorf("语句数由 %d 变为 %d，没有显著减少", len(legacy.statements), len(current.statements))
	}
	t.Logf("事务 %d → %d，语句 %d → %d", legacy.count(beginStatement), current.count(beginStatement), len(legacy.statements), len(current.statements))
}

// 没有收藏时三栏都是空数组；艺人投影重建中与分页读取一样返回通用错误，不冒充空列表。
func TestPostgreSQLSubsonicStarred2EmptyAndPreparing(t *testing.T) {
	f := newPersonalReadsFixture(t)
	preparing, _, _ := f.requireSameResponse(f.request(f.member), f.handlers.getStarred2, f.handlers.legacyStarred2, "json")
	if preparing.Error == nil || preparing.Error.Code != protocol.General {
		t.Fatalf("艺人投影重建中应返回错误 0：%+v", preparing)
	}
	f.artistsReady()
	empty, _, _ := f.requireSameResponse(f.request(f.member), f.handlers.getStarred2, f.handlers.legacyStarred2, "json", "xml")
	if body := f.encode("json", empty); !strings.Contains(body, `"starred2":{"artist":[],"album":[],"song":[]}`) {
		t.Fatalf("空收藏应是三个空数组：%s", body)
	}
}

// 曲目全部缺失的收藏专辑沿用收藏时保存的标题，保存的标题为空时与网页收藏页同一句占位；可用专辑的输出不变。
func TestPostgreSQLSubsonicStarredUnavailableAlbumNames(t *testing.T) {
	f := newPersonalReadsFixture(t)
	f.library(3, 2)
	f.artistsReady()
	saved, untitled, present := fixtureID(groupKind, 1), fixtureID(groupKind, 2), fixtureID(groupKind, 3)
	for _, id := range []string{saved, untitled, present} {
		if response := f.handlers.star(f.request(f.member, "albumId", id)); response.Error != nil {
			t.Fatalf("收藏专辑：%+v", response.Error)
		}
	}
	// 按客户端收到的 JSON 核对，两个接口的专辑都以 ID 为键。
	read := func(name string, handle func(*http.Request) protocol.Response) map[string]map[string]any {
		t.Helper()
		var body struct {
			Response map[string]json.RawMessage `json:"subsonic-response"`
		}
		var starred struct {
			Albums []map[string]any `json:"album"`
		}
		encoded := f.encode("json", handle(f.request(f.member)))
		if err := json.Unmarshal([]byte(encoded), &body); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body.Response[name], &starred); err != nil {
			t.Fatalf("%s 响应 %s：%v", name, encoded, err)
		}
		albums := map[string]map[string]any{}
		for _, album := range starred.Albums {
			albums[album["id"].(string)] = album
		}
		if len(albums) != 3 {
			t.Fatalf("%s 列出 %d 张专辑，期望 3 张：%s", name, len(albums), encoded)
		}
		return albums
	}
	endpoints := map[string]func(*http.Request) protocol.Response{"starred2": f.handlers.getStarred2, "starred": f.handlers.getStarred}
	before := map[string]map[string]map[string]any{}
	for name, handle := range endpoints {
		before[name] = read(name, handle)
	}

	// 收藏之后改名，区分保存的标题与现在的标题。
	f.exec(`UPDATE releases SET title='改名后的专辑' WHERE id=$1`, fixtureID(releaseKind, 1))
	testsupport.RefreshFieldLayers(t, f.database, fixtureID(releaseKind, 1))
	f.exec(`UPDATE favorite_albums SET saved_title='' WHERE group_id=$1`, untitled)
	f.exec(`UPDATE tracks SET source_status='missing' WHERE id=ANY($1::text[]::uuid[])`, libraryTracks(1, 4))

	page, err := f.handlers.browse.Personal.FavoriteAlbums(t.Context(), f.member.ID, personal.Page{Number: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	web := map[string]personal.PersonalAlbum{}
	for _, item := range page.Items {
		web[item.Album.GroupID] = item.Album
	}
	for name, handle := range endpoints {
		after := read(name, handle)
		for id, want := range map[string]string{saved: "专辑 1", untitled: "暂时不可用的专辑"} {
			if web[id].Available || web[id].Title != want {
				t.Fatalf("网页收藏页的专辑为 %+v，期望不可用、标题 %q", web[id], want)
			}
			if album := after[id]; album["name"] != want || album["sortName"] != want || album["songCount"] != 0.0 {
				t.Errorf("%s 的不可用专辑为 %v，期望 name、sortName 为 %q", name, album, want)
			}
		}
		if before[name][present]["name"] != "专辑 3" || !reflect.DeepEqual(after[present], before[name][present]) {
			t.Errorf("%s 的可用专辑由 %v 变为 %v", name, before[name][present], after[present])
		}
	}
}

func libraryTracks(from, count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fixtureID(trackKind, from+i)
	}
	return ids
}

func TestPostgreSQLSubsonicPlaylistsMatchPagedReads(t *testing.T) {
	f := newPersonalReadsFixture(t)
	f.library(80, 5)
	base := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	seed := func(count int) *personalReadsFixture {
		t.Helper()
		// 每组用各自的用户；相邻两个歌单的修改时间相同，同一时间内按 ID 排序。
		member := *f
		member.member = f.user()
		for i := range count {
			tracks := libraryTracks(1+i*7%200, i*13%60)
			member.playlist(member.member, fmt.Sprintf("歌单 %d", i), base.Add(time.Duration(i/2)*time.Minute), tracks)
		}
		return &member
	}
	check := func(member *personalReadsFixture, count, batches int) ([]protocol.Playlist, *statementTrace) {
		t.Helper()
		response, current, legacy := member.requireSameResponse(member.request(member.member), f.handlers.getPlaylists, f.handlers.legacyPlaylists, "json", "xml")
		if response.Playlists == nil || len(response.Playlists.Items) != count {
			t.Fatalf("歌单数量不符，期望 %d：%+v", count, response.Error)
		}
		// 状态一条，统计每批一条，加上事务的开始与提交。
		if current.count(beginStatement) != 1 || current.count(playlistStatsStatement) != batches || len(current.statements) != 3+batches {
			t.Errorf("%d 个歌单用了 %d 个事务、%d 批统计、共 %d 条语句", count, current.count(beginStatement), current.count(playlistStatsStatement), len(current.statements))
		}
		if got := current.count(groupSummariesStatement); got != 0 {
			t.Errorf("歌单列表读了 %d 次组摘要", got)
		}
		t.Logf("%d 个歌单：事务 %d → %d，语句 %d → %d", count, legacy.count(beginStatement), current.count(beginStatement), len(legacy.statements), len(current.statements))
		return response.Playlists.Items, legacy
	}

	t.Run("四十五个", func(t *testing.T) {
		member := seed(44)
		system := member.playlist(member.member, "每日推荐", base.Add(-time.Hour), libraryTracks(30, 20))
		f.exec(`UPDATE personal_playlists SET system_kind='daily_mix' WHERE id=$1`, system)
		items, legacy := check(member, 45, 1)
		if items[0].ID != system || !items[0].Readonly || items[0].ValidUntil == "" {
			t.Errorf("系统歌单应排在最前：%+v", items[0])
		}
		if !slices.ContainsFunc(items, func(p protocol.Playlist) bool { return p.SongCount == 0 && p.Duration == 0 }) {
			t.Error("夹具没有空歌单")
		}
		if legacy.count(groupSummariesStatement) == 0 {
			t.Error("参照写法没有读组摘要，语句片段已失效")
		}
	})
	t.Run("跨过统计分批", func(t *testing.T) { check(seed(201), 201, 2) })
	t.Run("没有歌单", func(t *testing.T) { check(seed(0), 0, 0) })

	// 改前一页只有一个歌单时另走单歌单统计；这两种数量下它的时长都要与列表聚合相同。
	// 四首曲目依次为在场、未知时长、缺失、在场，时长 106.5、未知、137.25、138.5。
	mixed := []string{fixtureID(trackKind, 6), fixtureID(trackKind, 7), fixtureID(trackKind, 37), fixtureID(trackKind, 38)}
	for _, count := range []int{1, 21} {
		t.Run(fmt.Sprintf("单歌单统计 %d", count), func(t *testing.T) {
			member := seed(count - 1)
			last := member.playlist(member.member, "最后一页", base.Add(-time.Hour), mixed)
			items, legacy := check(member, count, 1)
			if got := items[count-1]; got.ID != last || got.SongCount != 4 || got.Duration != 382 {
				t.Errorf("最后一页的歌单为 %+v，期望 4 首、382 秒", got)
			}
			if legacy.count("COUNT(*) FILTER (WHERE t.source_status='missing')") != 1 {
				t.Error("参照写法没有走单歌单统计")
			}
		})
	}
}

func TestPostgreSQLSubsonicPlaylistDetailMatchesPreviousReads(t *testing.T) {
	f := newPersonalReadsFixture(t)
	f.library(80, 5)
	f.artistsReady()
	// 倒序，跨过一张全部缺失的专辑（第 196–200 首）和零散缺失的曲目。
	tracks := libraryTracks(150, 80)
	slices.Reverse(tracks)
	f.exec(`INSERT INTO rating_tracks(user_id,track_id,rating) SELECT $1,x,4 FROM unnest($2::text[]::uuid[]) x`, f.member.ID, tracks[:30])
	f.exec(`INSERT INTO favorite_tracks(user_id,track_id,created_at) SELECT $1,x,'2026-11-02T00:00:00Z' FROM unnest($2::text[]::uuid[]) x`, f.member.ID, tracks[20:50])
	id := f.playlist(f.member, "含缺失曲目", time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC), tracks)
	response, current, legacy := f.requireSameResponse(f.request(f.member, "id", id), f.handlers.getPlaylist, f.handlers.legacyPlaylist, "json", "xml")
	var got []string
	missing := 0
	for _, song := range response.Playlist.Entries {
		got = append(got, song.ID)
		if song.Suffix == "" {
			missing++
			if song.Size != nil || song.ContentType != "" {
				t.Errorf("缺失曲目带有文件信息：%+v", song)
			}
		}
	}
	if !slices.Equal(got, tracks) || missing < 5 {
		t.Fatalf("曲序不符，或夹具只有 %d 首缺失曲目", missing)
	}
	if now, before := current.count(trackSummariesStatement), legacy.count(trackSummariesStatement); now != 1 || before != 2 {
		t.Errorf("曲目摘要读取由 %d 次变为 %d 次，期望由 2 次变为 1 次", before, now)
	}

	// 歌单表不允许重复条目，重复与跨批的次序在共用的读取方法上核对。
	repeated := slices.Concat(tracks, tracks, slices.Repeat(tracks[20:60], 25))
	r := f.request(f.member)
	want, err := f.handlers.legacyOrderedTracks(r, repeated)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := personal.LoadBrowseTracks(r.Context(), f.handlers.browse.Catalog, repeated)
	if err != nil || len(loaded) != len(repeated) || !reflect.DeepEqual(loaded, want) {
		t.Fatalf("%d 条含重复的引用读出 %d 首，与改前不同：%v", len(repeated), len(loaded), err)
	}
	if _, err := personal.LoadBrowseTracks(r.Context(), f.handlers.browse.Catalog, []string{tracks[0], uuid.New()}); !errors.Is(err, catalog.ErrTrackNotFound) {
		t.Fatalf("不存在的曲目应返回未找到：%v", err)
	}
}

func TestPostgreSQLSubsonicPlaylistCoverMatchesPreviousRule(t *testing.T) {
	f := newPersonalReadsFixture(t)
	f.artistsReady()
	album := func(count int, cover bool) []string {
		ids, _ := f.album(count, cover, "present")
		return ids
	}
	covered := func(count int) ([]string, string) { return f.album(count, true, "present") }
	missing := func(count int) []string {
		ids, _ := f.album(count, true, "missing")
		return ids
	}
	third, thirdKey := covered(1)
	afterMissing, afterMissingKey := covered(1)
	fourth, fourthKey := covered(1)
	fifth, _ := covered(60)
	large, largeKey := covered(10000)
	// 专辑还有别的在场曲目，但歌单里只引用了它缺失的那首：这张专辑不入选。
	partial, _ := covered(2)
	f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, partial[0])
	other, otherKey := covered(1)

	for _, tc := range []struct {
		name    string
		tracks  []string
		want    string
		windows []string
	}{
		{"前四组都没有封面", slices.Concat(album(1, false), album(1, false), album(1, false), album(1, false)), "", []string{"32"}},
		{"第三组才有封面", slices.Concat(album(1, false), album(1, false), third, album(1, false)), thirdKey, []string{"32"}},
		{"歌单为空", nil, "", []string{"32"}},
		{"首批都不在场", slices.Concat(missing(8), missing(8), missing(8), missing(8), afterMissing), afterMissingKey, []string{"32", "64"}},
		{"缺失曲目的专辑不入选", slices.Concat(partial[:1], other), otherKey, []string{"32"}},
		{"四组跨窗口出现", slices.Concat(album(30, false), album(20, false), album(60, false), fourth), fourthKey, []string{"32", "64", "128"}},
		{"第五组才有封面", slices.Concat(album(1, false), album(1, false), album(1, false), album(1, false), fifth), "", []string{"32"}},
		{"一万条同属一张专辑", large, largeKey, []string{"32"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := f.playlist(f.member, "封面", time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC), tc.tracks)
			r := f.request(f.member, "id", "pl-"+id)
			var got string
			var err error
			current := f.traced(func() { got, err = f.handlers.coverResource(r) })
			legacy, legacyErr := f.handlers.legacyPlaylistCover(r)
			if got != legacy || !errors.Is(err, legacyErr) || got != tc.want {
				t.Fatalf("封面为 %q（%v），改前 %q（%v），期望 %q", got, err, legacy, legacyErr, tc.want)
			}
			if tc.want == "" && !errors.Is(err, errNotFound) {
				t.Fatalf("没有封面时应返回未找到：%v", err)
			}
			var windows []string
			for _, statement := range current.matching(playlistItemsStatement) {
				// 末尾两个参数是条数与偏移。
				windows = append(windows, fmt.Sprint(statement.args[len(statement.args)-2]))
			}
			if !slices.Equal(windows, tc.windows) {
				t.Errorf("条目窗口为 %v，期望 %v", windows, tc.windows)
			}
			if current.count(beginStatement) != 1 || current.count("COUNT(*) FILTER (WHERE t.source_status='missing')") != 0 {
				t.Errorf("取封面用了 %d 个事务，或计算了歌单统计", current.count(beginStatement))
			}
		})
	}

	foreign := f.playlist(f.user(), "别人的歌单", time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC), third)
	for name, id := range map[string]string{"别人的歌单": foreign, "不存在的歌单": uuid.New()} {
		t.Run(name, func(t *testing.T) {
			r := f.request(f.member, "id", "pl-"+id)
			_, err := f.handlers.coverResource(r)
			_, legacyErr := f.handlers.legacyPlaylistCover(r)
			if !errors.Is(err, personal.ErrNotFound) || !errors.Is(legacyErr, personal.ErrNotFound) || browseFailure(err).Error.Code != protocol.NotFound {
				t.Fatalf("应返回未找到：%v，改前 %v", err, legacyErr)
			}
		})
	}
}

type recordingRenderer struct{ specs []zones.TrackRender }

func (renderer *recordingRenderer) RenderTrack(_ context.Context, spec zones.TrackRender) (io.ReadCloser, zones.StreamFormat, error) {
	renderer.specs = append(renderer.specs, spec)
	return io.NopCloser(strings.NewReader("rendered")), zones.StreamFormat{Codec: spec.Codec, MimeType: "audio/" + spec.Codec}, nil
}

// 播放与下载只读音频事实：状态、响应头、正文、错误码与渲染参数都与读完整摘要时相同。
func TestPostgreSQLSubsonicAudioMatchesSummaryReads(t *testing.T) {
	f := newPersonalReadsFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE library_roots SET path=$2 WHERE id=$1`, f.rootID, root)
	content := append([]byte("fLaC"), bytes.Repeat([]byte{1, 2, 3, 4}, 1024)...)
	modified := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(root, "original.flac")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	tracks, _ := f.album(3, false, "present")
	original, missing, cue := tracks[0], tracks[1], tracks[2]
	f.exec(`UPDATE tracks SET relative_path='original.flac',codec='flac',bitrate=900,source_size=$2,source_modified_at=$3,content_fingerprint='synthetic' WHERE id=$1`, original, len(content), modified)
	f.exec(`UPDATE tracks SET source_status='missing',codec='flac' WHERE id=$1`, missing)
	f.exec(`UPDATE tracks SET source_kind='cue_virtual',codec='flac',cue_parent_relative_path='original.flac',cue_index_frames=0,cue_end_frames=150 WHERE id=$1`, cue)

	renderer := &recordingRenderer{}
	f.handlers.browse.Renderer = renderer
	f.handlers.browse.Playback = playback.NewService(f.database, nil)
	type outcome struct {
		code   int
		header map[string][]string
		body   string
		specs  []zones.TrackRender
	}
	const xmlOrJSON = "application/json"
	for _, tc := range []struct {
		name, id string
		fields   []string
		byteSpan string
		download bool
		status   int
		mime     string
		failure  int
	}{
		{name: "下载原文件", id: original, download: true, status: 200, mime: "audio/flac"},
		{name: "下载分段", id: original, download: true, byteSpan: "bytes=4-99", status: 206, mime: "audio/flac"},
		{name: "播放原文件", id: strings.ToUpper(original), status: 200, mime: "audio/flac"},
		{name: "播放分段", id: original, byteSpan: "bytes=4-99", status: 206, mime: "audio/flac"},
		{name: "播放指定原始格式", id: original, fields: []string{"format", "raw"}, status: 200, mime: "audio/flac"},
		{name: "码率够高仍直发", id: original, fields: []string{"maxBitRate", "900"}, status: 200, mime: "audio/flac"},
		{name: "码率不足转码", id: original, fields: []string{"maxBitRate", "320"}, status: 200, mime: "audio/opus"},
		{name: "下载分轨", id: cue, download: true, status: 200, mime: "audio/flac"},
		{name: "播放分轨", id: cue, status: 200, mime: "audio/flac"},
		{name: "播放分轨原始格式", id: cue, fields: []string{"format", "raw"}, status: 200, mime: "audio/flac"},
		{name: "下载不在场", id: missing, download: true, status: 200, mime: xmlOrJSON, failure: protocol.NotFound},
		{name: "播放不在场", id: missing, status: 200, mime: xmlOrJSON, failure: protocol.NotFound},
		{name: "下载不存在", id: uuid.New(), download: true, status: 200, mime: xmlOrJSON, failure: protocol.NotFound},
		{name: "播放不存在", id: uuid.New(), status: 200, mime: xmlOrJSON, failure: protocol.NotFound},
		{name: "下载无效编号", id: "not-a-uuid", download: true, status: 200, mime: xmlOrJSON, failure: protocol.NotFound},
		{name: "播放无效编号", id: "not-a-uuid", status: 200, mime: xmlOrJSON, failure: protocol.NotFound},
		{name: "播放没有编号", status: 200, mime: xmlOrJSON, failure: protocol.MissingParameter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(audio func(*httptest.ResponseRecorder) error) (outcome, *statementTrace) {
				renderer.specs = nil
				recorder := httptest.NewRecorder()
				trace := f.traced(func() {
					if err := audio(recorder); err != nil {
						protocol.Write(recorder, "json", f.handlers.version, 200, browseFailure(err))
					}
				})
				return outcome{recorder.Code, recorder.Header(), recorder.Body.String(), renderer.specs}, trace
			}
			r := f.request(f.member, append([]string{"id", tc.id}, tc.fields...)...)
			if tc.byteSpan != "" {
				r.Header.Set("Range", tc.byteSpan)
			}
			raw := tc.download || r.Form.Get("format") == "raw"
			got, current := run(func(w *httptest.ResponseRecorder) error {
				if tc.download {
					return f.handlers.download(w, r)
				}
				return f.handlers.audio(w, r, zones.SubsonicSettings(), raw)
			})
			want, legacy := run(func(w *httptest.ResponseRecorder) error {
				return f.handlers.legacyAudio(w, r, zones.SubsonicSettings(), raw)
			})
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("响应与改前不同\n现在：%+v\n改前：%+v", got, want)
			}
			if got.code != tc.status || got.header["Content-Type"][0] != tc.mime ||
				tc.failure != 0 && !strings.Contains(got.body, fmt.Sprintf(`"code":%d`, tc.failure)) {
				t.Fatalf("HTTP %d，头 %v，正文前缀 %q", got.code, got.header, got.body[:min(len(got.body), 200)])
			}
			if tc.mime == "audio/flac" && tc.id != cue && !strings.Contains(string(content), got.body) {
				t.Error("直发的正文不是原文件的内容")
			}
			if current.count(trackSummariesStatement) != 0 {
				t.Error("请求仍读取了曲目摘要")
			}
			if uuid.Valid(strings.ToLower(tc.id)) && (len(current.statements) != 1 || legacy.count(trackSummariesStatement) != 1) {
				t.Errorf("在场判定用了 %d 条语句；参照写法读了 %d 次摘要", len(current.statements), legacy.count(trackSummariesStatement))
			}
		})
	}
}
