package zones_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/similar"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/queue"
	"github.com/qlqq/roomusic/backend/internal/zones/zonestest"
)

type autoplayReply struct {
	tracks []string
	err    error
}

type autoplayCall struct {
	recent  []zones.WeightedTrack
	exclude []string
	count   int
	reply   chan autoplayReply
}

func recordAutoplay(t *testing.T, service *zones.Service) <-chan autoplayCall {
	t.Helper()
	calls := make(chan autoplayCall, 8)
	done := t.Context().Done()
	service.SetAutoplay(func(_ context.Context, recent []zones.WeightedTrack, exclude []string, count int) ([]string, error) {
		call := autoplayCall{slices.Clone(recent), slices.Clone(exclude), count, make(chan autoplayReply, 1)}
		select {
		case calls <- call:
		case <-done:
			return nil, nil
		}
		// 模拟上游在取消后仍然返回结果，以核对播放区的写回复核。
		select {
		case reply := <-call.reply:
			return reply.tracks, reply.err
		case <-done:
			return nil, nil
		}
	})
	return calls
}

func receiveAutoplay(t *testing.T, calls <-chan autoplayCall) autoplayCall {
	t.Helper()
	select {
	case call := <-calls:
		return call
	case <-time.After(5 * time.Second):
		t.Fatal("等待自动续播请求超时")
		return autoplayCall{}
	}
}

func expectAutoplayIdle(t *testing.T, idle func() bool, calls <-chan autoplayCall) {
	t.Helper()
	check := time.NewTicker(time.Millisecond)
	defer check.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if idle() {
			select {
			case call := <-calls:
				t.Fatalf("收到额外的自动续播请求，起点 = %+v", call.recent)
			default:
				return
			}
		}
		select {
		case call := <-calls:
			t.Fatalf("收到额外的自动续播请求，起点 = %+v", call.recent)
		case <-check.C:
		case <-deadline.C:
			t.Fatal("等待自动续播完成超时")
		}
	}
}

func autoplayAdvance(t *testing.T, sub *zones.Subscription, session *zonestest.Session, entry zones.QueueEntry, seconds float64) zones.Zone {
	t.Helper()
	outputEmit(t, session, zones.Event{Kind: "track_started", EntryID: entry.EntryID, StreamSeconds: seconds, Transition: "gapless"})
	return outputZone(t, sub, func(z zones.Zone) bool {
		return z.Current != nil && z.Current.EntryID == entry.EntryID
	})
}

func autoplayTrackIDs(entries []zones.QueueEntry) []string {
	ids := make([]string, len(entries))
	for i, entry := range entries {
		ids[i] = entry.Track.TrackID
	}
	return ids
}

func assertAutoplayCall(t *testing.T, call autoplayCall, recent []zones.WeightedTrack, exclude []string) {
	t.Helper()
	gotExclude, wantExclude := slices.Clone(call.exclude), slices.Clone(exclude)
	slices.Sort(gotExclude)
	slices.Sort(wantExclude)
	if !slices.Equal(call.recent, recent) || !slices.Equal(gotExclude, wantExclude) || call.count != 10 {
		t.Fatalf("选曲请求起点 = %+v，排除 = %v，数量 = %d，期望 %+v / %v / 10", call.recent, gotExclude, call.count, recent, wantExclude)
	}
}

func assertAutoplayInsert(t *testing.T, sub *zones.Subscription, tail zones.Zone, want []string) zones.QueueChange {
	t.Helper()
	msg := outputMessage(t, sub)
	var data struct {
		ZoneID string            `json:"zone_id"`
		Change zones.QueueChange `json:"change"`
	}
	if err := json.Unmarshal(msg.Data, &data); err != nil {
		t.Fatal(err)
	}
	change := data.Change
	if msg.Kind != "queue" || data.ZoneID != tail.ZoneID || change.Kind != "insert" ||
		change.Index == nil || *change.Index != tail.QueueLength || change.QueueRevision != tail.QueueRevision+1 ||
		!slices.Equal(autoplayTrackIDs(change.Entries), want) {
		t.Fatalf("自动续播增量 = %+v，期望播放区 %s、队尾索引 %d、队列版本 %d、曲目 %v", msg, tail.ZoneID, tail.QueueLength, tail.QueueRevision+1, want)
	}
	appended := outputZone(t, sub, func(z zones.Zone) bool {
		return z.ZoneID == tail.ZoneID && z.QueueRevision == change.QueueRevision
	})
	if appended.Revision != tail.Revision+1 || appended.QueueLength != tail.QueueLength+len(want) ||
		appended.Current == nil || appended.Current.EntryID != tail.Current.EntryID ||
		!appended.HasNext || appended.Stream == nil || appended.Stream.Seq != tail.Stream.Seq {
		t.Fatalf("追加后的状态未保留当前流、推进版本并公布后继：%+v", appended)
	}
	return change
}

