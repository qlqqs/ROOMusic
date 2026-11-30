package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLMusicBrainzReleaseSnapshots(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	ctx := t.Context()
	fetched := time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)
	const inc = "recordings isrcs artist-credits labels release-groups media discids genres tags recording-level-rels work-rels work-level-rels artist-rels recording-rels"

	type snapshotRead struct {
		when     time.Time
		wantBody int
		wantTime time.Time
	}
	for _, tc := range []struct {
		name  string
		cache bool
		reads []snapshotRead
	}{
		{
			name: "older_equal_and_newer",
			reads: []snapshotRead{
				{fetched, 0, fetched},
				{fetched.Add(-time.Hour), 0, fetched},
				{fetched, 0, fetched},
				{fetched.Add(time.Hour), 3, fetched.Add(time.Hour)},
			},
		},
		{
			name:  "cache_hit_uses_stored_at",
			cache: true,
			reads: []snapshotRead{
				{fetched.Add(24 * time.Hour), 0, fetched},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.New()
			query := url.Values{"fmt": {"json"}, "inc": {inc}}
			requestPath := "/ws/2/release/" + id + "?" + query.Encode()
			body := func(version int) string {
				return fmt.Sprintf(`{"id":%q,"title":"合成发行 %d",
 "future-release-field":{"order":[3,1],"empty":null,"flag":true},
 "media":[{"position":1,"tracks":[{"id":"合成曲位","recording":{"id":"合成录音",
 "future-recording-field":[{"version":%d}]}}]}]}`, id, version, version)
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				version := int(calls.Add(1)) - 1
				if got := r.URL.RequestURI(); got != requestPath {
					t.Errorf("实际请求 %q，期望 %q", got, requestPath)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, body(version))
			}))
			t.Cleanup(server.Close)
			cacheDir := ""
			if tc.cache {
				cacheDir = t.TempDir()
			}
			clientAt := func(now time.Time) *musicbrainz.Client {
				return musicbrainz.New(musicbrainz.Options{
					BaseURL: server.URL + "/ws/2", DataDirectory: cacheDir,
					NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil },
					Limiter:   sources.NewLimiter(0, nil, nil),
					Now:       func() time.Time { return now },
				})
			}
			if tc.cache {
				// 先通过客户端写 HTTP 缓存，之后经整理闸门首次写入数据库快照。
				_, err := clientAt(fetched).ReleaseByID(ctx, id)
				requireCurationOK(t, err)
			}
			var firstID string
			for i, read := range tc.reads {
				gate := curation.NewSources(f.application.database, curation.SourceRegistration{
					Declaration: musicbrainz.Declaration(), Releases: clientAt(read.when),
				})
				finder, ok := gate.ReleaseFinder("musicbrainz")
				if !ok {
					t.Fatal("MusicBrainz 未注册发行查找")
				}
				release, err := finder.ReleaseByID(ctx, id)
				requireCurationOK(t, err)
				wantResponse := i
				if tc.cache {
					wantResponse = 0
				}
				if release.ID != id || release.Title != fmt.Sprintf("合成发行 %d", wantResponse) {
					t.Errorf("ReleaseByID 第 %d 次响应 = %q / %q", i+1, release.ID, release.Title)
				}
				var snapshotID, gotBody string
				var gotTime time.Time
				var equalBody bool
				err = f.application.database.QueryRowContext(ctx, `
 SELECT id, fetched_at, body, body = $3::jsonb
 FROM external_snapshots WHERE source='musicbrainz' AND entity_type='release' AND entity_id=$1 AND request=$2`,
					id, requestPath, body(read.wantBody)).Scan(&snapshotID, &gotTime, &gotBody, &equalBody)
				requireCurationOK(t, err)
				if !uuid.Valid(snapshotID) {
					t.Errorf("快照编号无效：%q", snapshotID)
				}
				if i == 0 {
					firstID = snapshotID
				}
				if snapshotID != firstID || !gotTime.Equal(read.wantTime) || !equalBody {
					t.Errorf("第 %d 次快照期望 id=%s, fetched_at=%s, body=%s，实际 id=%s, fetched_at=%s, body=%s",
						i+1, firstID, read.wantTime, body(read.wantBody), snapshotID, gotTime, gotBody)
				}
				if count := countRows(t, f.application, `SELECT count(*) FROM external_snapshots
 WHERE source='musicbrainz' AND entity_type='release' AND entity_id=$1`, id); count != 1 {
					t.Errorf("第 %d 次读取后期望一条快照，实际 %d 条", i+1, count)
				}
				saved, stamp, err := clientAt(read.wantTime.Add(time.Minute)).LookupRelease(ctx, id, []string{"recordings"}, gate.VisitMusicBrainzReleaseSnapshots)
				requireCurationOK(t, err)
				if stamp == nil || !stamp.Equal(read.wantTime) || saved.Title != fmt.Sprintf("合成发行 %d", read.wantBody) || len(saved.Media) != 1 || len(saved.Media[0].Tracks) != 1 {
					t.Fatalf("管家读取快照的曲表或原始日期有误：%s，%v", saved.Title, stamp)
				}
			}
			wantCalls := int32(len(tc.reads))
			if tc.cache {
				wantCalls = 1
			}
			if got := calls.Load(); got != wantCalls {
				t.Errorf("实际出站 %d 次，期望 %d 次", got, wantCalls)
			}
		})
	}
}

