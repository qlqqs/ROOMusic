package listening

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// requireTrackStats 在一条语句里比对汇总表与按 play_history 现算的分组，再核对组数，避免两边都空时误判为一致。
func requireTrackStats(t *testing.T, database *sql.DB, step string, wantGroups int) {
	t.Helper()
	rows, err := database.QueryContext(t.Context(), `SELECT coalesce(h.user_id,s.user_id)::text,coalesce(h.track_id,s.track_id)::text,
	h.plays,h.last,s.play_count,s.last_played_at
 FROM (SELECT user_id,track_id,count(*) AS plays,max(played_at) AS last FROM play_history GROUP BY user_id,track_id) h
 FULL JOIN play_history_track_stats s ON s.user_id=h.user_id AND s.track_id=h.track_id ORDER BY 1,2`)
	if err != nil {
		t.Fatalf("%s：读取汇总：%v", step, err)
	}
	defer rows.Close()
	groups := 0
	for rows.Next() {
		var user, track string
		var plays, statPlays sql.NullInt64
		var last, statLast sql.NullTime
		if err := rows.Scan(&user, &track, &plays, &last, &statPlays, &statLast); err != nil {
			t.Fatalf("%s：读取汇总：%v", step, err)
		}
		if plays.Valid {
			groups++
		}
		if plays != statPlays || last.Valid != statLast.Valid || !last.Time.Equal(statLast.Time) {
			t.Errorf("%s：用户 %s 曲目 %s 现算为 %v 次、最后 %v，汇总表为 %v 次、最后 %v", step, user, track, plays, last, statPlays, statLast)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s：读取汇总：%v", step, err)
	}
	if groups != wantGroups {
		t.Errorf("%s：播放记录有 %d 组，期望 %d 组", step, groups, wantGroups)
	}
	if t.Failed() {
		t.FailNow()
	}
}

func (fixture *listeningFixture) record(t *testing.T, userID, trackID string) Recorded {
	t.Helper()
	recorded, err := fixture.service.Record(t.Context(), userID, uuid.New(), trackID, 120)
	if err != nil {
		t.Fatalf("记录播放：%v", err)
	}
	return recorded
}

func (fixture *listeningFixture) recordAt(t *testing.T, userID, trackID string, at time.Time) Recorded {
	t.Helper()
	recorded, err := fixture.service.RecordTrackAt(t.Context(), userID, uuid.New(), trackID, at)
	if err != nil {
		t.Fatalf("记录 %v 的播放：%v", at, err)
	}
	return recorded
}

// 每一步写入之后，汇总表都与播放记录现算的结果相同。更新没有生产入口，直接写 SQL。
func TestPostgreSQLTrackStatsFollowEveryWrite(t *testing.T) {
	f := newListeningFixture(t)
	ctx := t.Context()
	user, other := f.user(t), f.user(t)
	release := f.release(t, "合成专辑")
	a, b, c := f.track(t, release, "甲", 200), f.track(t, release, "乙", 200), f.track(t, release, "丙", 200)
	requireTrackStats(t, f.database, "没有记录", 0)

	key := uuid.New()
	for range 3 {
		if _, err := f.service.Record(ctx, user, key, a, 120); err != nil {
			t.Fatalf("记录与重放：%v", err)
		}
	}
	if plays := f.count(t, `SELECT play_count FROM play_history_track_stats WHERE user_id=$1::uuid AND track_id=$2::uuid`, user, a); plays != 1 {
		t.Fatalf("重放两次后次数为 %d，期望 1", plays)
	}
	if _, err := f.service.Record(ctx, user, key, b, 120); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("同键不同曲目返回 %v，期望 ErrIdempotencyConflict", err)
	}
	requireTrackStats(t, f.database, "首次记录、重放与同键冲突", 1)

	early := f.recordAt(t, user, a, baseTime)
	f.recordAt(t, user, b, baseTime.Add(time.Hour))
	f.recordAt(t, user, b, baseTime.Add(-time.Hour))
	f.record(t, other, a)
	f.recordAt(t, other, c, baseTime)
	requireTrackStats(t, f.database, "累加，后写入的播放时间更早", 4)

	f.exec(t, `UPDATE play_history SET played_at=$2 WHERE id=$1::uuid`, early.ID, baseTime.AddDate(1, 0, 0))
	requireTrackStats(t, f.database, "播放时间改晚", 4)
	f.exec(t, `UPDATE play_history SET played_at=$2 WHERE id=$1::uuid`, early.ID, baseTime.AddDate(-1, 0, 0))
	requireTrackStats(t, f.database, "播放时间改早", 4)
	f.exec(t, `UPDATE play_history SET track_id=$2::uuid WHERE id=$1::uuid`, early.ID, c)
	requireTrackStats(t, f.database, "一条记录改到还没有汇总的曲目", 5)
	f.exec(t, `UPDATE play_history SET track_id=$2::uuid WHERE user_id=$1::uuid AND track_id=$3::uuid`, user, a, b)
	requireTrackStats(t, f.database, "整首改到已有汇总的曲目", 4)
	f.exec(t, `UPDATE play_history SET played_at=played_at-interval '1 day'`)
	requireTrackStats(t, f.database, "一条语句更新全部记录", 4)
	f.exec(t, `UPDATE play_history SET user_id=$1::uuid WHERE user_id=$2::uuid AND track_id=$3::uuid`, user, other, c)
	requireTrackStats(t, f.database, "改到另一个用户", 3)

	f.exec(t, `DELETE FROM play_history WHERE id=(SELECT id FROM play_history WHERE user_id=$1::uuid AND track_id=$2::uuid ORDER BY played_at DESC LIMIT 1)`, user, a)
	requireTrackStats(t, f.database, "只删最近的一条", 3)
	if deleted, err := f.service.DeleteTrack(ctx, user, a); err != nil || deleted != 2 {
		t.Fatalf("删除一首返回 %d、%v，期望 2 条", deleted, err)
	}
	requireTrackStats(t, f.database, "删除一首", 2)
	if deleted, err := f.service.DeleteTrack(ctx, user, a); err != nil || deleted != 0 {
		t.Fatalf("再次删除返回 %d、%v，期望 0 条", deleted, err)
	}
	f.record(t, user, a)
	requireTrackStats(t, f.database, "删除后重新记录", 3)

	if _, err := f.service.Clear(ctx, user); err != nil {
		t.Fatalf("清空本人：%v", err)
	}
	requireTrackStats(t, f.database, "清空本人，另一用户保留", 1)
	f.exec(t, `DELETE FROM users WHERE id=$1::uuid`, other)
	requireTrackStats(t, f.database, "删除用户", 0)
}