func TestPostgreSQLZonesAutoplaySettings(t *testing.T) {
	f := newControlFixture(t)
	user := f.user(t, "user")
	device := f.device(t, user, false)
	if !device.Zone.Settings.Autoplay {
		t.Fatal("新建播放区的自动续播默认关闭")
	}
	for _, enabled := range []bool{false, true} {
		result := f.command(t, user, device.Zone.ZoneID, map[string]any{
			"command": "set_settings", "settings": map[string]bool{"autoplay": enabled},
		})
		if result.Zone.Settings.Autoplay != enabled {
			t.Fatalf("set_settings 返回 autoplay = %t，期望 %t", result.Zone.Settings.Autoplay, enabled)
		}
		// 新实例从数据库读取，核对两个方向的设置都已提交。
		reloaded := zones.NewService(f.db, zones.Options{Now: f.clock.current, AfterFunc: f.clock.after})
		t.Cleanup(reloaded.Close)
		snapshot, err := reloaded.Snapshot(t.Context(), user.id)
		if err != nil {
			t.Fatal(err)
		}
		if got := groupSnapshotZone(t, snapshot, device.Zone.ZoneID).Settings.Autoplay; got != enabled {
			t.Fatalf("从数据库重载 autoplay = %t，期望 %t", got, enabled)
		}
	}
}

func TestPostgreSQLZonesAutoplaySequential(t *testing.T) {
	const initialCount = 8
	f := newControlFixtureWithTracks(t, initialCount+20)
	user := f.user(t, "user")
	calls := recordAutoplay(t, f.service)
	device := f.device(t, user, true)
	zoneID := device.Zone.ZoneID
	idle := zones.AutoplayIdleProbe(t, f.service, user.id, zoneID)
	start := f.command(t, user, zoneID, map[string]any{
		"command": "play_tracks", "track_ids": f.tracks[:initialCount], "start_index": 1,
	}).Zone
	if start.Stream == nil {
		t.Fatal("顺序播放未创建渲染流")
	}
	before := f.queue(t, user, zoneID)
	sub := outputSubscribe(t, f, user)
	firstSession := f.renderer.Sessions()[0]
	expectAutoplayIdle(t, idle, calls)
	for i, entry := range before.Entries[2:4] {
		autoplayAdvance(t, sub, firstSession, entry, float64((i+1)*180))
		expectAutoplayIdle(t, idle, calls)
	}
	// 跳过第 5 个队列条目，使最近播放顺序与队尾前的条目不同。
	f.command(t, user, zoneID, map[string]any{"command": "play_entry", "entry_id": before.Entries[5].EntryID})
	sessions := f.renderer.Sessions()
	session := sessions[len(sessions)-1]
	autoplayAdvance(t, sub, session, before.Entries[6], 180)
	expectAutoplayIdle(t, idle, calls)
	tail := autoplayAdvance(t, sub, session, before.Entries[7], 360)

	first := receiveAutoplay(t, calls)
	assertAutoplayCall(t, first, []zones.WeightedTrack{
		{ID: f.tracks[7], Weight: 5},
		{ID: f.tracks[6], Weight: 4},
		{ID: f.tracks[5], Weight: 3},
		{ID: f.tracks[3], Weight: 2},
		{ID: f.tracks[2], Weight: 1},
	}, f.tracks[:initialCount])
	first.reply <- autoplayReply{tracks: f.tracks[initialCount : initialCount+10]}
	change := assertAutoplayInsert(t, sub, tail, f.tracks[initialCount:initialCount+10])
	expectAutoplayIdle(t, idle, calls)
	stored := f.queue(t, user, zoneID)
	if stored.QueueRevision != change.QueueRevision || !slices.Equal(autoplayTrackIDs(stored.Entries), f.tracks[:initialCount+10]) {
		t.Fatalf("读取到的队列版本 = %d，曲目 = %v", stored.QueueRevision, autoplayTrackIDs(stored.Entries))
	}
	next, ok := session.Spec().Cursor.Next(tail.Current.EntryID)
	if session.Closed() || session.NextChanges() == 0 || !ok || next.EntryID != change.Entries[0].EntryID || next.TrackID != f.tracks[initialCount] {
		t.Fatalf("原渲染会话预取 = %+v / %t，队列变更通知 %d 次", next, ok, session.NextChanges())
	}

	for i, entry := range change.Entries {
		tail = autoplayAdvance(t, sub, session, entry, float64((i+3)*180))
		if i+1 < len(change.Entries) {
			expectAutoplayIdle(t, idle, calls)
		}
	}
	second := receiveAutoplay(t, calls)
	assertAutoplayCall(t, second, []zones.WeightedTrack{
		{ID: f.tracks[17], Weight: 5},
		{ID: f.tracks[16], Weight: 4},
		{ID: f.tracks[15], Weight: 3},
		{ID: f.tracks[14], Weight: 2},
		{ID: f.tracks[13], Weight: 1},
	}, f.tracks[:initialCount+10])
	second.reply <- autoplayReply{tracks: f.tracks[initialCount+10:]}
	assertAutoplayInsert(t, sub, tail, f.tracks[initialCount+10:])
	expectAutoplayIdle(t, idle, calls)
}

