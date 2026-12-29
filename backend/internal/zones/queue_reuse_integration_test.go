package zones_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

// statementLog 记录播放区服务发出的摘要读取与播放区写入，按语句计数，不靠耗时判断。
type statementLog struct {
	mu          sync.Mutex
	summaries   []int // 每条摘要读取请求的曲目数。
	zoneUpdates []string
}

func (l *statementLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case strings.Contains(data.SQL, "selected_tracks AS MATERIALIZED"):
		size := -1
		for _, arg := range data.Args {
			if ids, ok := arg.([]string); ok {
				size = len(ids)
			}
		}
		l.summaries = append(l.summaries, size)
	case strings.HasPrefix(data.SQL, "UPDATE playback_zones"):
		l.zoneUpdates = append(l.zoneUpdates, data.SQL)
	}
	return ctx
}
func (l *statementLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// take 返回上次以来的记录并清空。
func (l *statementLog) take() (summaries []int, zoneUpdates []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	summaries, zoneUpdates = l.summaries, l.zoneUpdates
	l.summaries, l.zoneUpdates = nil, nil
	return summaries, zoneUpdates
}

type queueReuseFixture struct {
	*controlFixture
	log     *statementLog
	release string
}

func newQueueReuseFixture(t *testing.T, trackCount int) *queueReuseFixture {
	t.Helper()
	f := &queueReuseFixture{controlFixture: newControlFixtureWithTracks(t, 1), log: &statementLog{}}
	extra := make([]string, trackCount-1)
	for i := range extra {
		extra[i] = uuid.New()
	}
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,duration_seconds)
 SELECT x.id,t.medium_id,x.n+1,'合成曲目 '||x.n,t.artist,t.source_root_id,'extra-'||x.n||'.flac',t.observed_at,180
 FROM tracks t CROSS JOIN unnest($1::text[]::uuid[]) WITH ORDINALITY AS x(id,n)`, extra)
	f.tracks = append(f.tracks, extra...)
	var schema string
	if err := f.db.QueryRow(`SELECT current_schema(),(SELECT id::text FROM releases)`).Scan(&schema, &f.release); err != nil {
		t.Fatal(err)
	}
	testsupport.RefreshFieldLayers(t, f.db, f.release)

	scoped, err := postgrestest.ScopedURL(postgrestest.BaseURL(t), schema)
	if err != nil {
		t.Fatal(err)
	}
	config, err := pgx.ParseConfig(scoped)
	if err != nil {
		t.Fatal(err)
	}
	config.Tracer = f.log
	config.RuntimeParams["jit"] = "off"
	f.db = stdlib.OpenDB(*config)
	db := f.db
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	f.restart(t)
	return f
}

// restart 换成从库里重新加载、摘要缓存为空的服务。
func (f *queueReuseFixture) restart(t *testing.T) {
	t.Helper()
	outputService(t, f.controlFixture, f.renderer)
}

func (f *queueReuseFixture) run(t *testing.T, user controlUser, zoneID string, command zones.Command) zones.CommandResult {
	t.Helper()
	result, err := f.service.Command(t.Context(), user.id, zoneID, command)
	if err != nil {
		t.Fatalf("命令 %s：%v", command.Command, err)
	}
	return result
}

func (f *queueReuseFixture) entries(t *testing.T, user controlUser, zoneID string) []zones.QueueEntry {
	t.Helper()
	result, err := f.service.ReadQueue(t.Context(), user.id, zoneID)
	if err != nil {
		t.Fatal(err)
	}
	return result.Entries
}

// direct 绕过播放区服务直接读摘要，作为复用结果的对照。
func (f *queueReuseFixture) direct(t *testing.T, ids ...string) map[string]catalog.TrackSummary {
	t.Helper()
	result := map[string]catalog.TrackSummary{}
	for batch := range slices.Chunk(ids, 1000) {
		tracks, err := catalog.NewStore(f.db).LoadTrackSummaries(t.Context(), batch)
		if err != nil {
			t.Fatal(err)
		}
		maps.Copy(result, tracks)
	}
	f.log.take()
	return result
}

// stored 读库里保存的播放区，不经过服务内存。
func (f *queueReuseFixture) stored(t *testing.T, user controlUser, zoneID string) zones.PersistedZone {
	t.Helper()
	state, err := zones.LoadUser(t.Context(), f.db, user.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, zone := range state.Zones {
		if zone.ZoneID == zoneID {
			return zone
		}
	}
	t.Fatalf("库里没有播放区 %s", zoneID)
	return zones.PersistedZone{}
}

func requireSameQueueState(t *testing.T, step string, got, want queue.State) {
	t.Helper()
	if got.CurrentEntryID != want.CurrentEntryID || got.Mode != want.Mode || !slices.Equal(got.Entries, want.Entries) ||
		!slices.Equal(got.History, want.History) || !slices.Equal(got.Bag, want.Bag) {
		t.Fatalf("%s：队列状态不一致\n实际 %+v\n期望 %+v", step, got, want)
	}
}

// requireStored 核对库里的队列状态与内存相同，返回这份状态。
func (f *queueReuseFixture) requireStored(t *testing.T, step string, user controlUser, zoneID string) queue.State {
	t.Helper()
	memory := zones.QueueStateProbe(t, f.service, user.id, zoneID)
	requireSameQueueState(t, step, f.stored(t, user, zoneID).Queue, memory)
	return memory
}

func TestPostgreSQLZonesSummaryReuse(t *testing.T) {
	const queued = 2500
	f := newQueueReuseFixture(t, queued+1)
	user := f.user(t, "user")
	device := f.device(t, user, false)
	zoneID := device.Zone.ZoneID
	f.run(t, user, zoneID, zones.Command{Command: "replace_queue", TrackIDs: f.tracks[:queued]})
	f.restart(t)
	want := f.direct(t, f.tracks...)
	entries := zones.QueueStateProbe(t, f.service, user.id, zoneID).Entries
	if len(entries) != queued || len(want) != queued+1 {
		t.Fatalf("夹具有 %d 个条目、%d 首摘要", len(entries), len(want))
	}

	commands := []zones.Command{
		{Command: "seek", PositionSeconds: 10}, {Command: "play"}, {Command: "pause"}, {Command: "play"}, {Command: "next"},
		{Command: "seek", PositionSeconds: 30}, {Command: "previous"}, {Command: "next"}, {Command: "pause"}, {Command: "stop"},
		{Command: "play"}, {Command: "next"}, {Command: "set_mode", Mode: queue.ModeShuffle}, {Command: "next"}, {Command: "next"},
		{Command: "previous"}, {Command: "seek", PositionSeconds: 5}, {Command: "pause"},
		{Command: "set_mode", Mode: queue.ModeSequential}, {Command: "play_entry", EntryID: entries[queued-1].EntryID},
	}
	if len(commands) != 20 {
		t.Fatalf("应连发 20 条命令，实际 %d 条", len(commands))
	}
	for i, command := range commands {
		result := f.run(t, user, zoneID, command)
		var expected []int
		if i == 0 {
			expected = []int{1000, 1000, 500}
		}
		if reads, _ := f.log.take(); !slices.Equal(reads, expected) {
			t.Fatalf("第 %d 条命令 %s 的摘要读取批次 = %v，期望 %v", i+1, command.Command, reads, expected)
		}
		current := result.Zone.Current
		if current == nil || !reflect.DeepEqual(current.Track, want[current.Track.TrackID]) {
			t.Fatalf("第 %d 条命令 %s 返回的当前项 = %+v", i+1, command.Command, current)
		}
		if i == 0 {
			f.output(t, user, device.Device.DeviceID, true, nil)
			if reads, _ := f.log.take(); len(reads) != 0 {
				t.Fatalf("设备上线又读了摘要：%v", reads)
			}
		}
	}
	projected := f.entries(t, user, zoneID)
	if len(projected) != queued {
		t.Fatalf("队列投影有 %d 项", len(projected))
	}
	for i, entry := range projected {
		if entry.EntryID != entries[i].EntryID || !reflect.DeepEqual(entry.Track, want[entries[i].TrackID]) {
			t.Fatalf("队列第 %d 项与直接读取的摘要不同：%+v", i, entry)
		}
	}
	if reads, _ := f.log.take(); len(reads) != 0 {
		t.Fatalf("读队列又读了摘要：%v", reads)
	}
	// 新加入的一首只读它自己。
	f.run(t, user, zoneID, zones.Command{Command: "enqueue", TrackIDs: f.tracks[queued-1:]})
	if reads, _ := f.log.take(); !slices.Equal(reads, []int{1}) {
		t.Fatalf("加入一首新曲目的摘要读取批次 = %v，期望 [1]", reads)
	}
}

func TestPostgreSQLZonesSummaryInvalidation(t *testing.T) {
	f := newQueueReuseFixture(t, 3)
	user := f.user(t, "admin")
	zoneID := f.device(t, user, false).Zone.ZoneID
	f.run(t, user, zoneID, zones.Command{Command: "replace_queue", TrackIDs: f.tracks})
	current := f.tracks[0]

	operation := func(kind, target, targetID string) string {
		t.Helper()
		id := uuid.New()
		f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1,$2,$3,$4,$5,gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture')`, id, user.id, kind, target, targetID)
		return id
	}
	artist := uuid.New()
	f.exec(t, `INSERT INTO artists(id,initial_name) VALUES($1,'测试艺人')`, artist)
	artworkOperation := operation("artist_external_artwork", "artist", artist)
	reviewOperation := operation("release_issue_review", "release", f.release)
	// 封面取值已指向艺人外部封面的存储键，封面行写入后才能显示。
	f.exec(t, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,'artwork','external','fanarttv',50,'{"ref":"synthetic-cover.png"}',true,true)`, f.release)

	versions := func() map[string]int64 {
		t.Helper()
		var c, i, s, m, n int64
		if err := f.db.QueryRow(`SELECT catalog,indexes,sonic,merge_inputs,inbox FROM catalog_read_versions WHERE id`).Scan(&c, &i, &s, &m, &n); err != nil {
			t.Fatal(err)
		}
		return map[string]int64{"catalog": c, "indexes": i, "sonic": s, "merge_inputs": m, "inbox": n}
	}
	seek := func() (catalog.TrackSummary, []int) {
		t.Helper()
		f.log.take()
		result := f.run(t, user, zoneID, zones.Command{Command: "seek", PositionSeconds: 1})
		reads, _ := f.log.take()
		if result.Zone.Current == nil {
			t.Fatal("命令结果缺少当前项")
		}
		return result.Zone.Current.Track, reads
	}
	for _, tc := range []struct {
		name, domain string
		write        func()
		check        func(before, after catalog.TrackSummary) bool
	}{
		{"艺人外部封面", "indexes", func() {
			f.exec(t, `INSERT INTO artist_external_artworks(artist_id,storage_key,mime,width,height,source,source_url,operation_id)
 VALUES($1,'synthetic-cover.png','image/png',640,480,'fanarttv','https://example.org/cover',$2)`, artist, artworkOperation)
		}, func(before, after catalog.TrackSummary) bool {
			return before.Release.Artwork == nil && after.Release.Artwork != nil
		}},
		{"分析得出的时长", "merge_inputs", func() {
			f.exec(t, `INSERT INTO track_analyses(track_id,analyzer_version,status,duration_ms,waveform)
 VALUES($1,1,'done',150000,decode('00','hex'))`, current)
		}, func(before, after catalog.TrackSummary) bool {
			return before.DurationSeconds != nil && *before.DurationSeconds == 180 && after.DurationSeconds != nil && *after.DurationSeconds == 150
		}},
		{"新增待处理问题", "inbox", func() {
			f.exec(t, `INSERT INTO catalog_attention_items(release_id,field,kind,basis) VALUES($1,'grouping','grouping','{}')`, f.release)
		}, func(before, after catalog.TrackSummary) bool {
			return after.Release.AttentionCount == before.Release.AttentionCount+1
		}},
		{"核对问题", "inbox", func() {
			f.exec(t, `INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id) VALUES($1,'grouping','{}',$2)`, f.release, reviewOperation)
		}, func(before, after catalog.TrackSummary) bool {
			return after.Release.AttentionCount == before.Release.AttentionCount-1
		}},
		// 重算取值表会清掉上面直接写入的封面取值，放在最后。
		{"改标题", "catalog", func() {
			f.exec(t, `UPDATE tracks SET title='改后的标题' WHERE id=$1`, current)
			testsupport.RefreshFieldLayers(t, f.db, f.release)
		}, func(before, after catalog.TrackSummary) bool {
			return before.Title == "合成曲目" && after.Title == "改后的标题"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seek()
			before, reads := seek()
			if len(reads) != 0 {
				t.Fatalf("目录没变时读了摘要：%v", reads)
			}
			old := versions()
			tc.write()
			changed := versions()
			if changed[tc.domain] == old[tc.domain] {
				t.Fatalf("写入没有推进 %s", tc.domain)
			}
			// 除标题外，每处写入只推进自己的域，键里少一个域就会失败。
			if tc.domain != "catalog" {
				changed[tc.domain] = old[tc.domain]
				if !maps.Equal(changed, old) {
					t.Fatalf("写入还推进了其他域：%v → %v", old, changed)
				}
			}
			after, reads := seek()
			if !slices.Equal(reads, []int{len(f.tracks)}) {
				t.Fatalf("写入后的摘要读取批次 = %v，期望整队 %d 首重读一次", reads, len(f.tracks))
			}
			if !tc.check(before, after) {
				t.Fatalf("摘要没有跟着更新：\n写入前 %+v\n写入后 %+v", before, after)
			}
			if want := f.direct(t, current)[current]; !reflect.DeepEqual(after, want) {
				t.Fatalf("摘要 = %+v，直接读取为 %+v", after, want)
			}
		})
	}
	t.Run("音乐目录设置不影响摘要", func(t *testing.T) {
		seek()
		old := versions()
		f.exec(t, `UPDATE library_roots SET revision=revision+1`)
		if versions()["sonic"] == old["sonic"] {
			t.Fatal("写入没有推进 sonic")
		}
		if _, reads := seek(); len(reads) != 0 {
			t.Fatalf("不进摘要的域变化后读了摘要：%v", reads)
		}
	})
}

// removeTracks 走目录移除的次序：同一事务移除条目、删除曲目，提交后返回发布函数。
func (f *queueReuseFixture) removeTracks(t *testing.T, ids ...string) func() {
	t.Helper()
	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	publish, err := f.service.RemoveTrackEntries(t.Context(), tx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), `DELETE FROM tracks WHERE id=ANY($1::text[]::uuid[])`, ids); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if publish == nil {
		t.Fatal("移除了条目却没有返回发布函数")
	}
	return publish
}

func TestPostgreSQLZonesSummaryDeletedTrack(t *testing.T) {
	f := newQueueReuseFixture(t, 3)
	user := f.user(t, "user")
	zoneID := f.device(t, user, false).Zone.ZoneID
	deleted, kept := f.tracks[0], f.tracks[1:]
	f.run(t, user, zoneID, zones.Command{Command: "replace_queue", TrackIDs: f.tracks})
	if entries := f.entries(t, user, zoneID); len(entries) != 3 || entries[0].Track.TrackID != deleted {
		t.Fatalf("删除前的队列 = %+v", entries)
	}
	publish := f.removeTracks(t, deleted)

	// 提交后、发布前，内存队列还留着这个条目：摘要须按已删除处理，不能用缓存里的旧内容。
	if _, err := f.service.ReadQueue(t.Context(), user.id, zoneID); !errors.Is(err, zones.ErrDatabaseUnavailable) {
		t.Fatalf("含已删除曲目的队列投影错误 = %v，期望 ErrDatabaseUnavailable", err)
	}
	snapshot, err := f.service.Snapshot(t.Context(), user.id)
	if err != nil || len(snapshot.Zones) != 1 || snapshot.Zones[0].Current != nil {
		t.Fatalf("已删除的当前项仍有摘要：%+v，错误 %v", snapshot.Zones, err)
	}
	publish()
	requireKept := func(step string) {
		t.Helper()
		entries := f.entries(t, user, zoneID)
		if len(entries) != 2 || entries[0].Track.TrackID != kept[0] || entries[1].Track.TrackID != kept[1] {
			t.Fatalf("%s的队列 = %+v", step, entries)
		}
	}
	requireKept("发布后")
	for _, ids := range [][]string{{deleted}, {kept[0], deleted}} {
		if _, err := f.service.Command(t.Context(), user.id, zoneID, zones.Command{Command: "replace_queue", TrackIDs: ids}); !errors.Is(err, zones.ErrTrackNotFound) {
			t.Fatalf("用已删除的曲目替换队列，错误 = %v，期望 ErrTrackNotFound", err)
		}
	}
	requireKept("替换失败后")
}

func TestPostgreSQLZonesClientQueueKeepsEntries(t *testing.T) {
	f := newQueueReuseFixture(t, 3)
	user := f.user(t, "user")
	_, zone, err := f.service.EnsureClientDevice(t.Context(), user.id, "合成客户端")
	if err != nil {
		t.Fatal(err)
	}
	zoneID := zone.ZoneID
	rows := func() []string {
		t.Helper()
		result, err := f.db.Query(`SELECT concat_ws(' ',position,entry_id,track_id,xmin,ctid) FROM playback_queue_entries WHERE zone_id=$1 ORDER BY position`, zoneID)
		if err != nil {
			t.Fatal(err)
		}
		defer result.Close()
		var lines []string
		for result.Next() {
			var line string
			if err := result.Scan(&line); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		if err := result.Err(); err != nil {
			t.Fatal(err)
		}
		return lines
	}
	sub := outputSubscribe(t, f.controlFixture, user)
	save := func(ids []string, index int, seconds float64, events ...string) {
		t.Helper()
		f.clock.set(f.clock.current().Add(time.Second))
		if err := f.service.SaveClientQueue(t.Context(), user.id, zoneID, ids, index, seconds); err != nil {
			t.Fatal(err)
		}
		// 队列变化先于播放区变化发布，据此能看出有没有多发队列事件。
		for _, kind := range events {
			if message := outputMessage(t, sub); message.Kind != kind {
				t.Fatalf("保存后发布了 %s，期望 %s", message.Kind, kind)
			}
		}
		stored := f.stored(t, user, zoneID)
		if stored.Queue.CurrentEntryID != stored.Queue.Entries[index].EntryID || stored.PositionSeconds != seconds {
			t.Fatalf("库里的当前项 %s、位置 %v，期望第 %d 项、%v", stored.Queue.CurrentEntryID, stored.PositionSeconds, index, seconds)
		}
		f.requireStored(t, "保存后", user, zoneID)
		latest, err := f.service.LatestQueue(t.Context(), user.id)
		if err != nil || latest == nil {
			t.Fatalf("读回保存的队列：%+v，错误 %v", latest, err)
		}
		if latest.Index != index || latest.PositionSeconds != seconds || !latest.Changed.Equal(f.clock.current()) || latest.ChangedBy != "合成客户端" || len(latest.Entries) != len(ids) {
			t.Fatalf("读回的队列 = %+v，期望第 %d 项、位置 %v、时间 %s", latest, index, seconds, f.clock.current())
		}
		for i, entry := range latest.Entries {
			if !strings.EqualFold(entry.Track.TrackID, ids[i]) {
				t.Fatalf("读回的第 %d 首 = %s，期望 %s", i, entry.Track.TrackID, ids[i])
			}
		}
	}

	a, b, c := f.tracks[0], f.tracks[1], f.tracks[2]
	sequence := []string{a, b, a, c}
	save(sequence, 1, 12.5, "queue", "zone")
	first, firstRows := f.stored(t, user, zoneID), rows()
	if len(firstRows) != len(sequence) {
		t.Fatalf("库里有 %d 个条目", len(firstRows))
	}
	revision := first.Revision
	for _, again := range []struct {
		name    string
		ids     []string
		index   int
		seconds float64
	}{
		{"换曲", sequence, 2, 7.25},
		{"只改位置", sequence, 2, 31},
		{"大写 ID", []string{strings.ToUpper(a), strings.ToUpper(b), a, strings.ToUpper(c)}, 3, 0},
	} {
		save(again.ids, again.index, again.seconds, "zone")
		revision++
		stored := f.stored(t, user, zoneID)
		if got := rows(); !slices.Equal(got, firstRows) {
			t.Fatalf("%s：条目行被重写\n实际 %v\n原来 %v", again.name, got, firstRows)
		}
		if stored.QueueRevision != first.QueueRevision || stored.Revision != revision {
			t.Fatalf("%s：队列版本 %d、播放区版本 %d，期望 %d、%d", again.name, stored.QueueRevision, stored.Revision, first.QueueRevision, revision)
		}
	}

	previous := first
	for _, changed := range [][]string{{b, a, a, c}, {b, a, a}, {b, a, a, c}, {b, a, c, c}} {
		save(changed, 1, 3, "queue", "zone")
		stored := f.stored(t, user, zoneID)
		if stored.QueueRevision != previous.QueueRevision+1 || len(stored.Queue.Entries) != len(changed) {
			t.Fatalf("换成 %v 后队列版本 %d、%d 个条目，原版本 %d", changed, stored.QueueRevision, len(stored.Queue.Entries), previous.QueueRevision)
		}
		for _, entry := range stored.Queue.Entries {
			if slices.ContainsFunc(previous.Queue.Entries, func(old queue.Entry) bool { return old.EntryID == entry.EntryID }) {
				t.Fatalf("换成 %v 后仍沿用旧条目 %s", changed, entry.EntryID)
			}
		}
		previous = stored
	}
}

func TestPostgreSQLZonesPositionKeepsToastedArrays(t *testing.T) {
	f := newQueueReuseFixture(t, 4)
	user := f.user(t, "user")
	device := f.device(t, user, false)
	zoneID := device.Zone.ZoneID
	ids := make([]string, 1600)
	for i := range ids {
		ids[i] = f.tracks[i%len(f.tracks)]
	}
	f.run(t, user, zoneID, zones.Command{Command: "replace_queue", TrackIDs: ids})
	// 历史要有上百个条目才会存到行外，直接写库后重新加载。
	f.exec(t, `UPDATE playback_zones z SET history=ARRAY(SELECT entry_id FROM playback_queue_entries
 WHERE zone_id=z.id AND entry_id<>z.current_entry_id ORDER BY position LIMIT 300) WHERE id=$1`, zoneID)
	f.restart(t)
	f.output(t, user, device.Device.DeviceID, true, nil)
	f.run(t, user, zoneID, zones.Command{Command: "set_mode", Mode: queue.ModeShuffle})
	type chunks struct{ history, bag int64 }
	read := func(step string) chunks {
		t.Helper()
		var c chunks
		if err := f.db.QueryRow(`SELECT coalesce(pg_column_toast_chunk_id(history),0),coalesce(pg_column_toast_chunk_id(shuffle_bag),0)
 FROM playback_zones WHERE id=$1`, zoneID).Scan(&c.history, &c.bag); err != nil {
			t.Fatal(err)
		}
		if c.history == 0 || c.bag == 0 {
			t.Fatalf("%s：历史与随机袋没有都存到行外：%+v", step, c)
		}
		return c
	}
	original := read("装袋后")
	if q := f.requireStored(t, "装袋后", user, zoneID); len(q.History) != 300 || len(q.Bag) != len(ids)-301 {
		t.Fatalf("历史 %d 项、随机袋 %d 项", len(q.History), len(q.Bag))
	}

	gapless := false
	for _, command := range []zones.Command{
		{Command: "seek", PositionSeconds: 10}, {Command: "play"}, {Command: "seek", PositionSeconds: 42}, {Command: "pause"},
		{Command: "set_settings", Settings: zones.SettingsPatch{Gapless: &gapless}},
	} {
		f.log.take()
		revision := f.stored(t, user, zoneID).Revision
		f.run(t, user, zoneID, command)
		if f.stored(t, user, zoneID).Revision != revision+1 {
			t.Fatalf("%s 没有写库", command.Command)
		}
		if got := read(command.Command); got != original {
			t.Fatalf("%s 重写了数组：%+v → %+v", command.Command, original, got)
		}
		_, updates := f.log.take()
		if len(updates) == 0 {
			t.Fatalf("没有记录到 %s 的播放区写入", command.Command)
		}
		for _, statement := range updates {
			if strings.Contains(statement, "history") || strings.Contains(statement, "shuffle_bag") {
				t.Fatalf("%s 的写入包含没变的数组：%s", command.Command, statement)
			}
		}
	}
	if seconds := f.stored(t, user, zoneID).PositionSeconds; seconds != 42 {
		t.Fatalf("保存的位置 = %v，期望 42", seconds)
	}

	before := f.requireStored(t, "切歌前", user, zoneID)
	f.run(t, user, zoneID, zones.Command{Command: "next"})
	after := f.requireStored(t, "切歌后", user, zoneID)
	advanced := read("切歌后")
	if len(after.Bag) != len(before.Bag)-1 || len(after.History) != len(before.History)+1 || advanced.bag == original.bag || advanced.history == original.history {
		t.Fatalf("切歌后应写回两份数组：随机袋 %d → %d 项，历史 %d → %d 项，行外编号 %+v → %+v",
			len(before.Bag), len(after.Bag), len(before.History), len(after.History), original, advanced)
	}

	f.log.take()
	f.run(t, user, zoneID, zones.Command{Command: "set_mode", Mode: queue.ModeSequential})
	if q := f.requireStored(t, "离开随机模式后", user, zoneID); len(q.Bag) != 0 || !slices.Equal(q.History, after.History) {
		t.Fatalf("离开随机模式后随机袋 %d 项、历史 %d 项", len(q.Bag), len(q.History))
	}
	if _, updates := f.log.take(); len(updates) != 1 || !strings.Contains(updates[0], "shuffle_bag") || strings.Contains(updates[0], "history") {
		t.Fatalf("离开随机模式应只写随机袋：%v", updates)
	}
}

func TestPostgreSQLZonesShuffleStatePersisted(t *testing.T) {
	f := newQueueReuseFixture(t, 4)
	user := f.user(t, "user")
	device := f.device(t, user, true)
	zoneID := device.Zone.ZoneID
	ids := make([]string, 24)
	for i := range ids {
		ids[i] = f.tracks[i%len(f.tracks)]
	}
	f.run(t, user, zoneID, zones.Command{Command: "replace_queue", TrackIDs: ids})
	f.run(t, user, zoneID, zones.Command{Command: "set_mode", Mode: queue.ModeShuffle})
	for i := range 6 {
		f.run(t, user, zoneID, zones.Command{Command: "next"})
		f.requireStored(t, fmt.Sprintf("第 %d 次前进", i+1), user, zoneID)
	}
	f.run(t, user, zoneID, zones.Command{Command: "seek", PositionSeconds: 20})
	f.run(t, user, zoneID, zones.Command{Command: "previous"})
	state := f.requireStored(t, "后退", user, zoneID)
	f.run(t, user, zoneID, zones.Command{Command: "remove_entry", EntryID: state.Bag[0]})
	f.requireStored(t, "移除随机袋里的条目", user, zoneID)
	f.run(t, user, zoneID, zones.Command{Command: "enqueue", TrackIDs: f.tracks[:2]})
	f.requireStored(t, "加入两首", user, zoneID)
	f.run(t, user, zoneID, zones.Command{Command: "next"})
	f.run(t, user, zoneID, zones.Command{Command: "seek", PositionSeconds: 33})
	saved := f.requireStored(t, "再次前进并保存位置", user, zoneID)
	if saved.CurrentEntryID == "" || len(saved.History) == 0 || len(saved.Bag) == 0 {
		t.Fatalf("重启前应有当前项、历史和随机袋：%+v", saved)
	}
	f.restart(t)
	requireSameQueueState(t, "重启后", zones.QueueStateProbe(t, f.service, user.id, zoneID), saved)
}

func TestPostgreSQLZonesRemoveTracksUpdatesArrays(t *testing.T) {
	f := newQueueReuseFixture(t, 3)
	user := f.user(t, "user")
	zoneID := f.device(t, user, true).Zone.ZoneID
	ids := make([]string, 12)
	for i := range ids {
		ids[i] = f.tracks[i%len(f.tracks)]
	}
	f.run(t, user, zoneID, zones.Command{Command: "replace_queue", TrackIDs: ids})
	f.run(t, user, zoneID, zones.Command{Command: "set_mode", Mode: queue.ModeShuffle})
	entries := zones.QueueStateProbe(t, f.service, user.id, zoneID).Entries
	// 依次点选，让历史与随机袋里都有要移除的曲目，当前项不受影响。
	for _, index := range []int{1, 3, 4, 5} {
		f.run(t, user, zoneID, zones.Command{Command: "play_entry", EntryID: entries[index].EntryID})
	}
	before := f.requireStored(t, "移除前", user, zoneID)
	removedTrack := f.tracks[0]
	removed := map[string]bool{}
	var kept []queue.Entry
	for _, entry := range entries {
		if entry.TrackID == removedTrack {
			removed[entry.EntryID] = true
		} else {
			kept = append(kept, entry)
		}
	}
	without := func(ids []string) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return removed[id] })
	}
	want := queue.State{Entries: kept, CurrentEntryID: entries[5].EntryID, Mode: queue.ModeShuffle, History: without(before.History), Bag: without(before.Bag)}
	if len(want.History) != len(before.History)-2 || len(want.Bag) != len(before.Bag)-2 || len(want.History) == 0 || len(want.Bag) == 0 {
		t.Fatalf("夹具的历史 %v、随机袋 %v 应各含两个待移除的条目", before.History, before.Bag)
	}
	publish := f.removeTracks(t, removedTrack)
	requireSameQueueState(t, "提交后的库", f.stored(t, user, zoneID).Queue, want)
	publish()
	requireSameQueueState(t, "发布后的内存", zones.QueueStateProbe(t, f.service, user.id, zoneID), want)
	f.run(t, user, zoneID, zones.Command{Command: "next"})
	saved := f.requireStored(t, "移除后前进", user, zoneID)
	f.restart(t)
	requireSameQueueState(t, "重启后", zones.QueueStateProbe(t, f.service, user.id, zoneID), saved)
}
