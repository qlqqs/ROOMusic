package app

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"github.com/qlqq/roomusic/backend/internal/similar"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type similarPriorityRecorder struct {
	calls [][]string
}

func (r *similarPriorityRecorder) Prioritize(ids ...string) {
	r.calls = append(r.calls, slices.Clone(ids))
}

func writeSimilarTestVector(t *testing.T, f *subsonicBrowseFixture, title, model string, offset float32) {
	t.Helper()
	var v sonic.Embedding
	v[0], v[1] = 1, offset
	data, err := sonic.EncodeEmbedding(v)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, f.app, `INSERT INTO track_embeddings(track_id,model,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,embedding)
 SELECT id,$2,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,'done',$3 FROM tracks WHERE id=$1`, f.tracks[title], model, data)
}

func TestPostgreSQLSonicStage3Index(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	store := catalog.NewStore(f.app.database)
	worker := &similarPriorityRecorder{}
	rng := rand.New(rand.NewPCG(42, 7))
	service := similar.New(store, func() bool { return true }, worker.Prioritize, rng.Float64)

	writeSimilarTestVector(t, f, "Maple Song", sonic.Model, 0)
	writeSimilarTestVector(t, f, "Overture", sonic.Model, 0.5)
	writeSimilarTestVector(t, f, "Deluxe Bonus", sonic.Model, 0.75)
	writeSimilarTestVector(t, f, "Finale", "previous-model", 0.01)
	writeSimilarTestVector(t, f, "Duet & Guests", sonic.Model, 0.02)
	writeSimilarTestVector(t, f, "Cue One", sonic.Model, 0.03)
	writeSimilarTestVector(t, f, "Cue Two", sonic.Model, 0.04)
	mustExec(t, f.app, `UPDATE tracks SET source_size=source_size+1 WHERE id=$1`, f.tracks["Duet & Guests"])
	mustExec(t, f.app, `UPDATE track_embeddings SET status='failed',embedding=NULL,failure_category='embed_exit' WHERE track_id=$1`, f.tracks["Cue Two"])
	disabled := uuid.New()
	mustExec(t, f.app, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'disabled',1)`, disabled, filepath.Join(f.app.allowedRoot, "disabled"))
	mustExec(t, f.app, `UPDATE tracks SET source_root_id=$1 WHERE id=$2`, disabled, f.tracks["Cue One"])

	start := similar.Start{Kind: "track", ID: f.tracks["Maple Song"]}
	// 已有索引时查询不等待刷新，先换上最新索引再核对。
	check := func(t *testing.T, titles ...string) {
		t.Helper()
		if err := service.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		want := make([]string, 0, len(titles))
		for _, title := range titles {
			want = append(want, f.tracks[title])
		}
		got, err := service.Query(t.Context(), start, 20)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("相似结果 = %v，错误 = %v，期望 %v（%v）", got, err, want, titles)
		}
	}
	t.Run("eligibility", func(t *testing.T) {
		check(t, "Maple Song", "Overture")
	})
	t.Run("pending", func(t *testing.T) {
		blue := similar.Start{Kind: "track", ID: f.tracks["Blue Song"]}
		got, err := service.Query(t.Context(), blue, 20)
		if len(got) != 0 || !errors.Is(err, similar.ErrPending) {
			t.Fatalf("未分析起点结果 = %v，错误 = %v，期望 ErrPending", got, err)
		}
		if want := [][]string{{blue.ID}}; !reflect.DeepEqual(worker.calls, want) {
			t.Fatalf("Prioritize 调用 = %v，期望 %v", worker.calls, want)
		}
	})
	t.Run("refresh", func(t *testing.T) {
		check(t, "Maple Song", "Overture")
		writeSimilarTestVector(t, f, "Blue Song", sonic.Model, 0.25)
		check(t, "Maple Song", "Blue Song", "Overture")
		mustExec(t, f.app, `UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks["Blue Song"])
		check(t, "Maple Song", "Overture")
		mustExec(t, f.app, `UPDATE release_groups SET default_release_id=$1 WHERE id=$2`, f.albums[subsonicAlt].release, f.albums[subsonicZebra].group)
		check(t, "Maple Song", "Deluxe Bonus")
	})
	t.Run("disabled", func(t *testing.T) {
		got, err := similar.New(store, func() bool { return false }, nil, nil).Query(t.Context(), start, 20)
		if len(got) != 0 || !errors.Is(err, similar.ErrUnavailable) {
			t.Fatalf("分析关闭时结果 = %v，错误 = %v，期望 ErrUnavailable", got, err)
		}
	})
}