// heldTransaction 让服务的写入停在未提交的事务里。
type heldTransaction struct{ *sql.Tx }

func (heldTransaction) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errors.New("写入路径不应另开事务")
}

// 一个写入已执行、未提交时，另一个写入在同一汇总行上等它；提交之后两边的结果都要算进汇总。
func TestPostgreSQLTrackStatsAcrossWaitingWrites(t *testing.T) {
	type write func(context.Context, *Service, string, string) error
	record := write(func(ctx context.Context, s *Service, user, track string) error {
		_, err := s.Record(ctx, user, uuid.New(), track, 120)
		return err
	})
	remove := write(func(ctx context.Context, s *Service, user, track string) error {
		_, err := s.DeleteTrack(ctx, user, track)
		return err
	})
	clearAll := write(func(ctx context.Context, s *Service, user, _ string) error {
		_, err := s.Clear(ctx, user)
		return err
	})
	f := newListeningFixture(t)
	release := f.release(t, "合成专辑")
	track, untouched := f.track(t, release, "甲", 200), f.track(t, release, "乙", 200)
	groups := 0
	for _, tc := range []struct {
		name          string
		held, waiting write
		// 每次开始前该曲目有 2 条记录，另一首有 1 条。
		wantPlays, wantGroups int
	}{
		{"记录未提交时再记录", record, record, 4, 2},
		{"记录未提交时删除一首", record, remove, 1, 2},
		{"删除一首未提交时记录", remove, record, 1, 2},
		{"记录未提交时清空", record, clearAll, 1, 1},
		{"清空未提交时记录", clearAll, record, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			user := f.user(t)
			f.recordAt(t, user, track, baseTime)
			f.recordAt(t, user, track, baseTime.Add(time.Hour))
			f.recordAt(t, user, untouched, baseTime)

			tx, err := f.database.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			var pid int
			if err := tx.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			if err := tc.held(ctx, newService(heldTransaction{tx}, f.catalog), user, track); err != nil {
				t.Fatalf("先执行的写入：%v", err)
			}
			done := make(chan error, 1)
			go func() { done <- tc.waiting(ctx, f.service, user, track) }()
			waitUntilBlockedBy(t, ctx, f.database, pid, done)
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatalf("等待的写入：%v", err)
			}
			if plays := f.count(t, `SELECT count(*) FROM play_history WHERE user_id=$1::uuid AND track_id=$2::uuid`, user, track); plays != tc.wantPlays {
				t.Fatalf("剩余 %d 条记录，期望 %d 条", plays, tc.wantPlays)
			}
			groups += tc.wantGroups
			requireTrackStats(t, f.database, tc.name, groups)
		})
	}
}

