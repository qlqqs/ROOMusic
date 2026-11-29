package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/lrclib"
)

type lyricsSearchProgramSource struct {
	query sources.LyricsQuery
	items []sources.Lyrics
	hits  int
	calls int
}

func (s *lyricsSearchProgramSource) LyricsFor(context.Context, sources.LyricsQuery) (sources.Lyrics, error) {
	s.calls++
	return sources.Lyrics{}, sources.ErrNotFound
}

func (s *lyricsSearchProgramSource) SearchLyrics(_ context.Context, q sources.LyricsQuery) ([]sources.Lyrics, error) {
	s.calls++
	if q != s.query {
		return nil, sources.ErrNotFound
	}
	s.hits++
	return s.items, nil
}

func TestPostgreSQLCurationLyricsInstrumentalWithdrawal(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	remote := &lyricsSearchProgramSource{}
	f.gate = curation.NewSources(f.application.database,
		curation.SourceRegistration{Declaration: lrclib.Declaration(), Lyrics: remote}).WithScanCheck(f.scanCheck)
	app := f.application
	instrumental, _ := externalTrack(t, app, f.a)
	const localLyrics = "[00:01]本地保留的歌词"
	mustExec(t, app, `UPDATE tracks SET title='回声 (Instrumental) (Early Take)',duration_seconds=100 WHERE id=$1`, instrumental)
	refreshFixtureLayers(t, app, f.a)
	applyExternalLyrics(t, f.writer, externalLyricsRequest(instrumental))
	mustExec(t, app, `UPDATE tracks SET lyrics=$2,lyrics_source='lrc_file' WHERE id=$1`, instrumental, localLyrics)
	refreshFixtureLayers(t, app, f.a)
	ordinaryRelease, _ := insertGroupedRelease(t, app, f.rootID,
		groupedRelease{title: "合成普通发行", artist: "合成乐队", tracks: []string{"present"}})
	ordinary, _ := externalTrack(t, app, ordinaryRelease)
	mustExec(t, app, `UPDATE tracks SET title='普通曲目',duration_seconds=100 WHERE id=$1`, ordinary)
	refreshFixtureLayers(t, app, ordinaryRelease)
	evidence, err := f.writer.LoadCurationEvidence(t.Context(), []string{f.a, ordinaryRelease})
	requireCurationOK(t, err)
	if tracks := evidence[f.a].Tracks; len(tracks) != 1 || !tracks[0].LocalLyrics || !tracks[0].ExternalLyrics {
		t.Fatalf("器乐曲夹具应同时存在本地与外部歌词，实际 %+v", tracks)
	}
	if tracks := evidence[ordinaryRelease].Tracks; len(tracks) != 1 || tracks[0].LocalLyrics || tracks[0].ExternalLyrics {
		t.Fatalf("普通曲夹具应缺歌词，实际 %+v", tracks)
	}
	for _, tc := range []struct {
		release, track, status string
	}{
		{f.a, instrumental, "done"},
		{ordinaryRelease, ordinary, "no_match"},
	} {
		e := evidence[tc.release]
		requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
			Subject: "lyrics", TargetID: tc.track, RuleVersion: program.LyricsRuleVersion, Status: tc.status,
			InputDigest: program.LyricsDigest(e, e.Tracks[0]), Generation: 5, Attempts: 2, Result: json.RawMessage(`{}`),
		}))
	}
	before := f.stateFor(t, "lyrics", ordinary)
	f.run(t)
	f.assertCount(t, 0, `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1`, instrumental)
	f.assertCount(t, 0, `SELECT count(*) FROM curation_suppressions WHERE target_id=$1 AND subject IN ('lyrics','lyrics_source')`, instrumental)
	f.assertCount(t, 1, `SELECT count(*) FROM tracks WHERE id=$1 AND lyrics=$2 AND lyrics_source='lrc_file'`, instrumental, localLyrics)
	requireExternalLyricsHTTP(t, app, &f.admin, instrumental, "external", "synced",
		[]map[string]any{{"start_ms": 1000, "text": "本地保留的歌词"}})
	after := f.stateFor(t, "lyrics", ordinary)
	if remote.calls != 0 || after.Status != before.Status || after.RuleVersion != before.RuleVersion ||
		after.InputDigest != before.InputDigest || after.Generation != before.Generation || after.Attempts != before.Attempts {
		t.Errorf("撤下器乐曲外部歌词不应发出歌词查询或重处理普通曲，调用 %d 次，普通曲状态 %+v → %+v",
			remote.calls, before, after)
	}
}