func TestPostgreSQLZonesAutoplaySuppressed(t *testing.T) {
	f := newControlFixture(t)
	for _, tc := range []struct {
		name   string
		before map[string]any
		after  string
	}{
		{name: "repeat_all", before: map[string]any{"command": "set_mode", "mode": queue.ModeRepeatAll}},
		{name: "repeat_one", before: map[string]any{"command": "set_mode", "mode": queue.ModeRepeatOne}},
		{name: "shuffle", before: map[string]any{"command": "set_mode", "mode": queue.ModeShuffle}},
		{name: "disabled", before: map[string]any{"command": "set_settings", "settings": map[string]bool{"autoplay": false}}},
		{name: "clear_queue", after: "clear_queue"},
		{name: "stop", after: "stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.service.SetAutoplay(nil)
			user := f.user(t, "user")
			device := f.device(t, user, true)
			zoneID := device.Zone.ZoneID
			idle := zones.AutoplayIdleProbe(t, f.service, user.id, zoneID)
			var calls <-chan autoplayCall
			if tc.before != nil {
				calls = recordAutoplay(t, f.service)
				f.command(t, user, zoneID, tc.before)
			}
			tail := f.command(t, user, zoneID, map[string]any{
				"command": "play_tracks", "track_ids": f.tracks[:2], "start_index": 1,
			}).Zone
			if tail.Stream == nil || tail.Current == nil || tail.Current.Track.TrackID != f.tracks[1] {
				t.Fatalf("未成功从队尾起播：%+v", tail)
			}
			if tc.after != "" {
				// 在到达队尾后装配端口，以便单独观察清空或停止命令。
				calls = recordAutoplay(t, f.service)
				result := f.command(t, user, zoneID, map[string]any{"command": tc.after}).Zone
				if result.Intent != "pause" || result.Stream != nil || (tc.after == "clear_queue" && result.QueueLength != 0) {
					t.Fatalf("%s 后的播放状态 = %+v", tc.after, result)
				}
			}
			expectAutoplayIdle(t, idle, calls)
		})
	}
}