func TestPostgreSQLMusicBrainzLatestMatchSnapshot(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	ctx := t.Context()
	external, unrelated := uuid.New(), uuid.New()
	mustExec(t, app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES($1,'musicbrainz','release',$2,$3,'tag_id','certain')`, uuid.New(), f.a, external)
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	basePath := "/ws/2/release/" + external
	const source = "musicbrainz"
	insertMusicBrainzSnapshot(t, app, source, "release", external, basePath+"?fmt=json", at)
	latest := insertMusicBrainzSnapshot(t, app, source, "release", external, basePath+"?fmt=json&inc=recordings", at.Add(time.Hour))
	insertMusicBrainzSnapshot(t, app, source, "recording", external, "/ws/2/recording/"+external, at.Add(2*time.Hour))
	insertMusicBrainzSnapshot(t, app, "other", "release", external, basePath, at.Add(3*time.Hour))
	insertMusicBrainzSnapshot(t, app, source, "release", unrelated, "/ws/2/release/"+unrelated, at.Add(4*time.Hour))
	requireCurationOK(t, curation.SaveReleaseMatchResult(ctx, app.database, f.a, curation.ReleaseMatchResult{Source: source, Status: "matched"}))
	rows, err := f.writer.ReleaseMatchResults(ctx, f.a)
	requireCurationOK(t, err)
	if len(rows) != 1 || rows[0].SnapshotID != latest {
		t.Fatalf("匹配结论应引用对应发行的最新快照 %s，实际 %+v", latest, rows)
	}
}

func TestPostgreSQLMusicBrainzSelectionRetainsCandidateSnapshot(t *testing.T) {
	f, matcher, choice, checked := selectionFixture(t)
	app := f.application
	latest := insertMusicBrainzSnapshot(t, app, choice.Source, "release", choice.ExternalID, "/ws/2/release/"+choice.ExternalID+"?fmt=json", checked)
	ctx := t.Context()
	key := uuid.New()
	result, err := matcher.SelectMatch(ctx, f.a, f.admin.id, key, choice)
	requireCurationOK(t, err)
	if result.Status != "matched" || result.SnapshotID != latest || result.Selection == nil || result.Selection.ExternalID != choice.ExternalID {
		t.Errorf("选择后期望匹配结论引用原文快照 %s 并保留选择结果，实际 %+v", latest, result)
	}
	got := programString(t, app, `SELECT selection->>'snapshot_id' FROM curation_release_match_results
 WHERE release_id=$1 AND source=$2`, f.a, choice.Source)
	if got != choice.SnapshotID {
		t.Errorf("selection.snapshot_id 期望候选编号 %q，实际 %q", choice.SnapshotID, got)
	}
	replay, err := matcher.SelectMatch(ctx, f.a, f.admin.id, key, choice)
	requireCurationOK(t, err)
	if !reflect.DeepEqual(result, replay) {
		t.Errorf("按原候选编号重放应得到首个结论：首次 %+v，重放 %+v", result, replay)
	}
}

func insertMusicBrainzSnapshot(t *testing.T, app *integrationTestApplication, source, entity, externalID, path string, at time.Time) string {
	t.Helper()
	var id string
	err := app.database.QueryRowContext(t.Context(), `INSERT INTO external_snapshots
 (source,entity_type,entity_id,request,body,fetched_at) VALUES($1,$2,$3,$4,jsonb_build_object('id',$3::text),$5)
 RETURNING id`, source, entity, externalID, path, at).Scan(&id)
	requireCurationOK(t, err)
	return id
}
