package catalog

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

// similarFixture 覆盖影响索引成员的各种状态：多版本专辑组、指定默认版本、缺失曲目、停用根目录、多位艺人署名、
// 其他模型、失败行和过期快照。
type similarFixture struct {
	*placementFixture
	groups, tracks []string
	artists        []string
	large          placementRelease
}

func newSimilarFixture(t *testing.T) *similarFixture {
	t.Helper()
	f := &similarFixture{placementFixture: newPlacementFixture(t)}
	rng := rand.New(rand.NewPCG(41, 42))
	disabled := uuid.New()
	f.exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,'/disabled','disabled',1)`, disabled)
	names := []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo"}
	add := func(release placementRelease, i int) {
		status := "present"
		if rng.IntN(6) == 0 {
			status = "missing"
		}
		id := f.track(release, fmt.Sprintf("曲目 %d", i), status, 180)
		f.tracks = append(f.tracks, id)
		artist := names[rng.IntN(len(names))]
		if rng.IntN(3) == 0 {
			artist += " / " + names[rng.IntN(len(names))]
		}
		f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, id, artist)
		if rng.IntN(8) == 0 {
			f.exec(`UPDATE tracks SET source_root_id=$2 WHERE id=$1`, id, disabled)
		}
	}
	var releases []placementRelease
	for i := range 24 {
		release := f.release(fmt.Sprintf("专辑 %d", i))
		if i%3 == 2 {
			// 与前一张并入同一专辑组，一半由指定的默认版本决定代表版。
			previous := releases[len(releases)-1]
			f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, previous.groupID, release.releaseID)
			release.groupID = previous.groupID
			if i%2 == 0 {
				f.exec(`UPDATE release_groups SET default_release_id=$1 WHERE id=$2`, release.releaseID, release.groupID)
			}
		} else {
			f.groups = append(f.groups, release.groupID)
		}
		releases = append(releases, release)
		for j := range 1 + rng.IntN(5) {
			add(release, j)
		}
	}
	// 一张超过 50 首的专辑，核对次序与截断。
	f.large = f.release("长专辑")
	f.groups = append(f.groups, f.large.groupID)
	for i := range 70 {
		add(f.large, i)
	}
	publishArtistReadFixture(t, f.placementFixture)
	for _, name := range names {
		f.artists = append(f.artists, findArtistReadFixture(t, f.placementFixture, strings.ToLower(name)))
	}
	for i, id := range f.tracks {
		model, status := sonic.Model, "done"
		switch rng.IntN(10) {
		case 0:
			model = "previous-model"
		case 1:
			status = "failed"
		case 2:
			continue
		}
		f.exec(`INSERT INTO track_embeddings(track_id,model,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,embedding,failure_category,analyzed_at)
 SELECT id,$2,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,$3::text,
 CASE WHEN $3::text='done' THEN $4::bytea END,CASE WHEN $3::text='failed' THEN 'embed_exit' END,$5 FROM tracks WHERE id=$1`,
			id, model, status, make([]byte, 2*sonic.EmbeddingDim), time.Date(2026, 10, 1, 0, i, 0, 0, time.UTC))
		if rng.IntN(12) == 0 {
			f.exec(`UPDATE tracks SET source_size=coalesce(source_size,0)+1 WHERE id=$1`, id)
		}
	}
	return f
}

// legacySimilarTracks 对全部代表版一次取出成员，是限定曲目之前的写法。
func (f *similarFixture) legacySimilarTracks() []SimilarTrack {
	f.t.Helper()
	rows, err := f.database.QueryContext(f.t.Context(), "WITH "+browseReleases+`
 SELECT t.id,r.group_id,coalesce(a.artist_id::text,'name:' || lower(coalesce(artist.value #>> '{}',''))),
 coalesce(title.value #>> '{}',''),e.analyzed_at,e.xmin::text::bigint
 FROM representatives r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 JOIN library_roots lr ON lr.id=t.source_root_id AND lr.status='active'
 LEFT JOIN catalog_field_layers title ON title.track_id=t.id AND title.field='title' AND title.shown
 LEFT JOIN catalog_field_layers artist ON artist.track_id=t.id AND artist.field='artist' AND artist.shown`+similarPrimaryArtist+`
 JOIN track_embeddings e ON e.track_id=t.id AND e.model=$1 AND e.status='done' AND `+analysisSnapshotSQL("e", "t")+` ORDER BY t.id`, sonic.Model)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []SimilarTrack
	for rows.Next() {
		var t SimilarTrack
		if err := rows.Scan(&t.ID, &t.Album, &t.Artist, &t.Title, &t.AnalyzedAt, &t.RowVersion); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func similarTracks(t *testing.T, store *Store, ids []string) []SimilarTrack {
	t.Helper()
	var out []SimilarTrack
	if err := store.SimilarTracks(t.Context(), sonic.Model, ids, func(track SimilarTrack) error {
		out = append(out, track)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func sameSimilarTracks(a, b []SimilarTrack) bool {
	return slices.EqualFunc(a, b, func(a, b SimilarTrack) bool {
		analyzed := a.AnalyzedAt.Equal(b.AnalyzedAt)
		a.AnalyzedAt = b.AnalyzedAt
		return analyzed && a == b
	})
}

func TestPostgreSQLSimilarTracksLimitedMatchesFull(t *testing.T) {
	f := newSimilarFixture(t)
	want := f.legacySimilarTracks()
	full := similarTracks(t, f.store, nil)
	if !sameSimilarTracks(full, want) || len(full) < 30 || len(full) >= len(f.tracks) {
		t.Fatalf("全量得到 %d 首，旧写法 %d 首，共 %d 首", len(full), len(want), len(f.tracks))
	}
	credited := slices.ContainsFunc(full, func(track SimilarTrack) bool { return slices.Contains(f.artists, track.Artist) })
	if !credited {
		t.Fatal("夹具没有已就绪的主艺人")
	}
	rng := rand.New(rand.NewPCG(43, 44))
	for round := range 40 {
		// 含非成员和不存在的曲目。
		ids := []string{uuid.New()}
		for range rng.IntN(1 + round*2) {
			ids = append(ids, f.tracks[rng.IntN(len(f.tracks))])
		}
		var expected []SimilarTrack
		for _, track := range full {
			if slices.Contains(ids, track.ID) {
				expected = append(expected, track)
			}
		}
		if got := similarTracks(t, f.store, ids); !sameSimilarTracks(got, expected) {
			t.Fatalf("限定 %d 首时得到 %+v，期望 %+v", len(ids), got, expected)
		}
	}
	if got := similarTracks(t, f.store, f.tracks); !sameSimilarTracks(got, full) {
		t.Fatalf("限定全部曲目得到 %d 首，期望 %d 首", len(got), len(full))
	}
	if got := similarTracks(t, f.store, []string{}); len(got) != 0 {
		t.Fatalf("空集合得到 %d 首", len(got))
	}

	// 版本查询包含非成员的成功向量，与成员查询的版本一致。
	versions := map[string]SimilarTrack{}
	previous := ""
	if err := f.store.SimilarVectorVersions(t.Context(), sonic.Model, func(id string, analyzedAt time.Time, row uint32) error {
		if id <= previous {
			t.Errorf("%s 排在 %s 之后", id, previous)
		}
		previous = id
		versions[id] = SimilarTrack{AnalyzedAt: analyzedAt, RowVersion: row}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var done int
	if err := f.database.QueryRow(`SELECT count(*) FROM track_embeddings WHERE model=$1 AND status='done'`, sonic.Model).Scan(&done); err != nil {
		t.Fatal(err)
	}
	if len(versions) != done || done <= len(full) {
		t.Fatalf("版本 %d 条，成功向量 %d 条，成员 %d 首", len(versions), done, len(full))
	}
	for _, track := range full {
		if v := versions[track.ID]; !v.AnalyzedAt.Equal(track.AnalyzedAt) || v.RowVersion != track.RowVersion {
			t.Fatalf("%s 的版本 %+v，期望 %+v", track.ID, v, track)
		}
	}

	// 根目录启停只推进分析一侧的版本，由启用集合识别。
	before, err := f.store.SimilarRevision(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	roots, err := f.store.SimilarActiveRoots(t.Context())
	if err != nil || roots != f.rootID {
		t.Fatalf("启用的根目录 %q，期望 %q，错误 %v", roots, f.rootID, err)
	}
	f.exec(`UPDATE library_roots SET status='active' WHERE status='disabled'`)
	after, err := f.store.SimilarRevision(t.Context())
	if err != nil || after.Catalog != before.Catalog || after.Sonic == before.Sonic {
		t.Fatalf("启用根目录后版本由 %+v 变为 %+v，错误 %v", before, after, err)
	}
	if active, err := f.store.SimilarActiveRoots(t.Context()); err != nil || active == roots || strings.Count(active, ",") != 1 {
		t.Fatalf("启用后根目录集合 %q，错误 %v", active, err)
	}
}

type similarPriorityTrace struct{ reads []explainedRead }

func (p *similarPriorityTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "representatives AS") {
		p.reads = append(p.reads, explainedRead{q.SQL, append([]any(nil), q.Args...)})
	}
	return ctx
}
func (*similarPriorityTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// 从起点自身的专辑组或署名出发，结果与展开全库代表版再筛选相同，且只为涉及的专辑组选代表版。
func TestPostgreSQLSimilarPriorityTracksMatchFullScan(t *testing.T) {
	f := newSimilarFixture(t)
	ctx := t.Context()
	conn, err := f.database.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var cfg *pgx.ConnConfig
	if err := conn.Raw(func(raw any) error {
		cfg = raw.(*stdlib.Conn).Conn().Config()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	trace := &similarPriorityTrace{}
	cfg.Tracer = trace
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	store := NewStore(db)

	truncated, partial := 0, 0
	compare := func(kind, id, where, order string) []string {
		t.Helper()
		from := similarTrackSource
		if kind == "artist" {
			from += similarPrimaryArtist
		}
		want, err := f.store.artistIDs(ctx, "WITH "+browseReleases+" SELECT t.id::text"+from+where+order+" LIMIT 50", id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := store.SimilarPriorityTracks(ctx, kind, id)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s %s 得到 %d 首，旧写法 %d 首，错误 %v\n%v\n%v", kind, id, len(got), len(want), err, got, want)
		}
		if len(got) == 50 {
			truncated++
		} else if len(got) > 0 {
			partial++
		}
		return got
	}
	for _, id := range append(slices.Clone(f.groups), uuid.New()) {
		compare("album", id, " WHERE r.group_id=$1", " ORDER BY m.position,t.position,t.id")
	}
	if len(trace.reads) != len(f.groups)+1 {
		t.Fatalf("专辑起点捕获 %d 条查询", len(trace.reads))
	}
	albumRead := trace.reads[0]
	for _, id := range append(slices.Clone(f.artists), uuid.New()) {
		compare("artist", id, " WHERE a.artist_id=$1", " ORDER BY r.group_id,m.position,t.position,t.id")
	}
	if truncated == 0 || partial < 10 {
		t.Fatalf("截断 %d 次、未截断 %d 次，两种情况都应覆盖", truncated, partial)
	}
	if got, err := store.SimilarPriorityTracks(ctx, "track", f.tracks[0]); err != nil || !slices.Equal(got, f.tracks[:1]) {
		t.Fatalf("曲目起点得到 %v，错误 %v", got, err)
	}

	// 只有一张专辑署名的艺人不应为其他专辑组选代表版。
	solo := f.release("独立专辑")
	track := f.track(solo, "独立曲目", "present", 180)
	f.exec(`UPDATE tracks SET artist='Solo Artist' WHERE id=$1`, track)
	publishArtistReadFixture(t, f.placementFixture)
	trace.reads = nil
	artist := findArtistReadFixture(t, f.placementFixture, "solo artist")
	if got := compare("artist", artist, " WHERE a.artist_id=$1", " ORDER BY r.group_id,m.position,t.position,t.id"); !slices.Equal(got, []string{track}) {
		t.Fatalf("独立艺人得到 %v，期望 %s", got, track)
	}
	legacy := explainedRead{"WITH " + browseReleases + " SELECT t.id::text" + similarTrackSource + similarPrimaryArtist + " WHERE a.artist_id=$1 LIMIT 50", []any{artist}}
	for _, tc := range []struct {
		name  string
		read  explainedRead
		scans bool
	}{{"专辑", albumRead, false}, {"艺人", trace.reads[0], false}, {"展开全库", legacy, true}} {
		// 按专辑组去重的节点输出多少行，就是为多少个专辑组选了代表版；只有一组时可能省去这个节点。
		var groups float64
		var visit func(readBackgroundPlan)
		visit = func(node readBackgroundPlan) {
			if node.NodeType == "Unique" && len(node.Plans) == 1 && len(node.Plans[0].SortKey) > 0 && strings.HasSuffix(node.Plans[0].SortKey[0], "group_id") {
				groups = max(groups, node.ActualRows)
			}
			for _, child := range node.Plans {
				visit(child)
			}
		}
		visit(explainReadBackground(t, f.placementFixture, tc.read))
		if (groups > 1) != tc.scans {
			t.Errorf("%s查询为 %g 个专辑组选了代表版", tc.name, groups)
		}
	}
}
