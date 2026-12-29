package program

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/lrclib"
)

type batchRefreshTraceKey struct{}
type batchRefreshTracer struct{}

func (batchRefreshTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if queries, ok := ctx.Value(batchRefreshTraceKey{}).(*[]pgx.TraceQueryStartData); ok {
		*queries = append(*queries, q)
	}
	return ctx
}

func (batchRefreshTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (f pendingRefreshFixture) batchRelease(t *testing.T) (string, []string) {
	t.Helper()
	release, _ := f.release(t, "合成发行", "合成艺人")
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,duration_seconds,source_root_id,relative_path,source_status,observed_at)
		SELECT gen_random_uuid(),m.id,n,'曲'||n,'合成艺人',1,180,$2,n||'.flac','present',now()
		FROM media m CROSS JOIN generate_series(3,15) n WHERE m.release_id=$1`, release, f.rootID)
	f.exec(t, `UPDATE tracks SET duration_seconds=180 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
	f.exec(t, `UPDATE releases SET curation_confirmed=true,curation_changed_at=NULL WHERE id=$1`, release)
	f.refreshLayers(t, release)
	rows, err := f.db.QueryContext(t.Context(), `SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE m.release_id=$1 ORDER BY t.position`, release)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	ids := make([]string, 0, 15)
	for rows.Next() {
		var id string
		requirePendingRefreshOK(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	requirePendingRefreshOK(t, rows.Err())
	if len(ids) != 15 {
		t.Fatalf("合成发行曲目数=%d，期望 15", len(ids))
	}
	return release, ids
}

// fieldRefreshScope 认出一次字段层刷新的写入语句，返回它的范围；每次刷新恰好执行一条。
func fieldRefreshScope(t *testing.T, sql string) string {
	t.Helper()
	switch {
	case !strings.Contains(sql, "INSERT INTO catalog_field_layers("):
		return ""
	case strings.Contains(sql, "f.release_id=ANY($1"):
		return "release"
	case strings.Contains(sql, "f.track_id=$1") && strings.Contains(sql, "f.field='lyrics'"):
		return "lyrics"
	}
	t.Fatalf("认不出字段层刷新的范围：%s", sql)
	return ""
}

func requireBatchRefreshCount(t *testing.T, f pendingRefreshFixture, want int, query string, args ...any) {
	t.Helper()
	var got int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), query, args...).Scan(&got))
	if got != want {
		t.Errorf("查询 %s 得到 %d，期望 %d", query, got, want)
	}
}

func TestPostgreSQLBatchMatchRefresh(t *testing.T) {
	f := newPendingRefreshFixture(t, batchRefreshTracer{})
	_, err := f.writer.SetSettings(t.Context(), f.adminID, true)
	requirePendingRefreshOK(t, err)
	release, tracks := f.batchRelease(t)

	plan := matchWritePlan{
		evidence: catalog.CurationEvidence{ID: release},
		links: curation.LinkRequest{ReleaseID: release, Method: "barcode", Confidence: "certain",
			Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成发行和曲序匹配"}},
	}
	plan.links.Links = []curation.LinkIntent{{ObjectType: "release", ObjectID: release, ExternalID: uuid.New()}}
	for i, id := range tracks {
		plan.links.Links = append(plan.links.Links, curation.LinkIntent{ObjectType: "track", ObjectID: id, ExternalID: uuid.New()})
		plan.tracks = append(plan.tracks, curation.TrackRequest{ReleaseID: release, TrackID: id,
			Fields: map[string]catalog.CorrectionIntent{"title": {Mode: "set", Value: fmt.Sprintf("外部曲目 %d", i+1)}}})
	}
	batch, err := f.writer.OpenBatch(t.Context(), "program")
	requirePendingRefreshOK(t, err)
	write := func(_ context.Context, _ string, step func(batch, key string) error) error {
		return step(batch.ID, uuid.New())
	}
	var queries []pgx.TraceQueryStartData
	ctx := context.WithValue(t.Context(), batchRefreshTraceKey{}, &queries)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(t.Context(), f.db))
	var operations []string
	_, err = writeMatch(ctx, f.writer, plan, write, &operations)
	requirePendingRefreshOK(t, err)
	locks, refreshes := 0, 0
	for _, q := range queries {
		if strings.Contains(q.SQL, "pg_advisory_xact_lock") && len(q.Args) > 0 && q.Args[0] == 0x43415450 {
			locks++
		}
		if fieldRefreshScope(t, q.SQL) == "release" {
			refreshes++
		}
	}
	if locks != 1 || refreshes != 1 {
		t.Errorf("15 首匹配调用目录锁 %d 次、整张字段刷新 %d 次，均应为 1", locks, refreshes)
	}
	if len(operations) != 16 {
		t.Fatalf("操作数=%d，期望 1 条对应和 15 条曲目字段写入", len(operations))
	}
	requireBatchRefreshCount(t, f, 16, `SELECT count(*) FROM external_links WHERE operation_id=$1`, operations[0])
	requireBatchRefreshCount(t, f, 15, `SELECT count(*) FROM catalog_field_layers
		WHERE track_id=ANY($1::uuid[]) AND field='title' AND source='musicbrainz' AND operation_id=ANY($2::uuid[])`, tracks, operations[1:])
	requireBatchRefreshCount(t, f, 15, `SELECT count(*) FROM operations WHERE id=ANY($1::uuid[]) AND jsonb_typeof(after_state)='object'`, operations[1:])
}

