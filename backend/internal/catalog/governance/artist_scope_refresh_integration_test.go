package governance

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// artistProjectionSQL 是一次发行刷新会写的全部派生数据。派生行的编号每次重建都会变，不参与比较。
const artistProjectionSQL = `SELECT '署名事实 '||jsonb_build_array(release_id,track_id,role,name_id,position,layer)::text FROM artist_credits
 UNION ALL SELECT '有效署名 '||(to_jsonb(e)-'credit_id')::text FROM artist_effective_credits e
 UNION ALL SELECT '艺人资料 '||to_jsonb(p)::text FROM artist_profiles p
 UNION ALL SELECT '搜索名 '||(to_jsonb(s)-'id')::text FROM artist_search_names s
 UNION ALL SELECT '候选信号 '||(to_jsonb(s)-'id')::text FROM artist_candidate_signals s
 UNION ALL SELECT '别名信号 '||(to_jsonb(s)-'id')::text FROM artist_alias_signals s
 UNION ALL SELECT '完成标记 '||to_jsonb(m)::text FROM artist_projection_releases m
 UNION ALL SELECT '曲目显示艺人 '||jsonb_build_array(id,artist)::text FROM tracks
 UNION ALL SELECT '匹配拆分 '||to_jsonb(p)::text FROM release_match_credit_parts p
 UNION ALL SELECT '名字 '||(to_jsonb(n)-'created_at')::text FROM artist_names n
 UNION ALL SELECT '名字键 '||to_jsonb(k)::text FROM artist_name_keys k ORDER BY 1`

func (f *artistFixture) strings(query string, args ...any) []string {
	f.t.Helper()
	rows, err := f.database.Query(query, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, value)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *artistFixture) refreshProfiles(ids []string) {
	f.t.Helper()
	tx, err := f.database.Begin()
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	if err := writegate.Lock(context.Background(), tx); err != nil {
		f.t.Fatal(err)
	}
	if err := artistgraph.RefreshProfiles(context.Background(), tx, ids); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
}

// scopeRelease 建一张署名为 artist 的发行，每个 tracks 元素是一首曲目的艺人。
func (f *artistFixture) scopeRelease(title, artist string, tracks ...string) (placementRelease, []string) {
	f.t.Helper()
	release := f.release(title)
	f.exec(`UPDATE releases SET artist=$2,album_artist=$2 WHERE id=$1`, release.releaseID, artist)
	ids := make([]string, len(tracks))
	for i, name := range tracks {
		ids[i] = f.track(release, fmt.Sprintf("%s %d", title, i+1), "present", 100.0)
		f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, ids[i], name)
	}
	return release, ids
}

func (f *artistFixture) composer(track, name string, position int) {
	f.t.Helper()
	f.exec(`INSERT INTO track_credits(id,track_id,role,name,position) VALUES($1,$2,'composer',$3,$4)`, uuid.New(), track, name, position)
}

func (f *artistFixture) artistNamed(name string) string {
	f.t.Helper()
	return f.strings(`SELECT k.initial_artist_id::text FROM artist_name_keys k JOIN artist_names n ON n.key_id=k.id WHERE n.spelling=$1`, name)[0]
}