func TestPostgreSQLCurationLyricsRuleUpgrade(t *testing.T) {
	const (
		title           = "風裡來信"
		artist          = "Paper Harbor (紙港樂團)"
		simplifiedTitle = "风里来信"
		simplifiedAlias = "纸港乐团"
		equivalent      = "[00:01]夜风来了！\n[00:03]留一盏灯。"
	)
	for _, tc := range []struct {
		name, previousStatus, synced, wantStatus string
	}{
		{"旧版未命中重查并保存歌词", "no_match", equivalent, "done"},
		{"旧版不确定重查并合并等价歌词", "uncertain", equivalent, "done"},
		{"正文确有差异仍不确定", "uncertain", "[00:01]夜风来了！\n[00:03]留两盏灯。", "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProgramFixture(t)
			f.enable(t)
			track, _ := externalTrack(t, f.application, f.a)
			mustExec(t, f.application, `UPDATE tracks SET title=$2,artist=$3,duration_seconds=100 WHERE id=$1`, track, title, artist)
			refreshFixtureLayers(t, f.application, f.a)
			entries, err := catalog.LoadCurationEvidence(t.Context(), f.application.database, []string{f.a}, f.writer.ArtworkExists)
			requireCurationOK(t, err)
			e := entries[f.a]
			if len(e.Tracks) != 1 || e.Tracks[0].ID != track || e.Tracks[0].EffectiveTitle != title || e.Tracks[0].EffectiveArtist != artist {
				t.Fatalf("歌词查询输入得到 %+v，期望一首曲目 %q / %q", e.Tracks, title, artist)
			}
			previous := curation.WorkState{
				Subject: "lyrics", TargetID: track, RuleVersion: program.StoredRuleVersion, Status: tc.previousStatus,
				InputDigest: program.LyricsDigest(e, e.Tracks[0]), Generation: 5, Attempts: 2, Result: json.RawMessage(`{}`),
			}
			requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, previous))

			remote := &lyricsSearchProgramSource{
				query: sources.LyricsQuery{Title: simplifiedTitle, Artist: simplifiedAlias},
				items: []sources.Lyrics{
					{ID: "81", Title: simplifiedTitle, Artist: simplifiedAlias, DurationSeconds: 100, Plain: "夜风来了,\n留一盏灯!"},
					{ID: "82", Title: simplifiedTitle, Artist: simplifiedAlias, DurationSeconds: 100, Synced: tc.synced},
				},
			}
			f.gate = curation.NewSources(f.application.database,
				curation.SourceRegistration{Declaration: lrclib.Declaration(), Lyrics: remote}).WithScanCheck(f.scanCheck)
			f.run(t)

			after := f.stateFor(t, "lyrics", track)
			if after.Status != tc.wantStatus || after.RuleVersion != program.LyricsRuleVersion || after.Generation != previous.Generation+1 ||
				after.Attempts != previous.Attempts+1 || remote.hits != 1 {
				t.Fatalf("旧版状态 %+v，重查后 %+v，命中请求 %d，期望以版本 102 重查一次并得到 %s", previous, after, remote.hits, tc.wantStatus)
			}
			if tc.wantStatus == "done" {
				f.assertCount(t, 1, `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1 AND source='lrclib' AND external_id='82' AND lyrics=$2`, track, equivalent)
				requireExternalLyricsHTTP(t, f.application, &f.admin, track, "online", "synced", []map[string]any{
					{"start_ms": 1000, "text": "夜风来了！"},
					{"start_ms": 3000, "text": "留一盏灯。"},
				})
			} else {
				f.assertCount(t, 0, `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1`, track)
				requireExternalLyricsHTTP(t, f.application, &f.admin, track, "", "", nil)
			}

			f.clock.advance(t, 7*time.Hour)
			again := f.stateFor(t, "lyrics", track)
			if again.Generation != after.Generation || again.Attempts != after.Attempts || remote.hits != 1 {
				t.Fatalf("证据和规则未变化时应保留歌词结果，得到状态 %+v、命中请求 %d", again, remote.hits)
			}
		})
	}
}