func TestPostgreSQLSonicTagQueries(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	const mood, instrumental = "mood:relaxed", "instrumental"
	for _, row := range []struct {
		title              string
		mood, instrumental float32
		version            any
	}{
		{"Maple Song", 1, 0, sonic.TagsVersion},
		{"Overture", 0.5, 0.5, sonic.TagsVersion},
		{"Duet & Guests", 0.5, 1, sonic.TagsVersion},
		{"Blue Song", 0, 0.25, sonic.TagsVersion},
		{"Finale", 1, 1, sonic.TagsVersion + 1},
		{"Cue One", 0, 0, nil},
	} {
		writeSimilarTestVector(t, f, row.title, sonic.Model, 0.25)
		if row.version == nil {
			continue
		}
		keys := sonic.TagKeys()
		var scores sonic.Tags
		scores[slices.Index(keys[:], mood)] = row.mood
		scores[slices.Index(keys[:], instrumental)] = row.instrumental
		encoded, err := sonic.EncodeTags(scores)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, f.app, `UPDATE track_embeddings SET tags=$2,tags_version=$3 WHERE track_id=$1`,
			f.tracks[row.title], encoded, row.version)
	}
	ctx := t.Context()
	service := similar.New(catalog.NewStore(f.app.database), func() bool { return true }, func(...string) {}, nil)
	const quarter = 64.0 / 255
	zero, half, one := 0.0, 128.0/255, 1.0
	negative, aboveOne, nan, inf := -0.01, 1.01, math.NaN(), math.Inf(1)
	overture := similar.TagMatch{TrackID: f.tracks["Overture"], Scores: []float64{half, half}}
	tied := []similar.TagMatch{overture, {TrackID: f.tracks["Duet & Guests"], Scores: []float64{half, 1}}}
	slices.SortFunc(tied, func(a, b similar.TagMatch) int { return cmp.Compare(a.TrackID, b.TrackID) })
	for _, tc := range []struct {
		name       string
		conditions []similar.TagCondition
		want       []similar.TagMatch
	}{
		{"inclusive-and-tied", []similar.TagCondition{{Key: mood, Min: &half, Max: &half}, {Key: instrumental, Min: &half, Max: &one}},
			tied},
		{"intersection", []similar.TagCondition{{Key: mood, Min: &half}, {Key: instrumental, Min: &half, Max: &half}},
			[]similar.TagMatch{overture}},
		{"first-condition-controls-sort", []similar.TagCondition{{Key: instrumental, Min: &half}, {Key: mood, Max: &one}},
			[]similar.TagMatch{{TrackID: f.tracks["Duet & Guests"], Scores: []float64{1, half}}, {TrackID: f.tracks["Overture"], Scores: []float64{half, half}}}},
		{"zero-upper-bound", []similar.TagCondition{{Key: mood, Max: &zero}, {Key: instrumental, Min: &zero}},
			[]similar.TagMatch{{TrackID: f.tracks["Blue Song"], Scores: []float64{0, quarter}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := service.TagMatches(ctx, tc.conditions)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("标签命中 = %+v，错误 %v，期望 %+v", got, err, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name       string
		conditions []similar.TagCondition
	}{
		{"empty", nil},
		{"unknown", []similar.TagCondition{{Key: "unknown", Min: &zero}}},
		{"no-bounds", []similar.TagCondition{{Key: mood}}},
		{"reversed", []similar.TagCondition{{Key: mood, Min: &one, Max: &zero}}},
		{"negative", []similar.TagCondition{{Key: mood, Min: &negative}}},
		{"above-one", []similar.TagCondition{{Key: mood, Max: &aboveOne}}},
		{"nan", []similar.TagCondition{{Key: mood, Min: &nan}}},
		{"inf", []similar.TagCondition{{Key: mood, Max: &inf}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := service.TagMatches(ctx, tc.conditions); err == nil || got != nil {
				t.Fatalf("无效标签条件返回 %+v，错误 %v", got, err)
			}
		})
	}

	const zeroKey = "theme:action"
	for _, tc := range []struct {
		threshold                    float64
		moodCount, instCount, others int
	}{
		{0, 4, 4, 4},
		{half, 3, 2, 0},
		{1, 1, 1, 0},
	} {
		counts, err := service.TagCounts(ctx, tc.threshold)
		zeroCount, exists := counts[zeroKey]
		if err != nil || len(counts) != 505 || counts[mood] != tc.moodCount || counts[instrumental] != tc.instCount || !exists || zeroCount != tc.others {
			t.Fatalf("阈值 %g：词表长度 %d，情绪/纯音乐/无分数标签计数 %d/%d/%d（键存在 %t），错误 %v",
				tc.threshold, len(counts), counts[mood], counts[instrumental], zeroCount, exists, err)
		}
	}
	for _, threshold := range []float64{-0.01, 1.01, math.NaN(), math.Inf(-1)} {
		if counts, err := service.TagCounts(ctx, threshold); err == nil || counts != nil {
			t.Errorf("无效阈值 %g 返回 %d 个键，错误 %v", threshold, len(counts), err)
		}
	}
	tagged, err := service.TagMatches(ctx, []similar.TagCondition{{Key: mood, Min: &zero}, {Key: instrumental, Min: &zero}})
	if err != nil || !slices.ContainsFunc(tagged, func(m similar.TagMatch) bool { return reflect.DeepEqual(m, overture) }) {
		t.Fatalf("量化后的曲目标签 = %+v，错误 %v", tagged, err)
	}
	for _, id := range []string{f.tracks["Finale"], f.tracks["Cue One"], uuid.New()} {
		if slices.ContainsFunc(tagged, func(m similar.TagMatch) bool { return m.TrackID == id }) {
			t.Errorf("未装入标签的曲目 %s 出现在标签结果中", id)
		}
	}
}

func TestPostgreSQLSonicStage3REST(t *testing.T) {
	f := newSubsonicBrowseFixture(t, withSampleSimilarity)
	f.publish(t)
	writeSimilarSampleVectors(t, f)
	member := f.app.createUser(t, "user")
	track := f.tracks["Maple Song"]
	album := f.albums[subsonicMaple].group
	path := "/api/v1/similar?type=track&count=1&id=" + track
	const requestID = "similar-stage3-rest"
	get := func(t *testing.T, path string, user *integrationTestUser, status int) map[string]any {
		t.Helper()
		response := f.app.request(t, http.MethodGet, path, nil, user, map[string]string{"X-Request-ID": requestID})
		if response.Code != status || response.Header().Get("Content-Type") != "application/json" || response.Header().Get("X-Request-ID") != requestID {
			t.Fatalf("%s：期望 HTTP %d JSON 与请求 ID，得到 %d %v：%s", path, status, response.Code, response.Header(), response.Body)
		}
		return decodeJSONMap(t, response)
	}
	t.Run("summary-shape", func(t *testing.T) {
		result := get(t, path, &member, http.StatusOK)
		summaries := f.app.request(t, http.MethodPost, "/api/v1/tracks/summaries", map[string][]string{"track_ids": {track}}, &member, nil)
		if summaries.Code != http.StatusOK {
			t.Fatalf("批量摘要请求失败：%d %s", summaries.Code, summaries.Body)
		}
		items, ok := decodeJSONMap(t, summaries)["items"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("批量摘要应有一首曲目：%s", summaries.Body)
		}
		if len(result) != 1 || !reflect.DeepEqual(result["tracks"], items) {
			t.Fatalf("相似曲目摘要 = %v，期望 tracks = %v", result, items)
		}
	})
	for _, tc := range []struct {
		name, path, code string
		status           int
		user             *integrationTestUser
	}{
		{"pending", "/api/v1/similar?type=track&id=" + f.tracks["Finale"], "sonic_pending", 409, &member},
		{"invalid-type", "/api/v1/similar?type=playlist&id=" + track, "invalid_input", 400, &member},
		{"invalid-release-type", "/api/v1/similar?type=release&id=" + album, "invalid_input", 400, &member},
		{"zero-count", "/api/v1/similar?type=track&count=0&id=" + track, "invalid_input", 400, &member},
		{"count-above-limit", "/api/v1/similar?type=track&count=101&id=" + track, "invalid_input", 400, &member},
		{"invalid-id", "/api/v1/similar?type=track&id=invalid", "invalid_input", 400, &member},
		{"missing", "/api/v1/similar?type=track&id=" + uuid.New(), "not_found", 404, &member},
		{"unauthenticated", path, "unauthorized", 401, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := get(t, tc.path, tc.user, tc.status)
			failure, ok := body["error"].(map[string]any)
			if !ok || failure["code"] != tc.code || body["request_id"] != requestID {
				t.Fatalf("错误响应 = %v，期望 code = %s、request_id = %s", body, tc.code, requestID)
			}
		})
	}
	t.Run("album-start", func(t *testing.T) {
		body := get(t, "/api/v1/similar?type=album&id="+album, &member, http.StatusOK)
		want := []string{"Blue Song", "Overture"}
		tracks, ok := body["tracks"].([]any)
		if !ok || len(tracks) != len(want) {
			t.Fatalf("专辑起点结果 = %v，期望 %v", body, want)
		}
		for i, title := range want {
			track, ok := tracks[i].(map[string]any)
			if !ok || track["track_id"] != f.tracks[title] {
				t.Fatalf("第 %d 首曲目 = %v，期望 %q", i+1, tracks[i], title)
			}
			group, ok := track["group_id"].(string)
			if !ok || group == "" || group == album {
				t.Errorf("第 %d 首曲目的专辑组 = %q，期望为其他专辑组", i+1, group)
			}
		}
	})
}

func TestPostgreSQLSonicStage3Subsonic(t *testing.T) {
	f := newSubsonicBrowseFixture(t, withSampleSimilarity)
	f.publish(t)
	writeSimilarSampleVectors(t, f)
	unknown := uuid.New()
	for _, format := range []string{"json", "xml"} {
		t.Run(format, func(t *testing.T) {
			for _, tc := range []struct {
				name, endpoint, key, id string
				want                    []string
			}{
				{"track", "getSimilarSongs", "similarSongs", f.tracks["Maple Song"], []string{"Blue Song", "Overture"}},
				{"album", "getSimilarSongs", "similarSongs", f.albums[subsonicMaple].group, []string{"Blue Song", "Overture"}},
				{"artist", "getSimilarSongs", "similarSongs", f.artists["Zenith Group"], []string{"Maple Song", "Blue Song", "Overture"}},
				{"artist2", "getSimilarSongs2", "similarSongs2", f.artists["Zenith Group"], []string{"Maple Song", "Blue Song", "Overture"}},
				{"pending-track", "getSimilarSongs", "similarSongs", f.tracks["Finale"], nil},
				{"pending-artist2", "getSimilarSongs2", "similarSongs2", f.artists["Echo Ensemble"], nil},
				{"missing", "getSimilarSongs", "similarSongs", unknown, nil},
				{"missing2", "getSimilarSongs2", "similarSongs2", unknown, nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					result := subsonicBrowseResult[protocol.RandomSongs](t, f, format, tc.endpoint, tc.key, "id", tc.id, "count", "10")
					if len(result.Songs) != len(tc.want) || format == "json" && result.Songs == nil {
						t.Fatalf("%s 歌曲列表 = %+v，期望 %v", tc.endpoint, result.Songs, tc.want)
					}
					for i, title := range tc.want {
						want := subsonicBrowseResult[protocol.Song](t, f, format, "getSong", "song", "id", f.tracks[title])
						if want.ID != f.tracks[title] || want.Title != title || !reflect.DeepEqual(result.Songs[i], want) {
							t.Errorf("第 %d 首曲目 = %+v，期望 getSong 的 %q = %+v", i+1, result.Songs[i], title, want)
						}
					}
				})
			}
		})
	}
}

func TestPostgreSQLSonicStage3APIsUnavailable(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	writeSimilarSampleVectors(t, f)
	track := f.tracks["Maple Song"]
	response := f.app.request(t, http.MethodGet, "/api/v1/similar?type=track&id="+track, nil, &f.admin, nil)
	requireAPIError(t, response, http.StatusServiceUnavailable, "sonic_unavailable")
	for _, format := range []string{"json", "xml"} {
		t.Run(format, func(t *testing.T) {
			for _, tc := range []struct{ endpoint, key, id string }{
				{"getSimilarSongs", "similarSongs", track},
				{"getSimilarSongs2", "similarSongs2", f.artists["Zenith Group"]},
			} {
				t.Run(tc.endpoint, func(t *testing.T) {
					result := subsonicBrowseResult[protocol.RandomSongs](t, f, format, tc.endpoint, tc.key, "id", tc.id)
					if len(result.Songs) != 0 || format == "json" && result.Songs == nil {
						t.Fatalf("分析关闭时 %s 应为空歌单，得到 %+v", tc.endpoint, result)
					}
				})
			}
		})
	}
}

// similarVectorTrace 记录从数据库读取向量的语句所要的曲目。
type similarVectorTrace struct {
	mu     sync.Mutex
	tracks []string
}

func (r *similarVectorTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "SELECT track_id,embedding") {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, arg := range q.Args {
			if ids, ok := arg.([]string); ok {
				r.tracks = append(r.tracks, ids...)
			}
		}
	}
	return ctx
}
func (*similarVectorTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (r *similarVectorTrace) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := r.tracks
	r.tracks = nil
	slices.Sort(ids)
	return ids
}

