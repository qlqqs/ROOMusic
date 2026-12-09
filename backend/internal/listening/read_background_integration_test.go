package listening

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
)

func TestPostgreSQLRecentAlbumTrackCursor(t *testing.T) {
	f := newListeningFixture(t)
	user, anotherUser := f.user(t), f.user(t)
	first := f.release(t, "第一批重复播放")
	last := f.release(t, "后一批最近播放")
	missing := f.release(t, "已缺失")
	f.track(t, last, "后一批", 180)
	hidden := f.track(t, missing, "缺失曲目", 180)
	f.setStatus(t, hidden, "missing")
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
 SELECT ('00000000-0000-4000-8000-'||lpad(i::text,12,'0'))::uuid,$1,i,'批量曲目','合成艺人',$2,'batch-'||i||'.flac',now()
 FROM generate_series(1,1000) i`, first.mediumID, f.rootID)
	testsupport.RefreshFieldLayers(t, f.database)
	f.exec(t, `WITH plays(user_id,medium_id,played_at) AS (VALUES
 ($1::uuid,$2::uuid,TIMESTAMPTZ '2026-10-01 10:00:00Z'),
 ($3::uuid,$4::uuid,TIMESTAMPTZ '2026-10-01 12:00:00Z'),
 ($1,$4,TIMESTAMPTZ '2026-10-01 11:00:00Z'),
 ($1,$5::uuid,TIMESTAMPTZ '2026-10-01 13:00:00Z'))
 INSERT INTO play_history(user_id,track_id,idempotency_key,played_at,started_at,played_seconds)
 SELECT p.user_id,t.id,gen_random_uuid(),p.played_at,p.played_at-INTERVAL '120 seconds',120
 FROM plays p JOIN tracks t ON t.medium_id=p.medium_id`,
		user, first.mediumID, anotherUser, last.mediumID, missing.mediumID)

	for _, tc := range []struct {
		name     string
		frequent bool
		want     []string
	}{
		{"recent", false, []string{last.groupID, first.groupID}},
		{"frequent", true, []string{first.groupID, last.groupID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i <= len(tc.want); i++ {
				got, err := f.service.AlbumIDs(t.Context(), user, tc.frequent, 1, i)
				if page := tc.want[i:min(i+1, len(tc.want))]; err != nil || !slices.Equal(got, page) {
					t.Fatalf("偏移 %d 返回 %v，期望 %v，错误 %v", i, got, page, err)
				}
			}
		})
	}
}