func TestPostgreSQLZonesAutoplayUnavailable(t *testing.T) {
	f := newControlFixture(t)
	user := f.user(t, "user")
	_, start := outputStart(t, f, user, f.tracks[:2])
	if !start.Settings.Autoplay || start.Mode != queue.ModeSequential {
		t.Fatalf("起播条件未建立：%+v", start)
	}
	before := f.queue(t, user, start.ZoneID)
	sub := outputSubscribe(t, f, user)
	session := f.renderer.Sessions()[0]
	last := before.Entries[1]
	tail := autoplayAdvance(t, sub, session, last, 180)
	if tail.HasNext {
		t.Fatal("向量服务不可用时，队尾出现后继")
	}
	outputEmit(t, session, zones.Event{Kind: "stream_ended", EntryID: last.EntryID, StreamSeconds: 360})
	ended := outputZone(t, sub, func(z zones.Zone) bool { return z.Stream == nil && z.Intent == "pause" })
	if ended.Current == nil || ended.Current.EntryID != last.EntryID || !reflect.DeepEqual(f.queue(t, user, start.ZoneID), before) {
		t.Fatalf("向量服务不可用时播完应停在原队尾，状态 = %+v", ended)
	}
}

func TestPostgreSQLZonesAutoplayAttemptsTailOnce(t *testing.T) {
	f := newControlFixture(t)
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "empty"},
		{name: "pending", err: similar.ErrPending},
		{name: "failure", err: errors.New("合成选曲失败")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := f.user(t, "user")
			calls := recordAutoplay(t, f.service)
			device := f.device(t, user, true)
			zoneID := device.Zone.ZoneID
			idle := zones.AutoplayIdleProbe(t, f.service, user.id, zoneID)
			f.command(t, user, zoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:2], "start_index": 1})
			before := f.queue(t, user, zoneID)
			call := receiveAutoplay(t, calls)
			call.reply <- autoplayReply{err: tc.err}
			expectAutoplayIdle(t, idle, calls)

			previous := f.command(t, user, zoneID, map[string]any{"command": "previous"}).Zone
			back := f.command(t, user, zoneID, map[string]any{"command": "next"}).Zone
			if previous.Current == nil || previous.Current.EntryID != before.Entries[0].EntryID ||
				back.Current == nil || back.Current.EntryID != before.Entries[1].EntryID || back.Intent != "play" {
				t.Fatalf("未重新走到同一队尾，上一首 = %+v，下一首 = %+v", previous.Current, back.Current)
			}
			expectAutoplayIdle(t, idle, calls)
			if after := f.queue(t, user, zoneID); !reflect.DeepEqual(after, before) {
				t.Fatalf("选曲没有结果时改变了队列：%+v", after)
			}
		})
	}
}

func TestPostgreSQLZonesAutoplayDiscardsStaleResults(t *testing.T) {
	f := newControlFixture(t)
	for _, tc := range []struct {
		name    string
		command map[string]any
	}{
		{name: "mode_changed", command: map[string]any{"command": "set_mode", "mode": queue.ModeRepeatAll}},
		{name: "disabled", command: map[string]any{"command": "set_settings", "settings": map[string]bool{"autoplay": false}}},
		{name: "tail_changed", command: map[string]any{"command": "enqueue", "track_ids": f.tracks[2:3]}},
		{name: "clear_queue", command: map[string]any{"command": "clear_queue"}},
		{name: "stop", command: map[string]any{"command": "stop"}},
		{name: "zone_deleted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := f.user(t, "user")
			calls := recordAutoplay(t, f.service)
			device := f.device(t, user, true)
			zoneID := device.Zone.ZoneID
			idle := zones.AutoplayIdleProbe(t, f.service, user.id, zoneID)
			f.command(t, user, zoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:2], "start_index": 1})
			call := receiveAutoplay(t, calls)
			var before zones.QueueResult
			if tc.command != nil {
				f.command(t, user, zoneID, tc.command)
				before = f.queue(t, user, zoneID)
			} else {
				f.output(t, user, device.Device.DeviceID, false, nil)
				response := f.request(t, user, "DELETE", "/devices/"+device.Device.DeviceID, nil, controlOrigin)
				if response.Code != http.StatusNoContent {
					t.Fatalf("删除播放区设备响应 = %d %s", response.Code, response.Body.String())
				}
			}

			sub := f.service.Subscribe(user.id)
			defer sub.Close()
			call.reply <- autoplayReply{tracks: f.tracks[3:4]}
			expectAutoplayIdle(t, idle, calls)
			if tc.command != nil {
				if after := f.queue(t, user, zoneID); !reflect.DeepEqual(after, before) {
					t.Fatalf("已过期选曲结果改变了队列：原版本 %d / %v，现版本 %d / %v", before.QueueRevision,
						autoplayTrackIDs(before.Entries), after.QueueRevision, autoplayTrackIDs(after.Entries))
				}
			} else if _, err := f.service.ReadQueue(t.Context(), user.id, zoneID); !errors.Is(err, zones.ErrNotFound) {
				t.Fatalf("已删除播放区收到结果后仍能读取队列，错误 = %v", err)
			}
			select {
			case msg := <-sub.Events:
				t.Fatalf("已过期选曲结果仍产生公告：%+v", msg)
			default:
			}
		})
	}
}