func (f *artistFixture) linkMusicBrainz(artist, externalID string) {
	f.t.Helper()
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence) VALUES($1,'musicbrainz','artist',$2,$3,'artist_manual','certain')`, uuid.New(), artist, externalID)
}

// settle 让全部发行处于最新状态。角色署名依赖其他发行提供的整名，第二遍才稳定。
func (f *artistFixture) settle() {
	f.t.Helper()
	all := f.strings(`SELECT id::text FROM releases ORDER BY id`)
	testsupport.RefreshFieldLayers(f.t, f.database, all...)
	f.refresh(all...)
	f.refresh(all...)
}

func projectionDiff(got, want []string) string {
	counts := map[string]int{}
	for _, row := range got {
		counts[row]++
	}
	for _, row := range want {
		counts[row]--
	}
	var out []string
	for row, count := range counts {
		if count != 0 {
			out = append(out, fmt.Sprintf("%+d %s", count, row))
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// requireScopedRefresh 执行一次治理操作，再按原范围（操作前参与身份名下的全部发行）整体刷新，两次的派生数据须逐行相同。
// want 是操作应当重建的发行：每次重建都会更新该发行的完成标记，行版本不变就说明没有重建。
func requireScopedRefresh(t *testing.T, f *artistFixture, label string, artists []string, want []string, run func() operations.Result) operations.Result {
	t.Helper()
	f.settle()
	full, _, err := affectedArtistReleases(context.Background(), f.database, artists)
	if err != nil {
		t.Fatal(err)
	}
	const markers = `SELECT release_id::text||' '||xmin::text FROM artist_projection_releases ORDER BY 1`
	before := f.strings(markers)
	result := run()
	rebuilt := []string{}
	for _, marker := range f.strings(markers) {
		if !slices.Contains(before, marker) {
			rebuilt = append(rebuilt, strings.Fields(marker)[0])
		}
	}
	want = slices.Clone(want)
	slices.Sort(want)
	if !slices.Equal(rebuilt, want) {
		t.Errorf("%s重建的发行为 %v，期望 %v", label, rebuilt, want)
	}
	got := f.strings(artistProjectionSQL)
	f.refresh(full...)
	f.refreshProfiles(artists)
	if diff := projectionDiff(got, f.strings(artistProjectionSQL)); diff != "" {
		t.Errorf("%s与按原范围刷新不同（+ 为操作后多出，- 为缺少）：\n%s", label, diff)
	}
	return result
}

// requireProjectionKinds 确认样本真的产生了这些派生数据，避免比较的是空集。
func requireProjectionKinds(t *testing.T, f *artistFixture, kinds ...string) {
	t.Helper()
	rows := f.strings(artistProjectionSQL)
	for _, kind := range kinds {
		if !slices.ContainsFunc(rows, func(row string) bool { return strings.HasPrefix(row, kind+" ") }) {
			t.Fatalf("样本没有产生%s", kind)
		}
	}
}

func TestPostgreSQLArtistMergeRefreshScopeSharedCredits(t *testing.T) {
	f := newArtistFixture(t)
	shared, sharedTracks := f.scopeRelease("并列", "Alpha / Beta", "Alpha / Beta", "Beta / Alpha", "Alpha")
	f.composer(sharedTracks[2], "Beta", 1)
	f.composer(sharedTracks[2], "Alpha", 2)
	f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, sharedTracks[1])
	f.scopeRelease("括号写法", "Beta (Alpha)", "Beta (Alpha)")
	crossed, _ := f.scopeRelease("专辑与曲目署名不同", "Alpha", "Beta")
	corrected, _ := f.scopeRelease("修正层", "Gamma", "Gamma")
	f.correct(corrected.releaseID, "album_artist", "Beta")
	kept, _ := f.scopeRelease("只有保留方", "Alpha", "Alpha")

	// 保留方发行上有一条已核准的匹配拆分，范围缩小后它仍须原样保留。
	basis := uuid.New()
	op := f.operation(kept.releaseID)
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id) VALUES($1,'musicbrainz','release',$2,$1::uuid::text,'exact','certain',$3)`, basis, kept.releaseID, op)
	f.exec(`INSERT INTO release_match_credit_parts(release_id,role,position,local_text,name,artist_mbid,basis_link_id,operation_id)
 VALUES($1,'release_artist',1,'Alpha','Alpha',$2,$3,$4)`, kept.releaseID, uuid.New(), basis, op)

	source := []string{f.second.releaseID, shared.releaseID, crossed.releaseID, corrected.releaseID}
	artists := []string{f.alpha, f.beta}
	merged := requireScopedRefresh(t, f, "合并", artists, source, func() operations.Result { return f.merge() })
	if f.trackArtist(f.trackB) != f.alpha {
		t.Fatal("合并没有改变来源方的署名")
	}
	requireProjectionKinds(t, f, "署名事实", "有效署名", "艺人资料", "搜索名", "候选信号", "别名信号", "完成标记", "曲目显示艺人", "匹配拆分", "名字", "名字键")
	requireScopedRefresh(t, f, "撤销合并", artists, source, func() operations.Result {
		return mustArtistUndo(t, f, operations.TypeArtistMerge, merged)
	})
	if f.trackArtist(f.trackB) != f.beta {
		t.Fatal("撤销没有恢复来源方的署名")
	}
}

