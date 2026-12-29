package listening

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

// 改前直接聚合 play_history 的历史页与最近播放，作为汇总表读取的对照。
const (
	referenceLatestPlays = `SELECT DISTINCT ON (track_id) track_id,played_at
	FROM play_history WHERE user_id=$1::uuid ORDER BY track_id,played_at DESC`
	referenceHistory = `WITH page_rows AS (
	SELECT track_id,played_at FROM (` + referenceLatestPlays + `) latest ORDER BY played_at DESC,track_id ASC LIMIT $2 OFFSET $3
)
SELECT totals.total,p.track_id,p.played_at,
	(SELECT count(*) FROM play_history h WHERE h.user_id=$1 AND h.track_id=p.track_id)
FROM (SELECT count(DISTINCT track_id) AS total FROM play_history WHERE user_id=$1) totals
LEFT JOIN page_rows p ON TRUE
ORDER BY p.played_at DESC,p.track_id ASC`
)

func referenceHistoryPage(t *testing.T, f *listeningFixture, user string, limit, offset int) (int64, []string) {
	t.Helper()
	rows, err := f.database.QueryContext(t.Context(), referenceHistory, user, limit, offset)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var total int64
	items := []string{}
	for rows.Next() {
		var id sql.NullString
		var at sql.NullTime
		var plays int64
		if err := rows.Scan(&total, &id, &at, &plays); err != nil {
			t.Fatal(err)
		}
		if id.Valid {
			items = append(items, historyLine(id.String, at.Time, plays))
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return total, items
}

func historyLine(track string, at time.Time, plays int64) string {
	return fmt.Sprintf("%s %s %d 次", track, at.UTC().Format(time.RFC3339Nano), plays)
}

func historyLines(items []HistoryItem) []string {
	lines := []string{}
	for _, item := range items {
		lines = append(lines, historyLine(item.TrackID, item.LastPlayedAt, item.PlayCount))
	}
	return lines
}

func referenceLastPlays(t *testing.T, f *listeningFixture, user string, limit int, after *lastPlay) []lastPlay {
	t.Helper()
	query, args := "SELECT track_id,played_at FROM ("+referenceLatestPlays+") latest", []any{user, limit}
	if after != nil {
		query += " WHERE played_at<$3 OR (played_at=$3 AND track_id>$4::uuid)"
		args = append(args, after.playedAt, after.trackID)
	}
	rows, err := f.database.QueryContext(t.Context(), query+" ORDER BY played_at DESC,track_id ASC LIMIT $2", args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plays := []lastPlay{}
	for rows.Next() {
		var play lastPlay
		if err := rows.Scan(&play.trackID, &play.playedAt); err != nil {
			t.Fatal(err)
		}
		play.playedAt = play.playedAt.UTC()
		plays = append(plays, play)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return plays
}

// 历史页、播放全部候选与最近播放改读汇总表后，次序、总数、次数与改前逐条相同。
func TestPostgreSQLTrackStatsReadsMatchPlayHistory(t *testing.T) {
	f := newListeningFixture(t)
	user, other, nobody := f.user(t), f.user(t), f.user(t)
	release := f.release(t, "合成专辑")
	tracks := make([]string, 40)
	for i := range tracks {
		tracks[i] = f.track(t, release, fmt.Sprintf("曲目 %02d", i), 200)
	}
	// 40 首只落在 6 个最后播放时刻上，并列的曲目跨越页与批次的边界；次数 1–4 轮换，旧播放后写入。
	for i, track := range tracks {
		last := baseTime.Add(time.Duration(i%6) * time.Hour)
		for k := range i%4 + 1 {
			f.recordAt(t, user, track, last.Add(-time.Duration(k)*30*time.Minute))
		}
		if i%3 == 0 {
			f.recordAt(t, other, track, baseTime.Add(24*time.Hour))
		}
	}
	// 缺失的曲目仍留在历史里。
	f.setStatus(t, tracks[3], "missing")
	f.setStatus(t, tracks[17], "missing")
	testsupport.RefreshFieldLayers(t, f.database, release.releaseID)
	requireTrackStats(t, f.database, "准备播放记录", 54)

	for _, reader := range []struct {
		id    string
		total int64
	}{{user, 40}, {other, 14}, {nobody, 0}} {
		for _, size := range []int{1, 7, 20, 40, 100} {
			// 多读两页：越过末页时没有条目，总数不变。
			for page := 1; page <= int(reader.total)/size+3; page++ {
				total, want := referenceHistoryPage(t, f, reader.id, size, (page-1)*size)
				got, err := f.service.Tracks(t.Context(), reader.id, page, size)
				if err != nil {
					t.Fatal(err)
				}
				if total != reader.total || got.Pagination.Total != total || got.HasHistory != (total > 0) || strings.Join(historyLines(got.Items), "\n") != strings.Join(want, "\n") {
					t.Fatalf("每页 %d 第 %d 页：总数 %d，条目\n%s\n期望总数 %d，条目\n%s", size, page,
						got.Pagination.Total, strings.Join(historyLines(got.Items), "\n"), total, strings.Join(want, "\n"))
				}
			}
		}
		total, want := referenceHistoryPage(t, f, reader.id, HistoryQueueLimit, 0)
		queue, err := f.service.Queue(t.Context(), reader.id)
		if err != nil || queue.Total != total || strings.Join(historyLines(queue.Items), "\n") != strings.Join(want, "\n") {
			t.Fatalf("播放全部候选为 %+v，错误 %v，期望总数 %d、条目 %v", queue, err, total, want)
		}

		insideTie := 0
		for _, size := range []int{1, 3, 7, 40, 200} {
			var after *lastPlay
			read := 0
			for {
				want := referenceLastPlays(t, f, reader.id, size, after)
				got, err := f.service.lastPlays(t.Context(), reader.id, size, after)
				if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("每批 %d、游标 %+v：返回 %v，错误 %v，期望 %v", size, after, got, err, want)
				}
				if len(got) == 0 {
					break
				}
				if after != nil && got[0].playedAt.Equal(after.playedAt) {
					insideTie++
				}
				read += len(got)
				after = &got[len(got)-1]
			}
			if read != int(reader.total) {
				t.Fatalf("每批 %d 共读到 %d 首，期望 %d 首", size, read, reader.total)
			}
		}
		if reader.total > 0 && insideTie == 0 {
			t.Fatal("样本没有让游标落在同一时刻的并列曲目中间")
		}
	}
}

// queryRecorder 记下服务发出的查询，用来解释真实执行的语句。
type queryRecorder struct {
	*sql.DB
	queries []recordedQuery
}

type recordedQuery struct {
	text string
	args []any
}

func (r *queryRecorder) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.queries = append(r.queries, recordedQuery{query, args})
	return r.DB.QueryContext(ctx, query, args...)
}

var (
	playHistoryScan  = regexp.MustCompile(`(?m) on play_history( |$)`)
	pageAlongIndex   = regexp.MustCompile(`Limit .*\n\s+->  Index (?:Only )?Scan using play_history_track_stats_recent_idx `)
	cursorIndexBound = regexp.MustCompile(`Index Cond: .*last_played_at <= `)
)

// 历史页与最近播放都不再扫描 play_history，取页沿 play_history_track_stats_recent_idx；续取时索引直接定位到游标时刻。
func TestPostgreSQLTrackStatsReadPlans(t *testing.T) {
	f := newListeningFixture(t)
	user, other := f.user(t), f.user(t)
	release := f.release(t, "合成专辑")
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 SELECT gen_random_uuid(),$1::uuid,i,'合成曲目','艺人',1,$2::uuid,'plan-'||i||'.flac','present',NOW(),'physical' FROM generate_series(1,2000) i`, release.mediumID, f.rootID)
	f.exec(t, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
 SELECT u::uuid,t.id,gen_random_uuid(),120,$2::timestamptz+(t.position-k*3000)*interval '1 second',$2::timestamptz
 FROM unnest($1::text[]) u CROSS JOIN tracks t CROSS JOIN generate_series(0,2) k`, []string{user, other}, baseTime)
	postgrestest.AnalyzeSchema(t, t.Context(), f.database, "play_history", "play_history_track_stats")

	recorder := &queryRecorder{DB: f.database}
	service := newService(recorder, f.catalog)
	if page, err := service.Tracks(t.Context(), user, 3, 50); err != nil || page.Pagination.Total != 2000 || len(page.Items) != 50 {
		t.Fatalf("历史页返回 %d 项、总数 %d，错误 %v", len(page.Items), page.Pagination.Total, err)
	}
	// 2,000 首都在同一发行，凑不满 8 个，最近播放会带游标续取。
	if recent, err := service.RecentReleases(t.Context(), user); err != nil || len(recent.Items) != 1 {
		t.Fatalf("最近播放返回 %d 项，错误 %v", len(recent.Items), err)
	}
	if len(recorder.queries) < 3 {
		t.Fatalf("只记到 %d 条查询，期望历史页、最近播放首批与续取", len(recorder.queries))
	}
	for i, name := range []string{"历史页", "最近播放首批", "最近播放续取"} {
		t.Run(name, func(t *testing.T) {
			query := recorder.queries[i]
			plan := explainPlan(t, f.database, query)
			if playHistoryScan.MatchString(plan) {
				t.Errorf("仍在扫描 play_history：\n%s", plan)
			}
			if !pageAlongIndex.MatchString(plan) {
				t.Errorf("取页没有沿 play_history_track_stats_recent_idx：\n%s", plan)
			}
			if after := len(query.args) == 4; after != (name == "最近播放续取") {
				t.Errorf("参数为 %v，不是预期的查询", query.args)
			} else if after && !cursorIndexBound.MatchString(plan) {
				t.Errorf("续取没有让索引定位到游标时刻：\n%s", plan)
			}
		})
	}
}

func explainPlan(t *testing.T, database *sql.DB, query recordedQuery) string {
	t.Helper()
	rows, err := database.QueryContext(t.Context(), "EXPLAIN "+query.text, query.args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}
