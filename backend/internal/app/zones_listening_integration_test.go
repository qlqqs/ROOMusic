package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/zones"
)

func TestPostgreSQLZonesPlayHistoryOnce(t *testing.T) {
	f := newZonesSampleFixture(t)
	c := zonesSampleCalls{t: t, f: f}
	device := c.device("")
	output := c.claim("", device.Device.DeviceID, false, nil)
	events := f.events(t, output.SessionID)
	events.wait(t, func(frame zonesSampleFrame) bool { return frame.Event == "snapshot" })
	result := c.command("", device.Zone.ZoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:1], "start_index": 0})
	c.report("", output.SessionID, "status", "playing", &result.Zone.Stream.Seq, 0, nil)
	session := f.renderer.Sessions()[0]
	f.clock.Advance(11 * time.Second)
	f.emit(t, session, zones.Event{Kind: "time", EntryID: result.Zone.Current.EntryID, Seconds: 11, At: f.clock.Now()})
	events.zone(t, device.Zone.ZoneID, func(z zones.Zone) bool { return z.Event != nil && z.Event.Kind == "play_recorded" })
	assertOne := func() {
		t.Helper()
		var count int
		var seconds float64
		if err := f.database.QueryRow(`SELECT count(*),COALESCE(sum(played_seconds),0) FROM play_history WHERE user_id=$1 AND track_id=$2`, f.user.id, f.tracks[0]).Scan(&count, &seconds); err != nil {
			t.Fatal(err)
		}
		if count != 1 || seconds != 11 {
			t.Fatalf("过半访问的历史：行数=%d 秒数=%v，期望 1/11", count, seconds)
		}
	}
	assertOne()
	f.clock.Advance(time.Second)
	c.report("", output.SessionID, "status", "playing", &result.Zone.Stream.Seq, 12, nil)
	f.emit(t, session, zones.Event{Kind: "time", EntryID: result.Zone.Current.EntryID, Seconds: 12, At: f.clock.Now()})
	// 同一会话的 signal 是前面 time 已应用的顺序屏障，不用 sleep 或轮询数据库。
	f.emit(t, session, zones.Event{Kind: "signal", Signal: map[string]any{"test_barrier": true}})
	events.zone(t, device.Zone.ZoneID, func(z zones.Zone) bool { return z.Signal != nil })
	assertOne()
}

func TestPostgreSQLZonesRecommendationDepartures(t *testing.T) {
	f := newZonesSampleFixture(t)
	c := zonesSampleCalls{t: t, f: f}
	device := c.device("")
	zone := device.Zone.ZoneID
	output := c.claim("", device.Device.DeviceID, false, nil)
	for _, cmd := range []string{"next", "play_entry", "remove_entry", "previous", "stop", "clear_queue", "replace_queue", "play_tracks", "same_entry", "remove_other", "last_next", "transfer", "natural", "ended"} {
		for _, elapsed := range []time.Duration{7250 * time.Millisecond, 10 * time.Second} {
			t.Run(fmt.Sprintf("%s/%s", cmd, elapsed), func(t *testing.T) {
				c := zonesSampleCalls{t: t, f: f}
				c.command("", zone, map[string]any{"command": "stop"})
				f.exec(t, `DELETE FROM play_skips`)
				f.exec(t, `DELETE FROM play_history`)
				index := 1
				if cmd == "last_next" || cmd == "ended" {
					index = 2
				}
				start := c.command("", zone, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:3], "start_index": index})
				q, err := f.service.ReadQueue(t.Context(), f.user.id, zone)
				if err != nil {
					t.Fatal(err)
				}
				c.report("", output.SessionID, "status", "playing", &start.Zone.Stream.Seq, 0, nil)
				f.clock.Advance(elapsed)
				command := zones.Command{Command: cmd}
				leaves := true
				skip := false
				switch cmd {
				case "next":
					skip = true
				case "play_entry":
					command.EntryID = q.Entries[0].EntryID
					skip = true
				case "remove_entry":
					command.EntryID = q.Entries[index].EntryID
					skip = true
				case "play_tracks", "replace_queue":
					command.TrackIDs = f.tracks[3:]
				case "same_entry":
					command.Command = "play_entry"
					command.EntryID = q.Entries[index].EntryID
					leaves = false
				case "remove_other":
					command.Command = "remove_entry"
					command.EntryID = q.Entries[0].EntryID
					leaves = false
				case "last_next":
					command.Command = "next"
					leaves = false
				case "transfer":
					target := c.device("")
					c.claim("", target.Device.DeviceID, false, nil)
					command.TargetZoneID = target.Zone.ZoneID
					leaves = false
				case "natural":
					events := f.events(t, output.SessionID)
					events.wait(t, func(frame zonesSampleFrame) bool { return frame.Event == "snapshot" })
					sessions := f.renderer.Sessions()
					f.emit(t, sessions[len(sessions)-1], zones.Event{Kind: "track_started", EntryID: q.Entries[2].EntryID, StreamSeconds: 20})
					events.zone(t, zone, func(z zones.Zone) bool { return z.Current != nil && z.Current.EntryID == q.Entries[2].EntryID })
					leaves = false
				case "ended":
					c.report("", output.SessionID, "ended", "paused", &start.Zone.Stream.Seq, elapsed.Seconds(), nil)
					leaves = false
				}
				if cmd != "ended" && cmd != "natural" {
					if _, err := f.service.Command(t.Context(), f.user.id, zone, command); err != nil {
						t.Fatal(err)
					}
				}
				if cmd == "stop" {
					c.command("", zone, map[string]any{"command": "stop"})
				}
				check := func(table string, want int) {
					t.Helper()
					var count, total int
					var seconds float64
					if err := f.database.QueryRow("SELECT count(*),count(*) FILTER (WHERE user_id=$1 AND track_id=$2),coalesce(sum(played_seconds),0) FROM "+table, f.user.id, f.tracks[index]).Scan(&total, &count, &seconds); err != nil {
						t.Fatal(err)
					}
					if total != want || count != want || seconds != float64(want)*elapsed.Seconds() {
						t.Fatalf("%s 共有 %d 行，目标有 %d 行，累计 %v 秒，期望 %d 行 × %v 秒", table, total, count, seconds, want, elapsed.Seconds())
					}
				}
				plays, skips := 0, 0
				if leaves && elapsed == 10*time.Second {
					plays = 1
				} else if leaves && skip {
					skips = 1
				}
				check("play_history", plays)
				check("play_skips", skips)
			})
		}
	}
}
