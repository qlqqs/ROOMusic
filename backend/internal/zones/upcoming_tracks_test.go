package zones

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

func TestUpcomingTrackIDs(t *testing.T) {
	entries := []queue.Entry{
		{EntryID: "a", TrackID: "track-a"},
		{EntryID: "b", TrackID: "track-b"},
		{EntryID: "c", TrackID: "track-c"},
		{EntryID: "d", TrackID: "track-d"},
	}
	for _, test := range []struct {
		name           string
		intent         string
		mode           queue.Mode
		currentEntryID string
		bag            []string
		perZone        int
		want           []string
	}{
		{"顺序", "play", queue.ModeSequential, "b", nil, 10, []string{"track-b", "track-c", "track-d"}},
		{"循环全部回绕一轮", "play", queue.ModeRepeatAll, "c", nil, 10, []string{"track-c", "track-d", "track-a", "track-b"}},
		{"单曲循环", "play", queue.ModeRepeatOne, "b", nil, 10, []string{"track-b"}},
		{"随机按袋中顺序", "play", queue.ModeShuffle, "b", []string{"d", "a", "c"}, 10, []string{"track-b", "track-d", "track-a", "track-c"}},
		{"暂停", "pause", queue.ModeSequential, "b", nil, 10, nil},
		{"没有当前条目", "play", queue.ModeSequential, "", nil, 10, nil},
		{"每区截断", "play", queue.ModeRepeatAll, "d", nil, 2, []string{"track-d", "track-a"}},
		{"每区只取当前", "play", queue.ModeSequential, "b", nil, 1, []string{"track-b"}},
		{"每区上限为零", "play", queue.ModeSequential, "b", nil, 0, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			zone := &zoneRuntime{intent: test.intent, persisted: PersistedZone{Queue: queue.State{
				Entries: entries, CurrentEntryID: test.currentEntryID, Mode: test.mode, Bag: test.bag,
			}}}
			service := &Service{users: map[string]*userRuntime{"user": {order: []*zoneRuntime{zone}}}}
			if got := service.UpcomingTrackIDs(test.perZone); !slices.Equal(got, test.want) {
				t.Fatalf("UpcomingTrackIDs(%d) = %v，期望 %v", test.perZone, got, test.want)
			}
		})
	}
}

func TestUpcomingTrackIDsDeduplicatesInUserAndZoneOrder(t *testing.T) {
	zone := func(tracks ...string) *zoneRuntime {
		entries := make([]queue.Entry, len(tracks))
		for i, track := range tracks {
			entries[i] = queue.Entry{EntryID: track, TrackID: track}
		}
		return &zoneRuntime{intent: "play", persisted: PersistedZone{Queue: queue.State{
			Entries: entries, CurrentEntryID: entries[0].EntryID, Mode: queue.ModeSequential,
		}}}
	}
	service := &Service{users: map[string]*userRuntime{
		"user-b": {order: []*zoneRuntime{zone("track-d", "track-e")}},
		"user-a": {order: []*zoneRuntime{zone("track-b", "track-d", "track-truncated"), zone("track-a", "track-b")}},
	}}
	want := []string{"track-b", "track-d", "track-a", "track-e"}
	if got := service.UpcomingTrackIDs(2); !slices.Equal(got, want) {
		t.Fatalf("UpcomingTrackIDs(2) = %v，期望 %v", got, want)
	}
}
