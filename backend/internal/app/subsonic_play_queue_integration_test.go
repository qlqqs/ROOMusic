package app

import (
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

func TestPostgreSQLSubsonicPlayQueueSync(t *testing.T) {
	f := newJukeboxPlaybackFixture(t)
	const clientA, clientB, browser = "sync-client-a", "sync-client-b", "sync-browser"
	call := func(t *testing.T, method, username, client, endpoint string, fields url.Values) map[string]any {
		t.Helper()
		params := subsonicParameters(username, subsonicPassword, "plain")
		params.Set("c", client)
		for key, values := range fields {
			params[key] = values
		}
		return requireSubsonicOK(t, requestSubsonic(f.integrationTestApplication, method, endpoint, params))
	}
	save := func(t *testing.T, endpoint string, fields url.Values) {
		t.Helper()
		call(t, http.MethodPost, jukeboxMember, clientA, endpoint, fields)
	}
	read := func(t *testing.T, username, key string) protocol.PlayQueue {
		t.Helper()
		params := subsonicParameters(username, subsonicPassword, "plain")
		params.Set("c", clientB)
		endpoint := "getPlayQueue"
		if key == "playQueueByIndex" {
			endpoint = "getPlayQueueByIndex"
		}
		return subsonicBrowseJSON[protocol.PlayQueue](t, requestSubsonic(f.integrationTestApplication, http.MethodGet, endpoint, params), key)
	}
	requireEmpty := func(t *testing.T, username string) {
		t.Helper()
		for _, key := range []string{"playQueue", "playQueueByIndex"} {
			q := read(t, username, key)
			if q.Username != username || q.Entries == nil || len(q.Entries) != 0 || q.Current != "" ||
				q.CurrentIndex != nil || q.Position != 0 || q.ChangedBy != "" {
				t.Fatalf("%s 的空队列不符：%+v", key, q)
			}
		}
	}
	requireQueue := func(ids []string, index, position int, device string) {
		t.Helper()
		plain := read(t, jukeboxMember, "playQueue")
		indexed := read(t, jukeboxMember, "playQueueByIndex")
		if !slices.Equal(subsonicSongIDs(plain.Entries), ids) || plain.Username != jukeboxMember ||
			plain.ChangedBy != device || plain.Position != int64(position) || plain.Current != ids[index] ||
			plain.CurrentIndex != nil || indexed.CurrentIndex == nil || *indexed.CurrentIndex != index || indexed.Current != "" {
			t.Fatalf("队列或游标不符，设备 %q、下标 %d、位置 %d 毫秒，实际 %+v / %+v", device, index, position, plain, indexed)
		}
		changed, err := time.Parse(time.RFC3339Nano, plain.Changed)
		if err != nil || !changed.Equal(f.clock.Now()) {
			t.Fatalf("队列变更时间 %q，期望 %s", plain.Changed, f.clock.Now())
		}
		plain.Current, indexed.CurrentIndex = "", nil
		if !reflect.DeepEqual(plain, indexed) {
			t.Fatalf("两个读接口返回的队列内容不同：%+v / %+v", plain, indexed)
		}
	}

	requireEmpty(t, jukeboxMember)
	ids := []string{f.tracks[0], f.tracks[1], f.tracks[0]}
	save(t, "savePlayQueue", url.Values{"id": ids, "current": {ids[1]}, "position": {"12345"}})
	requireQueue(ids, 1, 12345, clientA)

	web := zonesSampleCalls{t: t, f: f}
	var clientZone string
	for _, device := range jukeboxSnapshot(web).Devices {
		if device.Name == clientA && device.Kind == "subsonic" {
			clientZone = device.ZoneID
		}
	}
	if clientZone == "" {
		t.Fatal("网页快照缺少客户端 A 的播放区")
	}
	clientQueue := jukeboxQueue(web, clientZone)
	for i, entry := range clientQueue.Entries {
		if i >= len(ids) || entry.Track.TrackID != ids[i] {
			t.Fatalf("网页队列第 %d 项错误：%+v", i, entry)
		}
	}
	clientState := jukeboxSnapshotZone(web, clientZone)
	if len(clientQueue.Entries) != len(ids) || clientState.Current == nil ||
		clientState.Current.EntryID != clientQueue.Entries[1].EntryID || clientState.Position.Seconds != 12.345 ||
		clientState.Intent != "pause" || len(f.renderer.Sessions()) != 0 {
		t.Fatalf("网页读取的客户端队列、位置或播放状态不符：%+v / %+v", clientQueue, clientState)
	}

	// 重发同一队列只移动游标与位置，条目 ID 和队列版本不变。
	requireKept := func(index int) {
		t.Helper()
		queue, state := jukeboxQueue(web, clientZone), jukeboxSnapshotZone(web, clientZone)
		if !reflect.DeepEqual(queue, clientQueue) || state.Current == nil || state.Current.EntryID != clientQueue.Entries[index].EntryID {
			t.Fatalf("重发同一队列后：%+v / %+v，原队列 %+v", queue, state, clientQueue)
		}
	}
	for _, index := range []int{0, 2} {
		f.clock.Advance(time.Second)
		save(t, "savePlayQueueByIndex", url.Values{"id": ids, "currentIndex": {strconv.Itoa(index)}, "position": {"6789"}})
		requireQueue(ids, index, 6789, clientA)
		requireKept(index)
	}
	f.clock.Advance(time.Second)
	save(t, "savePlayQueue", url.Values{"id": ids, "current": {ids[1]}, "position": {"4321"}})
	requireQueue(ids, 1, 4321, clientA)
	requireKept(1)
	reordered := []string{ids[1], ids[0], ids[2]}
	save(t, "savePlayQueue", url.Values{"id": reordered, "current": {ids[1]}, "position": {"1000"}})
	requireQueue(reordered, 0, 1000, clientA)
	replaced := jukeboxQueue(web, clientZone)
	if replaced.QueueRevision != clientQueue.QueueRevision+1 || replaced.Entries[0].EntryID == clientQueue.Entries[1].EntryID {
		t.Fatalf("换了次序应整队替换：%+v，原队列 %+v", replaced, clientQueue)
	}

	const other = "sync-other-member"
	seedSubsonicMember(t, f.integrationTestApplication, other)
	requireEmpty(t, other)

	device := zonesSampleDecode[zones.RegisterDeviceResult](t, web.call("", http.MethodPost, "/devices",
		map[string]any{"name": browser, "kind": "browser", "volume": 0.5, "muted": false}, http.StatusCreated), http.StatusCreated)
	f.clock.Advance(time.Second)
	webIDs := f.tracks[2:4]
	web.command("browser-enqueue", device.Zone.ZoneID, map[string]any{"command": "enqueue", "track_ids": webIDs})
	requireQueue(webIDs, 0, 0, browser)
	web.command("", device.Zone.ZoneID, map[string]any{"command": "clear_queue"})

	for _, endpoint := range []string{"savePlayQueue", "savePlayQueueByIndex"} {
		t.Run("clear/"+endpoint, func(t *testing.T) {
			save(t, "savePlayQueue", url.Values{"id": ids, "current": {ids[1]}})
			save(t, endpoint, nil)
			requireEmpty(t, jukeboxMember)
		})
	}
	t.Run("empty-id-parameter", func(t *testing.T) {
		save(t, "savePlayQueue", url.Values{"id": ids, "current": {ids[1]}})
		save(t, "savePlayQueue", url.Values{"id": {""}})
		requireEmpty(t, jukeboxMember)
	})

	extensions := call(t, http.MethodGet, jukeboxMember, clientB, "getOpenSubsonicExtensions", nil)
	for _, name := range []string{"indexBasedQueue", "apiKeyAuthentication"} {
		want := map[string]any{"name": name, "versions": []any{float64(1)}}
		if !slices.ContainsFunc(extensions["openSubsonicExtensions"].([]any), func(extension any) bool {
			return reflect.DeepEqual(extension, want)
		}) {
			t.Errorf("扩展列表缺少 %s v1：%v", name, extensions["openSubsonicExtensions"])
		}
	}
}

func subsonicSongIDs(songs []protocol.Song) []string {
	ids := make([]string, len(songs))
	for i, song := range songs {
		ids[i] = song.ID
	}
	return ids
}
