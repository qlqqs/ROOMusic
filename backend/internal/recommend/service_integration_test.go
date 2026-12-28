package recommend

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

// 固定输入与种子时，按索引下标处理的结果与整池排序的旧写法一致。
func TestPostgreSQLDailyMixMatchesFullSort(t *testing.T) {
	const size = 600
	rng := rand.New(rand.NewPCG(20, 26))
	tracks := make([]mixTrack, size)
	for i := range tracks {
		track := mixTrack{album: rng.IntN(260), artist: rng.IntN(130), title: fmt.Sprintf("曲目 %d", rng.IntN(60)), genre: rng.IntN(9) - 1}
		if rng.IntN(5) > 0 {
			// 围绕几个方向分布，含相反方向，使相似度有正有负。
			track.vector[rng.IntN(5)] = float32(1 - 2*rng.IntN(2))
			for d := range 5 {
				track.vector[d] += float32(rng.IntN(5)-2) / 8
			}
		}
		tracks[i] = track
	}
	library := newMixLibrary(t, tracks)
	dates := []string{"", "", "", "2026-12-03", "2026-12-06", "2026-12-08", mixDate}
	full, insufficient, cold := 0, 0, 0
	for _, visible := range []int{size, 90, 14} {
		library.exec(`UPDATE tracks SET source_status=CASE WHEN position<=$1 THEN 'present' ELSE 'missing' END`, visible)
		idx := library.index()
		if idx.Len() != visible {
			t.Fatalf("索引 %d 首，期望 %d 首", idx.Len(), visible)
		}
		all := make([]int32, idx.Len())
		for i := range all {
			all[i] = int32(i)
		}
		sounds, err := idx.Sounds(t.Context(), all)
		if err != nil {
			t.Fatal(err)
		}
		genres, err := idx.MainGenres(t.Context(), func(int32) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		for round := range 80 {
			// 个人记录从没有到覆盖大半曲库，其中一部分轮次没有口味。
			taste := rng.IntN(4) > 0
			share := []float64{0, 0.02, 0.2, 0.7}[rng.IntN(4)]
			record := func(c candidate) candidate {
				c.daysSincePlay = []float64{0, 5, 13.99, 14, 40, 90}[rng.IntN(6)]
				c.plays = rng.IntN(5)
				c.blocked = rng.IntN(10) == 0
				c.lastMix = dates[rng.IntN(len(dates))]
				if taste && rng.IntN(3) > 0 {
					c.weight = float64(rng.IntN(9)) / 2
				}
				return c
			}
			var listed []*candidate
			var reference []*referenceTrack
			for _, at := range all {
				c := candidate{TrackIdentity: idx.Identity(at), at: at, indexed: true, daysSincePlay: 90}
				if rng.Float64() < share {
					c = record(c)
					listed = append(listed, &c)
				}
				reference = append(reference, &referenceTrack{candidate: c, sound: sounds[at], genre: genres[at]})
			}
			for i := range rng.IntN(40) {
				// 未分析的曲目只作熟悉候选，标识与索引内的曲目交错。
				id := fmt.Sprintf("00000000-0000-4000-8000-%012dx", rng.IntN(size))
				c := record(candidate{TrackIdentity: similar.TrackIdentity{ID: id + fmt.Sprint(i), Album: fmt.Sprint("pending", i), Artist: fmt.Sprint("pending", i/3), Title: "pending"}})
				listed = append(listed, &c)
				reference = append(reference, &referenceTrack{candidate: c})
			}
			rng.Shuffle(len(listed), func(i, j int) { listed[i], listed[j] = listed[j], listed[i] })
			hasTaste := slices.ContainsFunc(listed, func(c *candidate) bool { return !c.blocked && c.weight > 0 })
			generation := round + 1
			wantIDs, wantFresh := referenceGenerate(reference, "user", mixDate, generation)
			ids, fresh, err := generate(t.Context(), idx, listed, "user", mixDate, generation)
			if err != nil || !slices.Equal(ids, wantIDs) || !slices.Equal(fresh, wantFresh) {
				t.Fatalf("%d 首曲库第 %d 轮（个人记录 %d 项，有口味 %t）：选出 %d 首（新歌 %d），期望 %d 首（新歌 %d），错误 %v\n%v\n%v",
					visible, round, len(listed), hasTaste, len(ids), len(fresh), len(wantIDs), len(wantFresh), err, ids, wantIDs)
			}
			switch {
			case len(ids) == mixSize:
				full++
			case len(ids) == 0:
				insufficient++
			}
			if !hasTaste {
				cold++
			}
		}
	}
	if full < 20 || insufficient < 20 || cold < 20 {
		t.Fatalf("满额 %d 轮、不足 %d 轮、无口味 %d 轮，三种情况都应覆盖", full, insufficient, cold)
	}
}

// 近期推荐过的曲目即使没有播放、收藏或评分也要带上日期，未分析且无口味的不作候选。
func TestPostgreSQLDailyMixCandidatesIncludeRecentMixes(t *testing.T) {
	library := newMixLibrary(t, distinctTracks(5, nil))
	library.exec(`DELETE FROM track_embeddings WHERE track_id=ANY($1::text[]::uuid[])`, library.ids[3:])
	library.exec(`INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, library.user, library.ids[4])
	for date, ids := range map[string][]string{
		"2026-12-01": {library.ids[0]},
		"2026-12-02": {library.ids[1], library.ids[3], library.ids[4]},
		"2026-12-08": {library.ids[1]},
	} {
		library.exec(`INSERT INTO daily_mixes(user_id,mix_date,generation,track_ids,fresh_track_ids) VALUES($1,$2::date,1,$3::text[]::uuid[],'{}')`, library.user, date, ids)
	}
	tx, err := library.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	listed, err := candidates(t.Context(), tx, library.index(), library.user, mixDate, time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range listed {
		got[c.ID] = fmt.Sprintf("%s indexed=%t weight=%g", c.lastMix, c.indexed, c.weight)
	}
	want := map[string]string{
		library.ids[1]: "2026-12-08 indexed=true weight=0",
		library.ids[4]: "2026-12-02 indexed=false weight=2",
	}
	if len(got) != len(want) || got[library.ids[1]] != want[library.ids[1]] || got[library.ids[4]] != want[library.ids[4]] {
		t.Fatalf("候选 %v，期望 %v", got, want)
	}
}

func (l *mixLibrary) saved() (generation int, ids []string) {
	l.t.Helper()
	tx, err := l.db.BeginTx(l.t.Context(), nil)
	if err != nil {
		l.t.Fatal(err)
	}
	defer tx.Rollback()
	m, err := readMix(l.t.Context(), tx, l.user, mixDate)
	if err != nil {
		l.t.Fatal(err)
	}
	return m.Generation, m.ids
}

// 选曲期间另一处先保存了结果：首次读取改用已保存的一批，换批在新的一批上再换。
func TestPostgreSQLDailyMixRestartsWhenGenerationChanges(t *testing.T) {
	library := newMixLibrary(t, distinctTracks(180, nil))
	other := library.service(nil)
	var calls int
	var interfere func()
	service := library.service(func() {
		calls++
		// 第一次是读取，第二次是保存：在保存核对代次之前插入另一处的结果。
		if calls == 2 && interfere != nil {
			interfere()
		}
	})
	idx := library.index()

	// 直接保存过期的计划只返回冲突，不改动已有结果。
	_, plan, err := other.load(t.Context(), library.user, false, true, idx)
	if err != nil || plan == nil {
		t.Fatalf("读取计划：%v", err)
	}
	stale, staleFresh, err := generate(t.Context(), idx, plan.listed, library.user, mixDate, 1)
	if err != nil {
		t.Fatal(err)
	}
	var first *Mix
	interfere = func() {
		if first, err = other.generateMix(t.Context(), library.user, false, true, idx); err != nil {
			t.Error(err)
		}
	}
	got, err := service.generateMix(t.Context(), library.user, false, true, idx)
	if err != nil || got == nil || first == nil || got.Generation != 1 || got.PlaylistID != first.PlaylistID || calls != 3 {
		t.Fatalf("首次读取得到 %+v，先保存的为 %+v，调用 %d 次，错误 %v", got, first, calls, err)
	}
	_, firstIDs := library.saved()
	reversed := slices.Clone(stale)
	slices.Reverse(reversed)
	if _, err := other.store(t.Context(), library.user, false, true, plan.mix, reversed, staleFresh); !errors.Is(err, errMixChanged) {
		t.Fatalf("保存过期计划返回 %v", err)
	}
	if generation, ids := library.saved(); generation != 1 || !slices.Equal(ids, firstIDs) {
		t.Fatalf("过期计划改动了已保存的第 %d 代", generation)
	}

	calls = 0
	var secondIDs []string
	interfere = func() {
		if _, err := other.generateMix(t.Context(), library.user, true, true, idx); err != nil {
			t.Error(err)
		}
		_, secondIDs = library.saved()
	}
	got, err = service.generateMix(t.Context(), library.user, true, true, idx)
	if err != nil || got == nil || got.Generation != 3 || calls != 4 {
		t.Fatalf("换批得到 %+v，调用 %d 次，错误 %v", got, calls, err)
	}
	generation, thirdIDs := library.saved()
	if generation != 3 || len(thirdIDs) != mixSize || slices.ContainsFunc(thirdIDs, func(id string) bool { return slices.Contains(secondIDs, id) }) {
		t.Fatalf("第 %d 代没有排除先保存的第 2 代", generation)
	}
	if n := library.count(`SELECT revision FROM personal_playlists WHERE id=$1`, got.PlaylistID); n != 3 {
		t.Fatalf("歌单版本 %d，期望 3", n)
	}
}

// 同一账号的并发请求只选曲一次，其余等到后直接用已保存的结果。
func TestPostgreSQLDailyMixConcurrentRequestsGenerateOnce(t *testing.T) {
	library := newMixLibrary(t, distinctTracks(80, nil))
	var calls atomic.Int32
	service := library.service(func() { calls.Add(1) })
	if err := service.sonic.WithRecommendationIndex(t.Context(), func(*similar.Index) error { return nil }); err != nil {
		t.Fatal(err)
	}
	calls.Store(0)
	// 占住生成的次序，等全部请求都确认需要生成后再放行。
	service.turn <- struct{}{}
	const requests = 4
	mixes := make([]*Mix, requests)
	var group sync.WaitGroup
	for i := range requests {
		group.Go(func() {
			var err error
			if mixes[i], err = service.DailyMix(t.Context(), library.user, false); err != nil {
				t.Error(err)
			}
		})
	}
	// 每个请求先核对一次是否需要生成，再取一次索引。
	deadline := time.Now().Add(10 * time.Second)
	for calls.Load() < 2*requests {
		if time.Now().After(deadline) {
			t.Fatalf("只有 %d 次可用性检查", calls.Load())
		}
		time.Sleep(time.Millisecond)
	}
	// 轮到之前谁也不能开始读取和选曲。
	time.Sleep(100 * time.Millisecond)
	if got := calls.Load(); got != 2*requests {
		t.Fatalf("还没轮到就继续生成，可用性检查 %d 次", got)
	}
	<-service.turn
	group.Wait()
	for _, mix := range mixes {
		if mix == nil || mix.Generation != 1 || mix.PlaylistID != mixes[0].PlaylistID || mix.TrackCount != mixSize {
			t.Fatalf("并发请求得到 %+v", mix)
		}
	}
	// 轮到时各读取一次，只有第一个还要保存。
	if got := calls.Load(); got != 3*requests+1 {
		t.Fatalf("可用性检查 %d 次，期望 %d 次，即只保存一次", got, 3*requests+1)
	}
	if n := library.count(`SELECT revision FROM personal_playlists WHERE user_id=$1 AND system_kind='daily_mix'`, library.user); n != 1 {
		t.Fatalf("歌单版本 %d，期望 1", n)
	}
}

// 索引滞后时选出的曲目可能已被移除：保存前去掉，剩余不足 10 首按不足处理。
func TestPostgreSQLDailyMixDropsRemovedTracksBeforeSaving(t *testing.T) {
	library := newMixLibrary(t, distinctTracks(120, nil))
	service := library.service(nil)
	idx := library.index()
	choose := func(refresh bool) (*mixPlan, []string, []string) {
		t.Helper()
		_, plan, err := service.load(t.Context(), library.user, refresh, true, idx)
		if err != nil || plan == nil {
			t.Fatalf("读取计划：%v", err)
		}
		ids, fresh, err := generate(t.Context(), idx, plan.listed, library.user, mixDate, plan.mix.Generation+1)
		if err != nil || len(ids) != mixSize {
			t.Fatalf("选出 %d 首，错误 %v", len(ids), err)
		}
		return plan, ids, fresh
	}
	remove := func(ids []string) {
		library.exec(`UPDATE tracks SET source_status='missing' WHERE id=ANY($1::text[]::uuid[])`, ids)
	}
	restore := func() { library.exec(`UPDATE tracks SET source_status='present'`) }

	// 首次生成就不足时不留结果，并清掉遗留的歌单。
	plan, ids, fresh := choose(false)
	library.exec(`INSERT INTO personal_playlists(id,user_id,name,system_kind) VALUES(gen_random_uuid(),$1,'daily','daily_mix')`, library.user)
	remove(ids[:mixSize-minimumMix+1])
	if mix, err := service.store(t.Context(), library.user, false, true, plan.mix, slices.Clone(ids), slices.Clone(fresh)); mix != nil || err != nil {
		t.Fatalf("只剩 %d 首时返回 %+v，错误 %v", minimumMix-1, mix, err)
	}
	if n := library.count(`SELECT (SELECT count(*) FROM daily_mixes)+(SELECT count(*) FROM personal_playlists)`); n != 0 {
		t.Fatalf("不足 10 首时留下 %d 条记录", n)
	}

	// 删掉一首、停用一首、缺失其余，剩余 10 首仍按原次序保存。
	restore()
	library.exec(`DELETE FROM tracks WHERE id=$1`, ids[0])
	library.exec(`INSERT INTO library_roots(id,path,status) VALUES('00000000-0000-4000-9000-000000000001','/synthetic/disabled','disabled')`)
	library.exec(`UPDATE tracks SET source_root_id='00000000-0000-4000-9000-000000000001' WHERE id=$1`, ids[1])
	remove(ids[2 : mixSize-minimumMix])
	mix, err := service.store(t.Context(), library.user, false, true, plan.mix, slices.Clone(ids), slices.Clone(fresh))
	if err != nil || mix == nil || mix.TrackCount != minimumMix {
		t.Fatalf("剩余 10 首时返回 %+v，错误 %v", mix, err)
	}
	kept := ids[mixSize-minimumMix:]
	if generation, saved := library.saved(); generation != 1 || !slices.Equal(saved, kept) || !slices.Equal(sortedIDs(mix.FreshTrackIDs), sortedIDs(kept)) {
		t.Fatalf("保存的第 %d 代为 %v，新歌 %v，期望 %v", generation, saved, mix.FreshTrackIDs, kept)
	}

	// 换批不足时保留上一批。
	library.exec(`UPDATE tracks SET source_status='present'`)
	plan, ids, fresh = choose(true)
	remove(ids[:mixSize-minimumMix+1])
	if mix, err := service.store(t.Context(), library.user, true, true, plan.mix, ids, fresh); mix != nil || err != nil {
		t.Fatalf("换批不足时返回 %+v，错误 %v", mix, err)
	}
	if generation, saved := library.saved(); generation != 1 || !slices.Equal(saved, kept) {
		t.Fatalf("换批不足时改动了第 %d 代", generation)
	}
}

func sortedIDs(ids []string) []string { return slices.Sorted(slices.Values(ids)) }

// withIndexFile 让服务使用数据目录里的索引文件并完成装入。返回的 damage 截断文件，使之后的向量读取失败；
// rebuilt 判断文件是否已重新写全。
func (l *mixLibrary) withIndexFile(service *Service, logger *slog.Logger) (damage func(), rebuilt func() bool) {
	l.t.Helper()
	data := l.t.TempDir()
	service.sonic.WithBackground(l.t.Context(), data, logger)
	if err := service.sonic.Refresh(l.t.Context()); err != nil {
		l.t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(data, "cache", "similar", "*.idx"))
	if err != nil || len(files) != 1 {
		l.t.Fatalf("索引文件 %v，错误 %v", files, err)
	}
	size := func() int64 {
		info, err := os.Stat(files[0])
		if err != nil {
			l.t.Error(err)
			return 0
		}
		return info.Size()
	}
	full := size()
	return func() {
		if err := os.Truncate(files[0], 200); err != nil {
			l.t.Error(err)
		}
	}, func() bool { return size() == full }
}

// 调度时索引文件已损坏：重建后全部活跃账号照常生成。
func TestPostgreSQLDailyMixScheduleRecoversFromDamagedIndexFile(t *testing.T) {
	library := newMixLibrary(t, distinctTracks(120, nil))
	users := []string{library.user, uuid.New(), uuid.New()}
	for i, user := range users {
		if i > 0 {
			library.exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'synthetic','user')`, user, fmt.Sprintf("listener-%d", i))
		}
		library.exec(`INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, user, library.ids[i])
	}
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, nil))
	service := library.service(nil)
	damage, rebuilt := library.withIndexFile(service, logger)
	damage()
	if err := service.generateActive(t.Context(), service.clock.Now(), logger); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), "recommend.generate_failed") {
		t.Errorf("有账号生成失败：%s", log.String())
	}
	for _, user := range users {
		if n := library.count(`SELECT count(*) FROM daily_mixes m JOIN personal_playlists p ON p.user_id=m.user_id AND p.system_kind='daily_mix'
 WHERE m.user_id=$1 AND m.mix_date=$2::date AND m.generation=1 AND p.revision=1 AND cardinality(m.track_ids)=$3`, user, mixDate, mixSize); n != 1 {
			t.Errorf("账号 %s 有 %d 份当日推荐，期望 1 份", user, n)
		}
	}
	if !rebuilt() {
		t.Error("索引文件没有重建")
	}
}

// 取得索引之后文件才损坏：同一次请求内重建并返回结果，只保存一代。
func TestPostgreSQLDailyMixRecoversWhenIndexFileDamagedMidRequest(t *testing.T) {
	library := newMixLibrary(t, distinctTracks(120, nil))
	calls := 0
	var damage func()
	service := library.service(func() {
		calls++
		// 依次是核对是否需要生成、取索引、读取候选：此时已拿到索引，还没有读向量。
		if calls == 3 && damage != nil {
			damage()
		}
	})
	library.exec(`INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, library.user, library.ids[0])
	truncate, rebuilt := library.withIndexFile(service, slog.New(slog.DiscardHandler))
	damage, calls = truncate, 0
	mix, err := service.DailyMix(t.Context(), library.user, false)
	if err != nil || mix == nil || mix.Generation != 1 || mix.TrackCount != mixSize {
		t.Fatalf("损坏后的请求得到 %+v，错误 %v", mix, err)
	}
	// 重试再取索引、读取候选各一次，最后保存一次。
	if calls != 6 || !rebuilt() {
		t.Fatalf("可用性检查 %d 次，期望 6 次；文件已重建 %t", calls, rebuilt())
	}
	if generation, ids := library.saved(); generation != 1 || len(ids) != mixSize {
		t.Fatalf("保存了第 %d 代，共 %d 首", generation, len(ids))
	}
}
