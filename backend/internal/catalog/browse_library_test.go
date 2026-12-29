package catalog

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// browseRowsDriver 按查询内容返回合成的结果行，让真实的重建代码在没有数据库时读出大曲库。
type browseRowsDriver struct {
	answer func(query string, args []driver.NamedValue) ([]string, func() []driver.Value)
}

func (d *browseRowsDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *browseRowsDriver) Driver() driver.Driver                        { return nil }
func (d *browseRowsDriver) Close() error                                 { return nil }
func (d *browseRowsDriver) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }
func (d *browseRowsDriver) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (d *browseRowsDriver) CheckNamedValue(*driver.NamedValue) error     { return nil }
func (d *browseRowsDriver) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	columns, next := d.answer(query, args)
	if next == nil {
		return nil, fmt.Errorf("没有准备这条查询的结果：%s", query)
	}
	return &browseRows{columns, next}, nil
}

type browseRows struct {
	columns []string
	next    func() []driver.Value
}

func (r *browseRows) Columns() []string { return r.columns }
func (r *browseRows) Close() error      { return nil }
func (r *browseRows) Next(dest []driver.Value) error {
	row := r.next()
	if row == nil {
		return io.EOF
	}
	copy(dest, row)
	return nil
}

func syntheticBrowseID(kind byte, n int) browseID {
	var id browseID
	id[0] = kind
	binary.BigEndian.PutUint64(id[8:], uint64(n))
	return id
}

func liveHeap() uint64 {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}

// 2 万个发行、24 万首曲目：曲目 ID 全库只存一份 16 字节，其余只有下标。
func TestBrowseLibraryCompactMemory(t *testing.T) {
	const releases, perRelease = 20_000, 12
	const tracks = releases * perRelease
	genres := []string{`["Rock"]`, `["Jazz","Rock"]`, `["古典"]`, `[]`}
	order := rand.New(rand.NewPCG(1, 2)).Perm(tracks)
	columns := func(n int) []string { return make([]string, n) }
	database := sql.OpenDB(&browseRowsDriver{answer: func(query string, args []driver.NamedValue) ([]string, func() []driver.Value) {
		row := 0
		switch {
		case strings.Contains(query, "representatives AS"):
			return columns(9), func() []driver.Value {
				if row == releases {
					return nil
				}
				id, group := syntheticBrowseID(1, row), syntheticBrowseID(2, row)
				var packed []byte
				for i := range perRelease {
					track := syntheticBrowseID(3, row*perRelease+i)
					packed = append(packed, track[:]...)
				}
				values := []driver.Value{id[:], group[:], fmt.Sprintf("艺人 %05d", row%977), fmt.Sprintf("标题 %05d", row), "艺人",
					int64(1960 + row%60), time.Unix(int64(row%5000), 0), []byte(genres[row%len(genres)]), packed}
				row++
				return values
			}
		case strings.Contains(query, "unnest($1::text[])"):
			names := slices.Sorted(slices.Values(args[0].Value.([]string)))
			return columns(1), func() []driver.Value {
				if row == len(names) {
					return nil
				}
				row++
				return []driver.Value{names[row-1]}
			}
		case strings.Contains(query, "s.search_title"):
			return columns(2), func() []driver.Value {
				if row == tracks {
					return nil
				}
				release, track := syntheticBrowseID(1, order[row]/perRelease), syntheticBrowseID(3, order[row])
				row++
				return []driver.Value{release[:], track[:]}
			}
		case strings.Contains(query, "NOT EXISTS (SELECT FROM catalog_projection_subject_state"):
			return columns(2), func() []driver.Value { return nil }
		}
		return nil, nil
	}})
	defer database.Close()
	store := NewStore(database)

	before := liveHeap()
	library, err := store.readBrowseLibrary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	base := liveHeap() - before
	sync, err := store.readSyncOrder(t.Context(), library)
	if err != nil {
		t.Fatal(err)
	}
	withSync := liveHeap() - before
	runtime.KeepAlive(library)

	if len(library.releases) != releases || len(library.tracks) != tracks || cap(library.tracks) > tracks+tracks/50 {
		t.Fatalf("发行 %d，曲目 %d（容量 %d）", len(library.releases), len(library.tracks), cap(library.tracks))
	}
	for i := range library.releases {
		got := library.tracksOf(&library.releases[i])
		if len(got) != perRelease || got[0] != syntheticBrowseID(3, i*perRelease) || got[perRelease-1] != syntheticBrowseID(3, (i+1)*perRelease-1) {
			t.Fatalf("第 %d 个发行的曲目区间不符：%v", i, got)
		}
	}
	if len(sync) != tracks {
		t.Fatalf("同步顺序有 %d 首", len(sync))
	}
	for i, at := range sync {
		if int(at) != order[i] {
			t.Fatalf("同步顺序第 %d 首是 %d，期望 %d", i, at, order[i])
		}
	}

	perTrack, perTrackSync := float64(base)/tracks, float64(withSync)/tracks
	const mb, target = 1 << 20, 2_400_000
	t.Logf("每首 %.1f 字节，含同步顺序 %.1f 字节；240 万首、20 万个发行约 %.0f MB，含同步顺序 %.0f MB",
		perTrack, perTrackSync, perTrack*target/mb, perTrackSync*target/mb)
	// 每个发行约 56 字节加各顺序的下标，摊到 12 首曲目不到 9 字节；同步顺序每首 4 字节。
	if perTrack < 16 || perTrack > 26 {
		t.Errorf("每首占用 %.1f 字节，期望 16 字节加不超过 10 字节的摊销", perTrack)
	}
	if extra := perTrackSync - perTrack; extra > 5 {
		t.Errorf("同步顺序每首占用 %.1f 字节，期望约 4 字节", extra)
	}
}