// 重启后沿用数据目录里的索引文件，只为停机期间变化的曲目读取向量。
func TestPostgreSQLSimilarRestartReusesIndexFile(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	writeSimilarSampleVectors(t, f)
	conn, err := f.app.database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var cfg *pgx.ConnConfig
	err = conn.Raw(func(raw any) error {
		cfg = raw.(*stdlib.Conn).Conn().Config()
		return nil
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	trace := &similarVectorTrace{}
	cfg.Tracer = trace
	traced := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = traced.Close() })

	// run 启动一个使用同一数据目录的实例，执行一次相似查询后停机。
	run := func(want ...string) []string {
		t.Helper()
		ctx, stop := context.WithCancel(t.Context())
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		instance := New(ctx, config.Server{DataDirectory: f.app.dataDirectory, InsightsDisabled: true}, f.app.database, testFrontend(), logger,
			withPausedScanTimers, func(o *options) {
				o.pauseCatalogMaintenance, o.disableModel, o.disableProgram = true, true, true
				o.similarService = func(*catalog.Store) *similar.Service {
					return similar.New(catalog.NewStore(traced), func() bool { return true }, func(...string) {}, func() float64 { return 0 }).
						WithBackground(ctx, f.app.dataDirectory, logger)
				}
			})
		previous := f.app.handler
		f.app.handler = instance.Handler()
		response := f.app.request(t, http.MethodGet, "/api/v1/similar?type=track&id="+f.tracks["Maple Song"], nil, &f.admin, nil)
		f.app.handler = previous
		stop()
		wait, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, join := range []func(context.Context) error{instance.WaitForScanScheduler, instance.WaitForScans, instance.WaitForCurationProgram,
			instance.WaitForCatalogMaintenance, instance.WaitForZones, instance.ShutdownSteward} {
			if err := join(wait); err != nil {
				t.Fatal(err)
			}
		}
		if response.Code != http.StatusOK {
			t.Fatalf("相似查询 HTTP %d：%s", response.Code, response.Body)
		}
		var got []string
		for _, track := range decodeJSONMap(t, response)["tracks"].([]any) {
			got = append(got, track.(map[string]any)["title"].(string))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("相似结果 %v，期望 %v", got, want)
		}
		return trace.take()
	}
	sampled := []string{f.tracks["Maple Song"], f.tracks["Blue Song"], f.tracks["Overture"]}
	slices.Sort(sampled)
	if read := run("Maple Song", "Blue Song", "Overture"); !slices.Equal(read, sampled) {
		t.Fatalf("首次启动读了 %v 的向量，期望 %v", read, sampled)
	}
	if files, err := filepath.Glob(filepath.Join(f.app.dataDirectory, "cache", "similar", "*")); err != nil || len(files) != 1 {
		t.Fatalf("缓存目录内有 %v，错误 %v", files, err)
	}
	if read := run("Maple Song", "Blue Song", "Overture"); len(read) != 0 {
		t.Fatalf("重启后又读了 %v 的向量", read)
	}
	writeSimilarTestVector(t, f, "Cue One", sonic.Model, 0.25)
	mustExec(t, f.app, `UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks["Overture"])
	if read := run("Maple Song", "Cue One", "Blue Song"); !slices.Equal(read, []string{f.tracks["Cue One"]}) {
		t.Fatalf("停机期间只新增一首，重启后读了 %v 的向量", read)
	}
}

// 索引在后台刷新，自动续播不能把刚移除的曲目交给播放区，否则整批入队失败。
func TestPostgreSQLZoneAutoplaySkipsRemovedTracks(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	writeSimilarSampleVectors(t, f)
	writeSimilarTestVector(t, f, "Cue One", sonic.Model, 0.75)
	store := catalog.NewStore(f.app.database)
	service := similar.New(store, func() bool { return true }, func(...string) {}, func() float64 { return 0 })
	autoplay := zoneAutoplay{service, store}
	seed := f.tracks["Maple Song"]
	check := func(titles ...string) {
		t.Helper()
		want := make([]string, len(titles))
		for i, title := range titles {
			want[i] = f.tracks[title]
		}
		got, err := autoplay.tracks(t.Context(), []zones.WeightedTrack{{ID: seed, Weight: 1}}, []string{seed}, 10)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("续播曲目 %v，错误 %v，期望 %v", got, err, titles)
		}
	}
	check("Blue Song", "Cue One", "Overture")
	mustExec(t, f.app, `UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks["Blue Song"])
	mustExec(t, f.app, `DELETE FROM tracks WHERE id=$1`, f.tracks["Cue One"])
	// 索引还没有刷新，结果里仍有这两首。
	stale, err := service.WeightedTracks(t.Context(), []similar.WeightedTrack{{ID: seed, Weight: 1}}, []string{seed}, 10)
	if err != nil || len(stale) != 3 {
		t.Fatalf("未刷新的索引给出 %v，错误 %v", stale, err)
	}
	check("Overture")
}
