package catalog

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
)

// 改前的两种排序写法：整库连接后按跨表的排序键排序。新写法拆成两路各取前 offset+limit 行，结果必须逐行一致。
var referenceLibraryTrackOrder = map[string]string{
	LibraryTrackSortAddedAtDesc: `SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id
 WHERE t.source_status='present' ORDER BY COALESCE(t.source_created_at, r.created_at) DESC,` + releaseTrackOrder,
	LibraryTrackSortArtist: `SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id` + trackReleaseOrderingJoins + `
 LEFT JOIN catalog_search_values a ON a.track_id=t.id AND a.field='track_artist' AND a.position=1
 WHERE t.source_status='present' ORDER BY COALESCE(a.normalized_value,(SELECT lower(et.artist) FROM track_effective et WHERE et.id=t.id)) COLLATE "C",` + artistTrackOrder,
}

// 歌曲页“最近添加”“艺人”两种排序：有无文件建立时间混合、同一时刻并列（含跨两路并列）、缺首位艺人投影、
// 艺人归一值超过 128 字且前 128 字相同，跨多种页大小逐页与改前写法比对；“播放全部”队列顺序也一致。
func TestPostgreSQLLibraryTrackSortsMatchReference(t *testing.T) {
	f := newPlacementFixture(t)
	releases := []placementRelease{f.release("Gamma"), f.release("alpha"), f.release("Beta"), f.release("beta")}
	for i, created := range []string{"2026-01-01T00:00:00Z", "2026-02-01T00:00:00Z", "2026-02-01T00:00:00Z", "2026-03-01T00:00:00Z"} {
		f.exec(`UPDATE releases SET created_at=$2::timestamptz WHERE id=$1::uuid`, releases[i].releaseID, created)
	}
	longCJK, longLatin := strings.Repeat("长", 130), strings.Repeat("a", 128)
	type spec struct {
		release        int
		artist, source string
		sortPosition   int
	}
	specs := []spec{
		{0, "Alpha", "", 0}, {0, "alpha", "2026-02-01T00:00:00Z", 0}, {0, longCJK + "乙", "", 0}, {0, longCJK + "甲", "2026-04-01T00:00:00Z", 0},
		{1, longLatin + "z", "", 2}, {1, longLatin + "b", "", 1}, {1, "", "2026-04-01T00:00:00Z", 0}, {1, "Zulu / Aaron", "", 0},
		{2, "Beta", "2026-02-01T00:00:00Z", 0}, {2, "Beta", "", 0}, {2, "beta", "", 3}, {2, "Ω", "2025-12-31T00:00:00Z", 0},
		{3, "Alpha", "", 0}, {3, longCJK + "甲", "", 0}, {3, "Mu", "2026-03-01T00:00:00Z", 0}, {3, "Mu", "2026-03-01T00:00:00Z", 0},
	}
	add := func(s spec) string {
		id := f.track(releases[s.release], "曲目", "present", 120)
		f.exec(`UPDATE tracks SET artist=$2,source_created_at=NULLIF($3,'')::timestamptz,sort_position=NULLIF($4,0) WHERE id=$1::uuid`, id, s.artist, s.source, s.sortPosition)
		return id
	}
	for _, s := range specs {
		add(s)
	}
	f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1::uuid`, add(spec{0, "Aaa", "2026-05-01T00:00:00Z", 0}))
	publishSearchFixture(t, f)
	// 发布后新加的曲目没有首位艺人投影，退回有效艺人文本。
	for _, s := range []spec{{1, "Alpha", "", 0}, {2, longCJK + "甲", "2026-04-01T00:00:00Z", 0}, {3, "", "", 0}, {0, "Zeta", "2026-02-01T00:00:00Z", 0}} {
		add(s)
	}
	testsupport.RefreshFieldLayers(t, f.database)
	missingProjection := 0
	if err := f.database.QueryRow(`SELECT count(*) FROM tracks t WHERE t.source_status='present' AND NOT EXISTS(
 SELECT FROM catalog_search_values a WHERE a.track_id=t.id AND a.field='track_artist' AND a.position=1)`).Scan(&missingProjection); err != nil || missingProjection < 4 {
		t.Fatalf("缺首位艺人投影的曲目 %d 首，错误 %v，期望至少 4 首", missingProjection, err)
	}

	for _, sort := range []string{LibraryTrackSortAddedAtDesc, LibraryTrackSortArtist} {
		t.Run(sort, func(t *testing.T) {
			want := referenceTrackIDs(t, f.database, referenceLibraryTrackOrder[sort])
			if len(want) != len(specs)+4 {
				t.Fatalf("参照结果 %d 首，期望 %d 首", len(want), len(specs)+4)
			}
			for _, size := range []int{1, 2, 3, 5, 7, 50} {
				for page := 1; (page-1)*size < len(want); page++ {
					start := (page - 1) * size
					requireLibraryTrackPage(t, f, LibraryTrackParams{Sort: sort, Page: page, PageSize: size}, int64(len(want)), want[start:min(start+size, len(want))])
				}
			}
			queue, err := f.store.LoadLibraryQueue(t.Context(), LibraryQueueParams{Sort: sort, Order: "list"})
			if err != nil {
				t.Fatal(err)
			}
			if got := libraryTrackSummaryIDs(queue.Items); !slices.Equal(got, want) {
				t.Errorf("播放全部队列 %v，期望 %v", got, want)
			}
		})
	}

	// 关掉顺序扫描后计划里要出现新索引：排序键能沿索引顺序取前若干行。
	requirePlanIndex := func(ctx context.Context, sort, index string) {
		t.Helper()
		_, err := readWithLocalJITOff(ctx, f.database, func(tx *sql.Tx) (bool, error) {
			if _, err := tx.ExecContext(ctx, `SET LOCAL enable_seqscan=off`); err != nil {
				return false, err
			}
			capture := &explainCapture{Queryer: tx}
			store := NewStore(capture)
			state, generation, err := store.searchState(ctx)
			if err != nil {
				return false, err
			}
			if _, err := store.listLibraryTracks(ctx, LibraryTrackParams{Sort: sort, Page: 2, PageSize: 3}, nil, state, generation); err != nil {
				return false, err
			}
			found := false
			for _, read := range capture.reads {
				if !strings.HasPrefix(strings.TrimSpace(read.query), "SELECT u.id::text FROM (") {
					continue
				}
				found = true
				plan, err := explainLibraryTrackRead(ctx, tx, read)
				if err != nil {
					return false, err
				}
				if !strings.Contains(plan, index) {
					t.Errorf("%s 排序的取页计划没有用 %s：\n%s", sort, index, plan)
				}
			}
			if !found {
				t.Errorf("没有捕获 %s 排序的两路取页 SQL", sort)
			}
			return true, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	requirePlanIndex(t.Context(), LibraryTrackSortAddedAtDesc, "tracks_present_created_idx")
	requirePlanIndex(t.Context(), LibraryTrackSortArtist, "catalog_search_track_artist_order_idx")
}

func referenceTrackIDs(t *testing.T, database *sql.DB, query string) []string {
	t.Helper()
	rows, err := database.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}