// 流派翻页只展开这一页覆盖的发行，偏移和区间边界逐一与整段展开后截取的结果对照。
func TestBrowseLibraryGenreWindow(t *testing.T) {
	library := &browseLibrary{byGenre: map[string][]int32{}}
	var all []string // 每首曲目写成“发行 ID/序号”
	for i, count := range []int{3, 1, 5, 2, 4} {
		id := syntheticBrowseID(1, i)
		library.releases = append(library.releases, browseRelease{id: id, trackCount: int32(count)})
		library.byGenre["Rock"] = append(library.byGenre["Rock"], int32(i))
		for n := range count {
			all = append(all, fmt.Sprintf("%s/%d", id, n))
		}
	}
	counts := map[string]int{}
	for _, r := range library.releases {
		counts[r.id.String()] = int(r.trackCount)
	}
	for limit := range len(all) + 3 {
		for offset := range len(all) + 3 {
			releases, skip := library.genreTrackWindow("Rock", BrowsePage{Limit: limit, Offset: offset})
			var expanded []string
			for _, id := range releases {
				for n := range counts[id] {
					expanded = append(expanded, fmt.Sprintf("%s/%d", id, n))
				}
			}
			var got []string
			if len(releases) > 0 {
				got = pageOf(expanded, BrowsePage{Limit: limit, Offset: skip})
			}
			want := pageOf(all, BrowsePage{Limit: limit, Offset: offset})
			if !slices.Equal(got, want) {
				t.Fatalf("limit=%d offset=%d 得到 %v，期望 %v", limit, offset, got, want)
			}
			touched := map[string]bool{}
			for _, track := range want {
				touched[strings.Split(track, "/")[0]] = true
			}
			if len(releases) != len(touched) {
				t.Fatalf("limit=%d offset=%d 展开了 %d 个发行，这一页只覆盖 %d 个", limit, offset, len(releases), len(touched))
			}
		}
	}
	if releases, _ := library.genreTrackWindow("没有这个流派", BrowsePage{Limit: 5}); len(releases) != 0 {
		t.Fatalf("未知流派返回 %v", releases)
	}
}
