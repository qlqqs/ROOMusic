package personal

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLPlaylistM3UImportTrackLimit(t *testing.T) {
	f := newPersonalFixture(t)
	user := f.user(t)
	ids := bulkPersonalTracks(t, f, TrackLimit+2)

	var body strings.Builder
	body.WriteString("#EXTM3U\n")
	for i := len(ids); i >= 1; i-- {
		fmt.Fprintf(&body, "bulk-%d.flac\n", i)
	}
	body.WriteString("bulk-10002.flac\nbulk-1.flac\n")
	got := executePersonal[PlaylistImportResult](t, f, user, Command{Kind: "import", Filename: "超限.m3u8", FileBytes: []byte(body.String())})
	want := PlaylistImportStats{Imported: TrackLimit, ByPath: TrackLimit, Duplicates: 2, OverLimit: 2}
	if got.Stats != want || got.Playlist.TrackCount != TrackLimit || len(got.Unmatched) != 0 {
		t.Fatalf("超限导入：歌单 %+v，统计 %+v，未找到 %d 项", got.Playlist, got.Stats, len(got.Unmatched))
	}
	items := playlistRefs(t, f, user, got.Playlist.ID)
	if len(items) != TrackLimit {
		t.Fatalf("保存了 %d 首，期望 %d 首", len(items), TrackLimit)
	}
	for i, item := range items {
		if want := ids[len(ids)-1-i]; item.TrackID != want {
			t.Fatalf("第 %d 首为 %s，期望 %s", i+1, item.TrackID, want)
		}
	}
}

func TestPostgreSQLPlaylistM3UImportReceiptLimit(t *testing.T) {
	f := newPersonalFixture(t)
	user := f.user(t)
	bulkPersonalTracks(t, f, 1)
	const unmatched = 201
	body := "#EXTM3U\nbulk-1.flac\n" + strings.Repeat(strings.Repeat("\"\\\t\u0001<&潮", 100)+"\n", unmatched)
	key := uuid.New()
	result, err := f.service.Execute(context.Background(), user, key, Command{
		Kind: "import", Filename: strings.Repeat("歌<&", 33) + ".m3u8", FileBytes: []byte(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != 201 {
		t.Fatalf("导入状态 = %d，期望 201", result.Status)
	}
	var size, previews, total int
	err = f.database.QueryRow(`SELECT octet_length(response_body::text), jsonb_array_length(response_body->'unmatched'),
		(response_body->'stats'->>'unmatched_total')::int FROM personal_playlist_requests WHERE user_id=$1 AND idempotency_key=$2`,
		user, key).Scan(&size, &previews, &total)
	if err != nil {
		t.Fatal(err)
	}
	if size > 64<<10 || previews != 200 || total != unmatched {
		t.Fatalf("数据库 JSONB 收据 %d 字节，保留 %d 项，共 %d 项", size, previews, total)
	}
}
