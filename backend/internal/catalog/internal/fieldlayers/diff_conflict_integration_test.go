package fieldlayers

import (
	"database/sql"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// 后提交的一方先固定快照，再等先提交的一方改完并提交，随后刷新同一发行。
func TestPostgreSQLFieldLayersStaleSnapshotConflicts(t *testing.T) {
	f := newDiffFixture(t)
	refresh := func(f *diffFixture, tx *sql.Tx, a diffAlbum) error {
		return RefreshReleases(f.Context(), tx, []string{a.release})
	}
	lyrics := func(f *diffFixture, tx *sql.Tx, a diffAlbum) error {
		return RefreshLyrics(f.Context(), tx, a.release, a.tracks[0])
	}
	retitle := func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
		f.exec(tx, `UPDATE tracks SET title='后提交的曲名' WHERE id=$1`, a.tracks[1])
	}
	none := func(*diffFixture, *sql.Tx, diffAlbum) {}
	for _, tc := range []struct {
		name string
		// first、second 是先后提交的两方在刷新前各自的改动。
		first, second func(*diffFixture, *sql.Tx, diffAlbum)
		refresh       func(*diffFixture, *sql.Tx, diffAlbum) error
		conflict      bool
		// locks 表示冲突由行数核对之后锁定旧行报出。
		locks bool
	}{
		{"先提交的一方改了取值", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.exec(tx, `UPDATE release_external_values SET value='"US"' WHERE release_id=$1 AND field='country'`, a.release)
		}, retitle, refresh, true, false},
		{"先提交的一方让显示行换层", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.manual(tx, a.release, "label", `"人工厂牌"`)
		}, none, refresh, true, false},
		{"先提交的一方删了要保留的行", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.exec(tx, `DELETE FROM release_external_values WHERE release_id=$1 AND field='country'`, a.release)
		}, retitle, refresh, true, true},
		{"先提交的一方改了要删除的行", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.exec(tx, `UPDATE tracks SET title='先提交的曲名' WHERE id=$1`, a.tracks[0])
		}, func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.exec(tx, `UPDATE track_observations SET source_kind='tag' WHERE track_id=$1`, a.tracks[0])
		}, refresh, true, false},
		{"先提交的一方更新了发行行", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.exec(tx, `UPDATE releases SET edit_revision=edit_revision+1 WHERE id=$1`, a.release)
		}, retitle, refresh, true, false},
		{"两方各新增同一字段的显示行", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.external(tx, a.release, "barcode", "musicbrainz", `"4900000000001"`, `null`)
		}, func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.external(tx, a.release, "barcode", "discogs", `"4900000000002"`, `null`)
		}, refresh, true, false},
		{"先提交的一方改了歌词", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.onlineLyrics(tx, a.tracks[0], "先提交的歌词")
		}, none, lyrics, true, false},
		{"先提交的一方删了歌词", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.exec(tx, `DELETE FROM track_external_lyrics WHERE track_id=$1`, a.tracks[0])
		}, none, lyrics, true, true},
		// 只多出一行看不到的层行时不报冲突，对方新增的行保留。
		{"先提交的一方只新增隐藏的行", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.external(tx, a.release, "label", "musicbrainz", `"外部厂牌"`, `"扫描厂牌"`)
		}, retitle, refresh, false, false},
		{"先提交的一方只新增显示的行", func(f *diffFixture, tx *sql.Tx, a diffAlbum) {
			f.external(tx, a.release, "barcode", "musicbrainz", `"4900000000001"`, `null`)
		}, retitle, refresh, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub := *f
			sub.T = t
			a := sub.album(tc.name, 2)
			sub.external(sub.db, a.release, "country", "musicbrainz", `"JP"`, `null`)
			sub.onlineLyrics(sub.db, a.tracks[0], "第一行")
			sub.commit(func(tx *sql.Tx) error { return refresh(&sub, tx, a) })

			stale := sub.begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			sub.strings(stale, `SELECT count(*)::text FROM catalog_field_layers`)
			sub.commit(func(tx *sql.Tx) error {
				tc.first(&sub, tx, a)
				return tc.refresh(&sub, tx, a)
			})
			tc.second(&sub, stale, a)
			sub.trace.take()
			err := tc.refresh(&sub, stale, a)
			statements := sub.trace.take()
			if !tc.conflict {
				if err != nil {
					t.Fatalf("只新增了看不到的行，不应报错：%v", err)
				}
				if err := stale.Commit(); err != nil {
					t.Fatal(err)
				}
			} else {
				var failure *pgconn.PgError
				if !errors.As(err, &failure) || failure.Code != "40001" {
					t.Fatalf("应返回 40001，实际 %v", err)
				}
				if locked := strings.Contains(statements[len(statements)-1].SQL, "FOR KEY SHARE"); locked != tc.locks {
					t.Errorf("冲突由锁定旧行报出=%t，期望 %t；最后一条语句：%s", locked, tc.locks, statements[len(statements)-1].SQL)
				}
				if err := stale.Rollback(); err != nil {
					t.Fatal(err)
				}
				retry := sub.begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
				tc.second(&sub, retry, a)
				if err := tc.refresh(&sub, retry, a); err != nil {
					t.Fatalf("重试仍失败：%v", err)
				}
				if err := retry.Commit(); err != nil {
					t.Fatal(err)
				}
			}

			// 两方依次执行的结果，等于按最终来源重新整删整插一遍。
			got, attention := sub.layers(sub.db), sub.attention(sub.db)
			serial := sub.begin(nil)
			if err := rebuildReleases(t.Context(), serial, []string{a.release}); err != nil {
				t.Fatal(err)
			}
			want, wantAttention := sub.layers(serial), sub.attention(serial)
			if !maps.Equal(got, want) {
				writes, _ := layerDiff(got, want)
				t.Errorf("最终内容与依次刷新不同，还差：\n%s", strings.Join(writes, "\n"))
			}
			if strings.Join(attention, "\n") != strings.Join(wantAttention, "\n") {
				t.Errorf("最终关注项与依次刷新不同\n实际 %s\n期望 %s", attention, wantAttention)
			}
		})
	}
}
