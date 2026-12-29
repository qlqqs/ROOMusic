package fieldlayers

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"testing"
)

type refresher struct {
	releases func(context.Context, *sql.Tx, []string) error
	lyrics   func(ctx context.Context, tx *sql.Tx, release, track string) error
}

var (
	byRebuild = refresher{rebuildReleases, rebuildLyrics}
	byDiff    = refresher{RefreshReleases, RefreshLyrics}
)

type refreshResult struct {
	layers                   map[layerKey]storedLayer
	attention, dirty, writes []string
}

// apply 在保存点内刷新并读出结果，随后回滚，让两种写法从同一状态、同一事务时间出发。
func (f *diffFixture) apply(tx *sql.Tx, refresh func(refresher) error, r refresher) refreshResult {
	f.Helper()
	f.exec(tx, `SAVEPOINT refresh`)
	if err := refresh(r); err != nil {
		f.Fatal(err)
	}
	result := refreshResult{f.layers(tx), f.attention(tx), f.dirty(tx), f.writes(tx)}
	f.exec(tx, `ROLLBACK TO SAVEPOINT refresh`)
	return result
}

// compare 对照两种写法，并核对差异写入恰好写了前后不同的行、恰好标脏归组输入有变化的发行。返回最少写入。
func (f *diffFixture) compare(tx *sql.Tx, refresh func(refresher) error) []string {
	f.Helper()
	f.resetLogs(tx)
	before := f.layers(tx)
	want, got := f.apply(tx, refresh, byRebuild), f.apply(tx, refresh, byDiff)
	if !maps.Equal(got.layers, want.layers) {
		missing, _ := layerDiff(got.layers, want.layers)
		f.Errorf("取值行与整删整插不同，须再作这些改动才相同：\n%s", strings.Join(missing, "\n"))
	}
	if !slices.Equal(got.attention, want.attention) {
		f.Errorf("关注项与整删整插不同\n实际 %s\n期望 %s", got.attention, want.attention)
	}
	writes, dirty := layerDiff(before, want.layers)
	if !slices.Equal(got.writes, writes) {
		f.Errorf("应只写有差异的行\n实际\n%s\n期望\n%s", strings.Join(got.writes, "\n"), strings.Join(writes, "\n"))
	}
	// 整删整插把没有变化的发行也标脏；归组输入有变化的发行两种写法都必须标到。
	if !slices.Equal(got.dirty, dirty) {
		f.Errorf("标脏的发行为 %v，归组输入有变化的是 %v", got.dirty, dirty)
	}
	for _, release := range dirty {
		if !slices.Contains(want.dirty, release) {
			f.Errorf("整删整插没有标脏 %s，对照夹具有误", release)
		}
	}
	return writes
}

func countOps(writes []string) (counts [3]int) {
	for _, entry := range writes {
		counts[slices.Index([]string{"INSERT", "UPDATE", "DELETE"}, entry[:6])]++
	}
	return counts
}

