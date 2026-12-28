package app

import (
	"math/rand/v2"
	"net/http/httptest"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

func withSampleSimilarity(o *options) {
	o.similarService = newSampleSimilarity
}

func newSampleSimilarity(store *catalog.Store) *similar.Service {
	rng := rand.New(rand.NewPCG(42, 7))
	return similar.New(store, func() bool { return true }, func(...string) {}, rng.Float64)
}

func writeSimilarSampleVectors(t *testing.T, f *subsonicBrowseFixture) {
	t.Helper()
	for i, title := range []string{"Maple Song", "Blue Song", "Overture"} {
		var v sonic.Embedding
		v[0], v[1] = 1, float32(i)/2
		data, err := sonic.EncodeEmbedding(v)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, f.app, `INSERT INTO track_embeddings(track_id,model,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,embedding)
 SELECT id,$2,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,'done',$3 FROM tracks WHERE id=$1`, f.tracks[title], sonic.Model, data)
	}
}

func recordSimilarSamples(t *testing.T, samples *apiSampleRecorder) {
	var service *similar.Service
	f := newSubsonicBrowseFixture(t, func(o *options) {
		o.similarService = func(store *catalog.Store) *similar.Service {
			service = newSampleSimilarity(store)
			return service
		}
	})
	f.publish(t)
	path := "/api/v1/similar?type=track&count=2&id=" + f.tracks["Maple Song"]
	call := func() *httptest.ResponseRecorder {
		return f.app.request(t, "GET", path, nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID})
	}
	pending := call()
	requireAPIError(t, pending, 409, "sonic_pending")
	samples.record("similar/pending", pending, 409)
	writeSimilarSampleVectors(t, f)
	// 上一次请求已装入空索引，刷新后才能查到新写入的向量。
	if err := service.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	samples.record("similar/tracks", call(), 200)
}