func TestPostgreSQLArtistMergeRefreshScopeRedirectedSource(t *testing.T) {
	f := newArtistFixture(t)
	gamma, _ := f.scopeRelease("丙", "Gamma", "Gamma", "Gamma / Alpha")
	delta, _ := f.scopeRelease("丁", "Delta", "Delta")
	f.settle()
	gammaID, deltaID := f.artistNamed("Gamma"), f.artistNamed("Delta")
	// 来源方先后并入两位艺人，名下有三个名字键和两条重定向。
	mergedSourcesMerge(t, f, gammaID, deltaID)
	mergedSourcesMerge(t, f, f.beta, gammaID)
	source := []string{f.second.releaseID, gamma.releaseID, delta.releaseID}
	artists := []string{f.alpha, f.beta, gammaID, deltaID}
	merged := requireScopedRefresh(t, f, "合并", artists, source, func() operations.Result { return f.merge() })
	if redirected := f.strings(`SELECT artist_id::text FROM artist_overrides WHERE redirect_artist_id=$1`, f.alpha); len(redirected) != 3 {
		t.Fatalf("旧身份没有一并指向保留方：%v", redirected)
	}
	requireScopedRefresh(t, f, "撤销合并", artists, source, func() operations.Result {
		return mustArtistUndo(t, f, operations.TypeArtistMerge, merged)
	})
	if redirected := f.strings(`SELECT artist_id::text FROM artist_overrides WHERE redirect_artist_id=$1`, f.beta); len(redirected) != 2 {
		t.Fatalf("撤销没有恢复来源方的重定向：%v", redirected)
	}
}

func TestPostgreSQLArtistMergeRefreshScopeAfterAlbumSplit(t *testing.T) {
	f := newArtistFixture(t)
	kept, _ := f.scopeRelease("仍归原艺人", "Alpha", "Alpha")
	f.settle()
	scope := ArtistSplitScope{Mode: "albums", GroupIDs: []string{f.first.groupID}, NameKeyIDs: []string{f.keyAlpha}}
	split := mergedSourcesSplit(t, f, f.alpha, scope, ArtistSplitTarget{Kind: "new"})
	artists := []string{f.alpha, split}

	// 拆出的艺人只有作用域覆盖，没有自己的名字键。
	merged := requireScopedRefresh(t, f, "并回原艺人", artists, []string{f.first.releaseID}, func() operations.Result {
		return mergedSourcesMerge(t, f, f.alpha, split)
	})
	if f.trackArtist(f.trackA) != f.alpha {
		t.Fatal("合并没有移动作用域覆盖")
	}
	requireScopedRefresh(t, f, "撤销并回", artists, []string{f.first.releaseID}, func() operations.Result {
		return mustArtistUndo(t, f, operations.TypeArtistMerge, merged)
	})
	if f.trackArtist(f.trackA) != split {
		t.Fatal("撤销没有恢复作用域覆盖")
	}
	// 反方向：来源方拥有名字键，保留方只有作用域覆盖。
	merged = requireScopedRefresh(t, f, "原艺人并入拆出的艺人", artists, []string{kept.releaseID}, func() operations.Result {
		return mergedSourcesMerge(t, f, split, f.alpha)
	})
	requireScopedRefresh(t, f, "撤销反向合并", artists, []string{kept.releaseID}, func() operations.Result {
		return mustArtistUndo(t, f, operations.TypeArtistMerge, merged)
	})
	if f.trackArtist(f.trackA) != split {
		t.Fatal("撤销改动了保留方的作用域覆盖")
	}
}

// protectedNameFixture 的 Alpha 拥有名字键“Kilo & Lima”，但没有任何主署名使用它：
// 作曲署名是否整名保留，只取决于这个名字的主人有没有 MusicBrainz 对应。
func protectedNameFixture(t *testing.T) (*artistFixture, placementRelease, func() string) {
	t.Helper()
	f := newArtistFixture(t)
	f.composer(f.trackA, "Kilo & Lima", 1)
	old, oldTrack, kilo, _ := addArtistRevertRelease(t, f, "Kilo & Lima")
	mergedSourcesMerge(t, f, f.alpha, kilo)
	f.exec(`UPDATE releases SET artist='Other',album_artist='Other' WHERE id=$1`, old.releaseID)
	f.exec(`UPDATE tracks SET artist='Other' WHERE id=$1`, oldTrack)
	f.settle()
	return f, old, func() string {
		t.Helper()
		return strings.Join(f.strings(`SELECT n.spelling FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id WHERE e.track_id=$1 AND e.role='composer' ORDER BY e.position`, f.trackA), "|")
	}
}