func TestPostgreSQLFieldLayersDiffMatchesRebuild(t *testing.T) {
	f := newDiffFixture(t)
	a, b, c := f.album("甲", 3), f.album("乙", 2), f.album("丙", 2)
	all := []string{a.release, b.release, c.release}
	f.external(f.db, a.release, "label", "musicbrainz", `"外部厂牌"`, `"扫描厂牌"`)
	f.external(f.db, a.release, "country", "musicbrainz", `"JP"`, `null`)
	f.external(f.db, a.release, "barcode", "musicbrainz", `"4900000000001"`, `null`)
	f.external(f.db, a.release, "barcode", "discogs", `"4900000000002"`, `null`)
	f.manual(f.db, b.release, "label", `"人工厂牌"`)
	f.manual(f.db, b.release, "year", `2001`)
	f.onlineLyrics(f.db, a.tracks[0], "第一行")
	f.commit(func(tx *sql.Tx) error { return rebuildReleases(t.Context(), tx, all) })
	if len(f.attention(f.db)) == 0 {
		t.Fatal("夹具没有关注项，无法对照提醒结果")
	}

	refresh := func(releases ...string) func(*sql.Tx, refresher) error {
		return func(tx *sql.Tx, r refresher) error { return r.releases(t.Context(), tx, releases) }
	}
	move := func(f *diffFixture, tx *sql.Tx, track string, to diffAlbum, position int) {
		f.exec(tx, `UPDATE tracks SET medium_id=$2,position=$3 WHERE id=$1`, track, to.medium, position)
	}
	// flip 把显示标记从一行换到同一字段的另一行，模拟按旧层序保存的结果。
	flip := func(f *diffFixture, tx *sql.Tx, release, field, from, to string) {
		f.exec(tx, `UPDATE catalog_field_layers SET shown=false WHERE release_id=$1 AND track_id IS NULL AND field=$2 AND layer||':'||source=$3`, release, field, from)
		f.exec(tx, `UPDATE catalog_field_layers SET shown=true WHERE release_id=$1 AND track_id IS NULL AND field=$2 AND layer||':'||source=$3`, release, field, to)
	}
	for _, tc := range []struct {
		name string
		// want 是最少要插入、更新、删除的行数，-1 表示只要求不为零。
		want    [3]int
		change  func(*diffFixture, *sql.Tx)
		refresh func(*sql.Tx, refresher) error
	}{
		{"没有变化", [3]int{0, 0, 0}, func(*diffFixture, *sql.Tx) {}, refresh(all...)},
		{"新增取值", [3]int{1, 0, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.external(tx, a.release, "catalog_number", "musicbrainz", `"CAT-1"`, `null`)
		}, refresh(a.release)},
		{"新增曲目", [3]int{-1, 0, 0}, func(f *diffFixture, tx *sql.Tx) { f.track(tx, a, 4, "甲") }, refresh(a.release)},
		{"删除唯一的取值", [3]int{0, 0, 1}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `DELETE FROM release_external_values WHERE release_id=$1 AND field='country'`, a.release)
		}, refresh(a.release)},
		{"删除显示行后换到下一来源", [3]int{0, -1, 1}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `DELETE FROM release_external_values r USING catalog_field_layers f WHERE r.release_id=$1 AND r.field='barcode'
				AND f.release_id=r.release_id AND f.field=r.field AND f.source=r.source AND f.shown`, a.release)
		}, refresh(a.release)},
		{"改发行标题", [3]int{0, 2, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `UPDATE releases SET title='甲（改）' WHERE id=$1`, a.release)
		}, refresh(a.release)},
		{"改推断的曲名", [3]int{0, 1, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `UPDATE tracks SET title='新曲名' WHERE id=$1`, a.tracks[0])
			f.exec(tx, `UPDATE track_observations SET value='新曲名' WHERE track_id=$1`, a.tracks[0])
		}, refresh(a.release)},
		{"改归组用到的艺人与曲序", [3]int{0, 2, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `UPDATE releases SET album_artist='另一位艺人' WHERE id=$1`, a.release)
			f.exec(tx, `UPDATE tracks SET position=9 WHERE id=$1`, b.tracks[1])
		}, refresh(a.release, b.release)},
		{"扫描来源改变唯一键", [3]int{1, 0, 1}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `UPDATE track_observations SET source_kind='tag' WHERE track_id=$1`, a.tracks[0])
		}, refresh(a.release)},
		{"外部值失效", [3]int{0, 2, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `UPDATE releases SET label='新扫描厂牌' WHERE id=$1`, a.release)
		}, refresh(a.release)},
		{"人工值盖住扫描并与外部相同", [3]int{1, 2, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.manual(tx, a.release, "label", `"外部厂牌"`)
		}, refresh(a.release)},
		{"撤下人工值换回扫描", [3]int{0, 2, 2}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `DELETE FROM release_corrections WHERE release_id=$1`, b.release)
		}, refresh(b.release)},
		{"同一次刷新有的盖住有的换回", [3]int{1, -1, 2}, func(f *diffFixture, tx *sql.Tx) {
			f.manual(tx, a.release, "year", `2002`)
			f.exec(tx, `DELETE FROM release_corrections WHERE release_id=$1`, b.release)
		}, refresh(a.release, b.release)},
		{"已有的两行互换显示", [3]int{0, 4, 0}, func(f *diffFixture, tx *sql.Tx) {
			// 厂牌在甲由外部换回扫描，在乙由扫描换回人工，两个方向的键序相反。
			flip(f, tx, a.release, "label", "scan:", "external:musicbrainz")
			flip(f, tx, b.release, "label", "manual:", "scan:")
		}, refresh(a.release, b.release)},
		{"曲目移入本批", [3]int{-1, 0, -1}, func(f *diffFixture, tx *sql.Tx) { move(f, tx, c.tracks[1], a, 4) }, refresh(a.release)},
		{"曲目移出本批", [3]int{0, 0, -1}, func(f *diffFixture, tx *sql.Tx) { move(f, tx, a.tracks[2], c, 3) }, refresh(a.release)},
		{"多个发行互相移动曲目", [3]int{-1, 0, -1}, func(f *diffFixture, tx *sql.Tx) {
			move(f, tx, a.tracks[2], c, 2)
			move(f, tx, c.tracks[1], b, 2)
			move(f, tx, b.tracks[1], a, 3)
		}, refresh(all...)},
		{"同一批改多个发行", [3]int{0, 6, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `UPDATE releases SET title=title||'（改）' WHERE id=ANY($1::uuid[])`, all)
		}, refresh(all...)},
		{"改在线歌词", [3]int{0, 1, 0}, func(f *diffFixture, tx *sql.Tx) { f.onlineLyrics(tx, a.tracks[0], "另一行") },
			func(tx *sql.Tx, r refresher) error { return r.lyrics(t.Context(), tx, a.release, a.tracks[0]) }},
		{"本地歌词盖住在线歌词", [3]int{1, 1, 0}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `UPDATE tracks SET lyrics='本地歌词',lyrics_source='vorbis_lyrics' WHERE id=$1`, a.tracks[0])
		}, func(tx *sql.Tx, r refresher) error { return r.lyrics(t.Context(), tx, a.release, a.tracks[0]) }},
		{"撤下在线歌词", [3]int{0, 0, 1}, func(f *diffFixture, tx *sql.Tx) {
			f.exec(tx, `DELETE FROM track_external_lyrics WHERE track_id=$1`, a.tracks[0])
		}, func(tx *sql.Tx, r refresher) error { return r.lyrics(t.Context(), tx, a.release, a.tracks[0]) }},
		{"歌词随曲目换发行", [3]int{1, 0, 1}, func(f *diffFixture, tx *sql.Tx) { move(f, tx, a.tracks[0], c, 3) },
			func(tx *sql.Tx, r refresher) error { return r.lyrics(t.Context(), tx, c.release, a.tracks[0]) }},
		{"歌词没有变化", [3]int{0, 0, 0}, func(*diffFixture, *sql.Tx) {},
			func(tx *sql.Tx, r refresher) error { return r.lyrics(t.Context(), tx, a.release, a.tracks[0]) }},
		{"规则升级后全库重算", [3]int{-1, -1, -1}, func(f *diffFixture, tx *sql.Tx) {
			// 旧版本少算一个字段、多存一个已撤掉的字段，并用另一种层序和依据写法。
			f.exec(tx, `DELETE FROM catalog_field_layers WHERE field='album_title'`)
			f.exec(tx, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
				SELECT id,'retired_field','scan','',3,'"旧值"',true,true FROM releases`)
			f.exec(tx, `UPDATE catalog_field_layers SET rank=rank+1 WHERE layer='external'`)
			f.exec(tx, `UPDATE catalog_field_layers SET evidence='{"old":true}' WHERE field='title' AND track_id IS NOT NULL`)
		}, refresh(all...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub := *f
			sub.T = t
			tx := sub.begin(nil)
			defer tx.Rollback()
			tc.change(&sub, tx)
			writes := sub.compare(tx, func(r refresher) error { return tc.refresh(tx, r) })
			for i, got := range countOps(writes) {
				if want := tc.want[i]; want >= 0 && got != want || want < 0 && got == 0 {
					t.Errorf("场景应有的插入、更新、删除为 %v，实际 %v：\n%s", tc.want, countOps(writes), strings.Join(writes, "\n"))
					break
				}
			}
		})
	}

	// 逐列改动一行已存的值，刷新须改回这一行且只写这一行。
	t.Run("单列差异", func(t *testing.T) {
		sub := *f
		sub.T = t
		for _, column := range []struct{ name, set, where string }{
			{"rank", `rank=rank+1`, `field='country'`},
			{"value", `value='"XX"'`, `field='country'`},
			{"valid", `valid=false`, `field='country'`},
			{"shown", `shown=false`, `field='country'`},
			{"evidence", `evidence='{"old":true}'`, `field='country'`},
			{"evidence 变空", `evidence=NULL`, `field='country'`},
			{"operation_id", `operation_id=NULL`, `field='country'`},
			{"equals_shown", `equals_shown=NOT equals_shown`, `field='country'`},
			{"equals_shown 变空", `equals_shown=NULL`, `field='country'`},
		} {
			tx := sub.begin(nil)
			sub.exec(tx, `UPDATE catalog_field_layers SET `+column.set+` WHERE `+column.where)
			writes := sub.compare(tx, func(r refresher) error { return r.releases(t.Context(), tx, all) })
			if countOps(writes) != [3]int{0, 1, 0} {
				t.Errorf("%s：夹具应只有一行不同，实际 %v", column.name, writes)
			}
			tx.Rollback()
		}
	})

	t.Run("关注项随取值变化", func(t *testing.T) {
		sub := *f
		sub.T = t
		tx := sub.begin(nil)
		defer tx.Rollback()
		before := sub.attention(tx)
		sub.exec(tx, `UPDATE tracks SET title='新曲名' WHERE id=$1`, a.tracks[0])
		sub.exec(tx, `UPDATE track_observations SET value='新曲名' WHERE track_id=$1`, a.tracks[0])
		if got := sub.apply(tx, func(r refresher) error { return r.releases(t.Context(), tx, all) }, byDiff).attention; slices.Equal(got, before) {
			t.Error("改了推断的曲名，关注项没有变化，对照没有意义")
		}
	})
}

// 没有差异的刷新提交后，数据库里不能留下任何由它引起的变化。
func TestPostgreSQLFieldLayersUnchangedRefreshWritesNothing(t *testing.T) {
	f := newDiffFixture(t)
	a, b := f.album("甲", 3), f.album("乙", 2)
	all := []string{a.release, b.release}
	f.external(f.db, a.release, "label", "musicbrainz", `"外部厂牌"`, `"扫描厂牌"`)
	f.onlineLyrics(f.db, a.tracks[0], "第一行")
	refreshAll := func(tx *sql.Tx) error { return RefreshReleases(t.Context(), tx, all) }
	f.commit(refreshAll)
	revision := func() string {
		return f.strings(f.db, `SELECT catalog::text FROM catalog_read_versions`)[0]
	}
	versions := func() []string {
		return f.strings(f.db, `SELECT ctid::text||' '||xmin::text FROM catalog_field_layers ORDER BY ctid`)
	}

	f.resetLogs(f.db)
	oldRevision, oldVersions := revision(), versions()
	f.commit(func(tx *sql.Tx) error {
		if err := refreshAll(tx); err != nil {
			return err
		}
		if err := RefreshTracks(t.Context(), tx, a.tracks); err != nil {
			return err
		}
		return RefreshLyrics(t.Context(), tx, a.release, a.tracks[0])
	})
	if writes := f.writes(f.db); len(writes) != 0 {
		t.Errorf("没有变化的刷新写了这些行：\n%s", strings.Join(writes, "\n"))
	}
	if !slices.Equal(versions(), oldVersions) {
		t.Error("没有变化的刷新改了行的物理版本")
	}
	if got := revision(); got != oldRevision {
		t.Errorf("没有变化的刷新把 catalog 读取修订号从 %s 推进到 %s", oldRevision, got)
	}
	if dirty := f.dirty(f.db); len(dirty) != 0 {
		t.Errorf("没有变化的刷新标脏了 %v", dirty)
	}

	// 只改一个字段：先提交来源的改动，再单独提交刷新，修订号的推进只来自字段层。
	f.exec(f.db, `UPDATE releases SET year=2000 WHERE id=$1`, a.release)
	f.resetLogs(f.db)
	oldRevision = revision()
	f.commit(refreshAll)
	want := []string{`UPDATE ["` + a.release + `",null,"year","scan",""]`}
	if writes := f.writes(f.db); !slices.Equal(writes, want) {
		t.Errorf("只改年份时写了\n%s\n期望\n%s", strings.Join(writes, "\n"), strings.Join(want, "\n"))
	}
	if revision() == oldRevision {
		t.Error("字段层有变化时应推进 catalog 读取修订号")
	}
	if dirty := f.dirty(f.db); len(dirty) != 0 {
		t.Errorf("年份不参与归组，却标脏了 %v", dirty)
	}
}

func TestPostgreSQLFieldLayersDuplicateRows(t *testing.T) {
	f := newDiffFixture(t)
	a := f.album("甲", 1)
	release, scope := a.release, `f.release_id=ANY($1::uuid[])`
	row := func(field, layer string, shown bool) projected {
		r := projected{ReleaseID: release}
		r.Field, r.Layer, r.Rank, r.Value, r.Valid, r.Shown = field, layer, 1, []byte(`"值"`), true, shown
		return r
	}
	for _, tc := range []struct {
		name          string
		stored, batch []projected
	}{
		{"新行的唯一键重复", nil, []projected{row("label", "scan", true), row("label", "scan", true)}},
		{"已有行的唯一键重复", []projected{row("label", "scan", true)}, []projected{row("label", "scan", true), row("label", "scan", true)}},
		{"同一字段有两行显示", nil, []projected{row("label", "scan", true), row("label", "manual", true)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub := *f
			sub.T = t
			tx := sub.begin(nil)
			defer tx.Rollback()
			if len(tc.stored) > 0 {
				if err := replaceRows(t.Context(), tx, scope, []string{release}, tc.stored); err != nil {
					t.Fatal(err)
				}
			}
			err := replaceRows(t.Context(), tx, scope, []string{release}, tc.batch)
			if err == nil || !strings.Contains(err.Error(), "取值行重复") {
				t.Errorf("应返回取值行重复错误，实际 %v", err)
			}
		})
	}
	// 同名字段分属不同对象时不算重复。
	tx := f.begin(nil)
	defer tx.Rollback()
	onTrack := row("title", "scan", true)
	onTrack.TrackID = &a.tracks[0]
	if err := replaceRows(t.Context(), tx, scope, []string{release}, []projected{row("title", "scan", true), onTrack}); err != nil {
		t.Errorf("发行与曲目的同名字段误报：%v", err)
	}
}
