package ingest

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/listening"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 移除目录时删掉该目录曲目的播放记录，按曲目的汇总随之删除，其他目录的不变。
func TestPostgreSQLRemoveRootKeepsPlayStatsConsistent(t *testing.T) {
	db := feedbackDB(t)
	removedRoot, keptRoot := feedbackRoot(t, db), feedbackRoot(t, db)
	addTracks := func(root, title string) []string {
		_, medium := scanLockMedium(t, db, root, title)
		ids := []string{uuid.New(), uuid.New()}
		for i, id := range ids {
			feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,duration_seconds)
				VALUES($1,$2,$3::integer,'合成曲目','合成艺人',$4,$5,now(),200)`, id, medium, i+1, root, title+"/"+id+".flac")
		}
		return ids
	}
	removed, kept := addTracks(removedRoot, "移除的专辑"), addTracks(keptRoot, "保留的专辑")
	service := listening.NewService(db)
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	for range 2 {
		user := uuid.New()
		feedbackExec(t, db, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'test-only','user')`, user, "listener-"+user)
		for i, track := range append(append([]string{}, removed...), kept...) {
			for play := range i + 1 {
				if _, err := service.RecordTrackAt(t.Context(), user, uuid.New(), track, at.Add(time.Duration(play)*time.Hour)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	check := func(step, wantGroups string) {
		t.Helper()
		assertEvidenceRows(t, db, `SELECT count(*)::text FROM play_history_track_stats`, wantGroups)
		assertEvidenceRows(t, db, `SELECT count(*)::text FROM (SELECT user_id,track_id,count(*) AS plays,max(played_at) AS last FROM play_history GROUP BY user_id,track_id) h
			FULL JOIN play_history_track_stats s USING(user_id,track_id) WHERE (h.plays,h.last) IS DISTINCT FROM (s.play_count,s.last_played_at)`, "0")
		if t.Failed() {
			t.Fatalf("%s后汇总与播放记录不一致", step)
		}
	}
	check("记录播放", "8")

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	result, err := RemoveRootCatalog(t.Context(), tx, removedRoot, func([]string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if result.TrackCount != 2 {
		t.Fatalf("移除了 %d 首，期望 2 首", result.TrackCount)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	check("移除目录", "4")
	assertEvidenceRows(t, db, `SELECT count(*)::text FROM play_history_track_stats WHERE track_id=ANY($1::uuid[])`, "4", kept)
}