func TestPostgreSQLZonesAutoplayGroupLeaderOnly(t *testing.T) {
	f := newControlFixture(t)
	user := f.user(t, "user")
	_, devices := installGroupOutputs(t, f, user,
		managedGroupDevice(1, "slimproto", "number", 0.5),
		managedGroupDevice(2, "slimproto", "number", 0.5),
	)
	leader, member := devices[0], devices[1]
	if _, err := f.service.ActivateDevice(t.Context(), user.id, leader.DeviceID, false); err != nil {
		t.Fatal(err)
	}
	calls := recordAutoplay(t, f.service)
	memberIdle := zones.AutoplayIdleProbe(t, f.service, user.id, member.ZoneID)
	ownTail := f.command(t, user, member.ZoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[2:3], "start_index": 0}).Zone
	if ownTail.Stream == nil || ownTail.Current == nil {
		t.Fatalf("从属区加入前未在自己的队尾起播：%+v", ownTail)
	}
	memberCall := receiveAutoplay(t, calls)
	assertAutoplayCall(t, memberCall, []zones.WeightedTrack{{ID: f.tracks[2], Weight: 5}}, f.tracks[2:3])
	memberBefore := f.queue(t, user, member.ZoneID)

	joined, err := f.service.AddGroupMember(t.Context(), user.id, leader.ZoneID, member.DeviceID, false)
	if err != nil || joined.Device.Group == nil || joined.Device.Group.Role != "member" {
		t.Fatalf("设备未成为编组从属：%+v，错误 = %v", joined.Device, err)
	}
	memberCall.reply <- autoplayReply{tracks: f.tracks[3:4]}
	if _, err := f.service.Command(t.Context(), user.id, member.ZoneID, zones.Command{Command: "play"}); !errors.Is(err, zones.ErrDeviceGrouped) {
		t.Fatalf("从属区单独起播的错误 = %v，期望 ErrDeviceGrouped", err)
	}
	expectAutoplayIdle(t, memberIdle, calls)
	f.command(t, user, leader.ZoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:2], "start_index": 0})
	leaderBefore := f.queue(t, user, leader.ZoneID)
	sub := outputSubscribe(t, f, user)
	sessions := f.renderer.Sessions()
	tail := autoplayAdvance(t, sub, sessions[len(sessions)-1], leaderBefore.Entries[1], 180)
	call := receiveAutoplay(t, calls)
	assertAutoplayCall(t, call, []zones.WeightedTrack{
		{ID: f.tracks[1], Weight: 5}, {ID: f.tracks[0], Weight: 4},
	}, f.tracks[:2])
	call.reply <- autoplayReply{tracks: f.tracks[3:4]}
	assertAutoplayInsert(t, sub, tail, f.tracks[3:4])
	expectAutoplayIdle(t, zones.AutoplayIdleProbe(t, f.service, user.id, leader.ZoneID), calls)
	expectAutoplayIdle(t, memberIdle, calls)
	if after := f.queue(t, user, member.ZoneID); !reflect.DeepEqual(after, memberBefore) {
		t.Fatalf("主区续播改变了从属区队列：%+v", after)
	}
}
