package listening

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
)

// 改前的语义：本人全部播放按曲目当前的在场归属聚合到组；最近按组内最后播放时间倒序，常听按次数倒序，
// 同值再按最后播放时间倒序、组 ID 升序。
const referenceAlbumOrder = `WITH facts AS (SELECT t.id AS track_id,r.group_id,t.source_status='present' AS present
 FROM tracks t JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id)
SELECT f.group_id::text FROM play_history p JOIN facts f ON f.track_id=p.track_id WHERE p.user_id=$1::uuid AND f.present
GROUP BY f.group_id ORDER BY `

// L9：recent 沿索引分批读、frequent 在库内分页后，结果与改前的整体聚合逐页一致。
// 覆盖跨批（最近 700 条都在同一组）、并列时刻、缺失曲目、一组多版本、另一用户的播放与分页边界。
func TestPostgreSQLAlbumListsMatchFullAggregation(t *testing.T) {
	f := newListeningFixture(t)
	user, other := f.user(t), f.user(t)
	type group struct {
		release fixtureRelease
		tracks  []string
	}
	groups := make([]group, 32)
	for i := range groups {
		g := group{release: f.release(t, fmt.Sprintf("合成专辑 %02d", i))}
		g.tracks = []string{f.track(t, g.release, "甲", 180), f.track(t, g.release, "乙", 180)}
		groups[i] = g
	}
	// 第 31 组的第二个版本：两版的播放合并到同一组。
	edition := f.release(t, "合成专辑 31 再版")
	f.exec(t, `UPDATE releases SET group_id=$1::uuid WHERE id=$2::uuid`, groups[31].release.groupID, edition.releaseID)
	editionTrack := f.track(t, edition, "再版曲目", 180)
	// 第 5 组缺一首，第 6 组整组缺失。
	f.setStatus(t, groups[5].tracks[1], "missing")
	f.setStatus(t, groups[6].tracks[0], "missing")
	f.setStatus(t, groups[6].tracks[1], "missing")
	testsupport.RefreshFieldLayers(t, f.database)

	var users, tracks []string
	var times []time.Time
	play := func(userID, track string, at time.Time) {
		users, tracks, times = append(users, userID), append(tracks, track), append(times, at)
	}
	// 最近的 700 条都在第 0 组，第二个组要跨过第一批才出现。
	for i := range 700 {
		play(user, groups[0].tracks[i%2], baseTime.Add(10*time.Hour+time.Duration(i)*time.Second))
	}
	// 缺失曲目的播放时间更晚，但不计入。
	for i := range 30 {
		play(user, groups[5].tracks[1], baseTime.Add(20*time.Hour+time.Duration(i)*time.Second))
		play(user, groups[6].tracks[i%2], baseTime.Add(20*time.Hour+time.Duration(i)*time.Second))
	}
	tie := baseTime.Add(5 * time.Hour)
	for i := 1; i < len(groups); i++ {
		if i == 6 {
			continue
		}
		// 次数 1–4 轮换；第 10–19 组的最后一次播放在同一时刻，其余组错开。
		count := i%4 + 1
		last := baseTime.Add(time.Duration(i) * time.Minute)
		if i >= 10 && i < 20 {
			last = tie
		}
		for k := range count {
			play(user, groups[i].tracks[k%2], last.Add(-time.Duration(k)*time.Hour))
		}
	}
	for k := range 3 {
		play(user, editionTrack, baseTime.Add(time.Duration(k)*time.Second))
	}
	// 另一用户的大量播放不影响结果。
	for i := range 400 {
		play(other, groups[1+i%30].tracks[0], baseTime.Add(30*time.Hour+time.Duration(i)*time.Second))
	}
	// 每两条一换、分两次写入：同一首隔一条出现，次数与最后播放时间要跨语句累加，第二次写入的时间有早有晚。
	for part := range 2 {
		f.exec(t, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_at,started_at,played_seconds)
 SELECT u,tr,gen_random_uuid(),at,at-INTERVAL '120 seconds',120 FROM unnest($1::uuid[],$2::uuid[],$3::timestamptz[]) WITH ORDINALITY AS p(u,tr,at,n)
 WHERE n/2%2=$4`, users, tracks, times, part)
	}
	f.exec(t, `ANALYZE play_history`)

	for _, tc := range []struct {
		name     string
		frequent bool
		order    string
	}{
		{"recent", false, `max(p.played_at) DESC,f.group_id::text COLLATE "C"`},
		{"frequent", true, `count(*) DESC,max(p.played_at) DESC,f.group_id::text COLLATE "C"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := referenceAlbumIDs(t, f.database, referenceAlbumOrder+tc.order, user)
			if len(want) != 31 {
				t.Fatalf("参照结果 %d 组，期望 31 组（第 6 组整组缺失）", len(want))
			}
			for _, size := range []int{1, 3, 7, 10, 31, 500} {
				for offset := 0; offset <= len(want); offset += size {
					got, err := f.service.AlbumIDs(t.Context(), user, tc.frequent, size, offset)
					page := want[offset:min(offset+size, len(want))]
					if err != nil || !slices.Equal(got, page) {
						t.Fatalf("每页 %d、偏移 %d 返回 %v，期望 %v，错误 %v", size, offset, got, page, err)
					}
				}
			}
			if got, err := f.service.AlbumIDs(t.Context(), user, tc.frequent, 5, 40); err != nil || len(got) != 0 || got == nil {
				t.Fatalf("越过末尾返回 %v，错误 %v，期望空列表", got, err)
			}
		})
	}

	// recent 每批的读取能沿 play_history_user_recent_idx 按时间倒序取，不整体排序本人全部记录。
	// 合成样本只有几十首曲目，规划器会改为按曲目回查再排序；关掉顺序扫描与显式排序后，没有这个索引就只剩排序路径。
	tx, err := f.database.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, setting := range []string{`SET LOCAL enable_seqscan=off`, `SET LOCAL enable_sort=off`} {
		if _, err := tx.ExecContext(t.Context(), setting); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := tx.QueryContext(t.Context(), `EXPLAIN (COSTS OFF) `+albumPlayFacts+` SELECT p.played_at,p.id::text,f.group_id::text FROM play_history p JOIN facts f ON f.track_id=p.track_id
 WHERE p.user_id=$1::uuid AND f.present AND (p.played_at,p.id)<($3,$4::uuid) ORDER BY p.played_at DESC,p.id DESC LIMIT $2`, user, recentAlbumBatch, baseTime.Add(11*time.Hour), "ffffffff-ffff-4fff-bfff-ffffffffffff")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(plan, "\n"); !strings.Contains(text, "play_history_user_recent_idx") {
		t.Fatalf("recent 分批读取没有用 play_history_user_recent_idx：\n%s", text)
	}
}

func referenceAlbumIDs(t *testing.T, database *sql.DB, query, user string) []string {
	t.Helper()
	rows, err := database.Query(query, user)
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