type batchLyricsSource struct {
	onLookup func()
}

func (source batchLyricsSource) LyricsFor(_ context.Context, q sources.LyricsQuery) (sources.Lyrics, error) {
	source.onLookup()
	return sources.Lyrics{ID: q.Title, Title: q.Title, Artist: q.Artist,
		DurationSeconds: float64(q.DurationSeconds), Plain: "合成歌词"}, nil
}

func (source batchLyricsSource) SearchLyrics(context.Context, sources.LyricsQuery) ([]sources.Lyrics, error) {
	return nil, sources.ErrNotFound
}

func TestPostgreSQLBatchLyricsRefresh(t *testing.T) {
	f := newPendingRefreshFixture(t, batchRefreshTracer{})
	_, err := f.writer.SetSettings(t.Context(), f.adminID, true)
	requirePendingRefreshOK(t, err)
	release, tracks := f.batchRelease(t)

	var queries []pgx.TraceQueryStartData
	ctx := context.WithValue(t.Context(), batchRefreshTraceKey{}, &queries)
	afterLookup := 0
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: lrclib.Declaration(),
		Lyrics:      batchLyricsSource{onLookup: func() { afterLookup = len(queries) }},
	})
	worker := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})

	refreshes, lyricsRefreshes, releaseLoads := 0, 0, 0
	for _, track := range tracks {
		queries, afterLookup = nil, 0
		requirePendingRefreshOK(t, worker.processQueueItem(ctx, queueItem{Subject: "lyrics", ReleaseID: release, TargetID: track}))
		writeIndex := slices.IndexFunc(queries, func(q pgx.TraceQueryStartData) bool {
			return strings.HasPrefix(q.SQL, "INSERT INTO track_external_lyrics(")
		})
		if afterLookup == 0 || writeIndex < afterLookup {
			t.Fatalf("曲目 %s 缺少依次发生的上游查询和歌词写入", track)
		}

		// 领取和结案允许读取当前曲目。15 首整张只允许至多一次全发行证据读取，
		// 每首从上游返回到歌词写入的重验也至多读取一次目标曲目证据。
		writeLoads := 0
		for i, q := range queries {
			switch fieldRefreshScope(t, q.SQL) {
			case "release":
				refreshes++
			case "lyrics":
				lyricsRefreshes++
			}
			if !strings.Contains(q.SQL, "LEFT JOIN track_external_lyrics el ON el.track_id=t.id") {
				continue
			}
			if !strings.Contains(q.SQL, "AND t.id=$3::uuid") {
				releaseLoads++
			} else if len(q.Args) < 3 || q.Args[len(q.Args)-1] != track {
				t.Errorf("曲目 %s 的歌词证据读取了其他目标：%v", track, q.Args)
			}
			if i >= afterLookup && i < writeIndex {
				writeLoads++
			}
		}
		if writeLoads > 1 {
			t.Errorf("曲目 %s 写入前加载证据 %d 次，最多一次", track, writeLoads)
		}
	}
	if refreshes > 1 || releaseLoads > 1 {
		t.Errorf("15 首歌词执行整张字段刷新 %d 次、全发行证据读取 %d 次，均至多一次", refreshes, releaseLoads)
	}
	if lyricsRefreshes != len(tracks) {
		t.Errorf("15 首歌词各刷新一次自己的歌词取值，实际共 %d 次", lyricsRefreshes)
	}
	requireBatchRefreshCount(t, f, 15, `SELECT count(*) FROM track_external_lyrics
		WHERE track_id=ANY($1::uuid[]) AND source='lrclib' AND lyrics='合成歌词'`, tracks)
	requireBatchRefreshCount(t, f, 15, `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND field='lyrics' AND layer='external' AND shown`, release)
	requireBatchRefreshCount(t, f, 15, `SELECT count(*) FROM curation_work_states
		WHERE subject='lyrics' AND target_id=ANY($1::uuid[]) AND status='done'`, tracks)
}