func waitUntilBlockedBy(t *testing.T, ctx context.Context, database *sql.DB, pid int, done <-chan error) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := database.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE $1::integer=ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked); err != nil {
			t.Fatalf("检查等待状态：%v", err)
		}
		if blocked {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("前一个事务提交前，后一个写入已经结束：%v", err)
		case <-ctx.Done():
			t.Fatalf("后一个写入没有进入等待：%v", ctx.Err())
		case <-ticker.C:
		}
	}
}

// 多个连接同时写同几首，另一个连接同时删除与清空：没有写入因死锁失败，结束后汇总仍一致。
func TestPostgreSQLTrackStatsUnderConcurrentWrites(t *testing.T) {
	f := newListeningFixture(t)
	user := f.user(t)
	release := f.release(t, "合成专辑")
	tracks := []string{f.track(t, release, "甲", 200), f.track(t, release, "乙", 200), f.track(t, release, "丙", 200)}
	const workers, rounds = 8, 15
	run := func(extra ...func() error) {
		t.Helper()
		start := make(chan struct{})
		errs := make(chan error, workers+len(extra))
		var wait sync.WaitGroup
		launch := func(work func() error) {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				errs <- work()
			}()
		}
		for worker := range workers {
			launch(func() error {
				for round := range rounds {
					// 时间交错递增递减，最后提交的不一定是最晚的。
					at := baseTime.Add(time.Duration((worker*7+round*11)%50) * time.Minute)
					track := tracks[0]
					if round%3 == 2 {
						track = tracks[1+worker%2]
					}
					if _, err := f.service.RecordTrackAt(t.Context(), user, uuid.New(), track, at); err != nil {
						return err
					}
				}
				return nil
			})
		}
		for _, work := range extra {
			launch(work)
		}
		close(start)
		wait.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("并发写入失败：%v", err)
			}
		}
	}

	run()
	if plays := f.count(t, `SELECT sum(play_count) FROM play_history_track_stats WHERE user_id=$1::uuid`, user); plays != workers*rounds {
		t.Fatalf("汇总次数合计 %d，期望 %d", plays, workers*rounds)
	}
	requireTrackStats(t, f.database, "同时记录同几首", len(tracks))

	run(func() error {
		for round := range rounds {
			if _, err := f.service.DeleteTrack(t.Context(), user, tracks[round%len(tracks)]); err != nil {
				return err
			}
			if round%4 == 3 {
				if _, err := f.service.Clear(t.Context(), user); err != nil {
					return err
				}
			}
		}
		return nil
	})
	remaining := f.count(t, `SELECT count(DISTINCT track_id) FROM play_history`)
	requireTrackStats(t, f.database, "记录、删除一首与清空同时进行", remaining)
}
