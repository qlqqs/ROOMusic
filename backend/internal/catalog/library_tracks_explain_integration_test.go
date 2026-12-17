package catalog

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLLibraryTracksExplain(t *testing.T) {
	if os.Getenv("ROOMUSIC_CATALOG_EXPLAIN_OUTPUT") == "" {
		t.Skip("设置 ROOMUSIC_CATALOG_EXPLAIN_OUTPUT 后执行规模 EXPLAIN")
	}
	f := newPlacementFixture(t)
	seedCatalogExplainLibrary(f, true)
	publishLibraryTracksExplainProjection(t, f)
	postgrestest.AnalyzeSchema(t, t.Context(), f.database)

	for _, tc := range []struct {
		name, sort, query string
		page              int
		total             int64
	}{
		{"title-page-1", LibraryTrackSortTitle, "", 1, 95000},
		{"title-page-1000", LibraryTrackSortTitle, "", 1000, 95000},
		{"added-at-page-1", LibraryTrackSortAddedAtDesc, "", 1, 95000},
		{"added-at-page-1000", LibraryTrackSortAddedAtDesc, "", 1000, 95000},
		{"artist-page-1", LibraryTrackSortArtist, "", 1, 95000},
		{"artist-page-1000", LibraryTrackSortArtist, "", 1000, 95000},
		{"title-with-query", LibraryTrackSortTitle, "合成专辑 101", 1, 107},
		{"artist-with-query", LibraryTrackSortArtist, "合成专辑 101", 1, 107},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			const pageSize = 50
			_, err := readWithLocalJITOff(ctx, f.database, func(tx *sql.Tx) (bool, error) {
				// 在与生产一致的只读事务中捕获状态、精确计数、排序取页及摘要 SQL。
				capture := &explainCapture{Queryer: tx}
				store := NewStore(capture)
				state, generation, err := store.searchState(ctx)
				if err != nil {
					return false, err
				}
				if state.SearchMode != "normalized" {
					t.Errorf("性能夹具的搜索模式为 %q，期望 normalized", state.SearchMode)
				}
				params := LibraryTrackParams{Query: tc.query, Sort: tc.sort, Page: tc.page, PageSize: pageSize}
				page, err := store.listLibraryTracks(ctx, params, nil, state, generation)
				if err != nil {
					t.Errorf("读取列表失败：%v", err)
				} else if page.Total != tc.total || len(page.Items) != pageSize {
					t.Errorf("结果 total=%d len=%d，期望 total=%d len=%d", page.Total, len(page.Items), tc.total, pageSize)
				}

				const titleIndex = "catalog_projection_title_order_idx"
				titleQueryMeasured := false
				for i, read := range capture.reads {
					plan, err := explainLibraryTrackRead(ctx, tx, read)
					if err != nil {
						t.Errorf("第 %d 条 SQL 无法生成执行计划：%v", i+1, err)
						continue
					}
					const executionTimePrefix = "Execution Time: "
					_, executionTime, ok := strings.Cut(plan, executionTimePrefix)
					ms, parseErr := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(executionTime, "ms\n")), 64)
					usesTitleIndex := strings.Contains(plan, titleIndex)
					t.Logf("SQL %d | %.3f ms | 标题投影索引=%t\n%s", i+1, ms, usesTitleIndex, plan)
					switch {
					case !ok || parseErr != nil:
						t.Errorf("第 %d 条 SQL 的执行计划缺少可解析的执行时间：%v", i+1, parseErr)
					case ms > 500:
						t.Errorf("第 %d 条 SQL 耗时 %.3f ms，超过 500 ms", i+1, ms)
					}
					if tc.query == "" && tc.sort == LibraryTrackSortTitle &&
						strings.Contains(read.query, "SELECT s.subject_id::text FROM catalog_projection_subject_state s") {
						titleQueryMeasured = true
						if !usesTitleIndex {
							t.Errorf("标题排序第 %d 页的取页 SQL 未使用 %s", tc.page, titleIndex)
						}
					}
				}
				if tc.query == "" && tc.sort == LibraryTrackSortTitle && !titleQueryMeasured {
					t.Error("未捕获标题排序的取页 SQL")
				}
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func publishLibraryTracksExplainProjection(t *testing.T, f *placementFixture) {
	t.Helper()
	ctx := t.Context()
	testsupport.RefreshFieldLayers(t, f.database)
	releases, err := f.store.artistIDs(ctx, `SELECT id::text FROM releases`)
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := f.store.artistIDs(ctx, `SELECT id::text FROM tracks`)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := f.database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := AcquireArtistWriteGate(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := searchindex.RefreshReleaseInputs(ctx, tx, releases, nil); err != nil {
		t.Fatal(err)
	}
	if err := searchindex.RefreshTracks(ctx, tx, tracks); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,
 published_generation=target_generation,published_textnorm_version=textnorm_version,
 published_search_projection_version=search_projection_version,catalog_epoch=catalog_epoch+1 WHERE capability='search'`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func explainLibraryTrackRead(ctx context.Context, tx *sql.Tx, read explainedRead) (string, error) {
	rows, err := tx.QueryContext(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+read.query, read.args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	return plan.String(), rows.Err()
}