func TestPostgreSQLArtistMergeRefreshScopeProtectedNames(t *testing.T) {
	f, _, composers := protectedNameFixture(t)
	f.linkMusicBrainz(f.beta, uuid.New())
	artists := append([]string{f.alpha, f.beta}, f.strings(`SELECT artist_id::text FROM artist_overrides WHERE redirect_artist_id=$1`, f.alpha)...)
	requireComposers := func(step, want string) {
		t.Helper()
		if got := composers(); got != want {
			t.Errorf("%s的作曲署名为 %q，期望 %q", step, got, want)
		}
	}
	requireComposers("合并前", "Kilo|Lima")
	// 只有来源方有对应，合并后保留方的名字也受保护，保留方自己的发行须一并重建。
	both := []string{f.first.releaseID, f.second.releaseID}
	merged := requireScopedRefresh(t, f, "合并", artists, both, func() operations.Result { return f.merge() })
	requireComposers("合并后", "Kilo & Lima")
	requireScopedRefresh(t, f, "撤销合并", artists, both, func() operations.Result {
		return mustArtistUndo(t, f, operations.TypeArtistMerge, merged)
	})
	requireComposers("撤销后", "Kilo|Lima")
}

func TestPostgreSQLArtistMergeRefreshScopeUnchangedProtection(t *testing.T) {
	f, _, composers := protectedNameFixture(t)
	plain, _ := f.scopeRelease("没有连接符", "Gamma", "Gamma")
	f.settle()
	gamma := f.artistNamed("Gamma")
	previous := f.strings(`SELECT artist_id::text FROM artist_overrides WHERE redirect_artist_id=$1`, f.alpha)
	round := func(label, target, source string, sourceReleases []string, protected string) {
		t.Helper()
		artists := append([]string{target, source}, previous...)
		merged := requireScopedRefresh(t, f, label+"，合并", artists, sourceReleases, func() operations.Result {
			return mergedSourcesMerge(t, f, target, source)
		})
		if got := composers(); got != protected {
			t.Errorf("%s，合并后的作曲署名为 %q，期望 %q", label, got, protected)
		}
		requireScopedRefresh(t, f, label+"，撤销", artists, sourceReleases, func() operations.Result {
			return mustArtistUndo(t, f, operations.TypeArtistMerge, merged)
		})
		if got := composers(); got != protected {
			t.Errorf("%s，撤销后的作曲署名为 %q，期望 %q", label, got, protected)
		}
	}
	round("双方都没有对应", f.alpha, f.beta, []string{f.second.releaseID}, "Kilo|Lima")
	externalID := uuid.New()
	f.linkMusicBrainz(f.beta, externalID)
	// 恰有一方有对应，但双方都没有带连接符的名字。
	round("只有一方有对应且没有连接符", gamma, f.beta, []string{f.second.releaseID}, "Kilo|Lima")
	round("保留方有对应且没有连接符", f.beta, gamma, []string{plain.releaseID}, "Kilo|Lima")
	f.linkMusicBrainz(f.alpha, externalID)
	round("双方对应同一编号", f.alpha, f.beta, []string{f.second.releaseID}, "Kilo & Lima")
}

func TestPostgreSQLArtistRenameRefreshScope(t *testing.T) {
	f := newArtistFixture(t)
	_, tracks := f.scopeRelease("并列", "Alpha / Beta", "Alpha / Beta", "Beta")
	f.composer(tracks[1], "Alpha", 1)
	f.scopeRelease("括号写法", "Beta (Alpha)", "Beta (Alpha)")
	f.settle()
	f.merge()
	artists := []string{f.alpha, f.beta}
	effective := func() string {
		t.Helper()
		return f.strings(`SELECT effective_display_name FROM artist_profiles WHERE artist_id=$1`, f.alpha)[0]
	}
	searchable := func(name string) bool {
		t.Helper()
		return len(f.strings(`SELECT original_value FROM artist_search_names WHERE artist_id=$1 AND original_value=$2`, f.alpha, name)) > 0
	}
	rename := func(label string, name *string, want string) operations.Result {
		t.Helper()
		result := requireScopedRefresh(t, f, label, artists, nil, func() operations.Result { return mustArtistRename(t, f, f.alpha, name) })
		if effective() != want || !searchable(want) {
			t.Fatalf("%s后的主名为 %q，期望 %q 且可搜索", label, effective(), want)
		}
		return result
	}
	undo := func(label string, original operations.Result, want string) {
		t.Helper()
		requireScopedRefresh(t, f, label, artists, nil, func() operations.Result {
			return mustArtistUndo(t, f, operations.TypeArtistRename, original)
		})
		if effective() != want {
			t.Fatalf("%s后的主名为 %q，期望 %q", label, effective(), want)
		}
	}
	automatic := effective()
	manual := "人工主名"
	first := rename("改名", &manual, manual)
	undo("撤销改名", first, automatic)
	if searchable(manual) {
		t.Fatal("撤销后仍能按已撤销的名字搜到")
	}
	rename("再次改名", &manual, manual)
	back := rename("恢复自动名称", nil, automatic)
	undo("撤销恢复自动名称", back, manual)
}
