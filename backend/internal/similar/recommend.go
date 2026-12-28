package similar

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

// Available 表示实例能进行声音分析；尚无分析结果时仍可使用熟悉曲目。
func (s *Service) Available() bool { return s != nil && s.available() }

// WithRecommendationIndex 让每日推荐的一次生成始终使用同一版索引。索引文件读坏时重建，再用新索引调用一次 generate，
// 因此 generate 须在读完索引之后才保存结果。
func (s *Service) WithRecommendationIndex(ctx context.Context, generate func(*Index) error) error {
	return s.read(ctx, generate)
}

// SoundTrack 是一首曲目的量化向量。EachSound 给出的只在回调内有效。
type SoundTrack struct {
	values  []byte
	invNorm float64
}

func (s SoundTrack) AddTo(sum *Center, weight float64) {
	factor := weight * s.invNorm
	for i, v := range s.values {
		sum[i] += factor * float64(int8(v))
	}
}
func (s SoundTrack) Cosine(center *Center) float64 {
	var dot float64
	for i, v := range s.values {
		dot += float64(int8(v)) * center[i]
	}
	return dot * s.invNorm
}

type Center [sonic.EmbeddingDim]float64

type TrackIdentity struct{ ID, Album, Artist, Title string }

// Identity 返回下标对应的曲目身份。
func (idx *Index) Identity(at int32) TrackIdentity {
	return TrackIdentity{idx.ids[at].String(), idx.albumKeys.keys[idx.albums[at]], idx.artistKeys.keys[idx.artists[at]], idx.titles[at]}
}

// Sounds 按 members 的次序取出各曲目的向量副本。
func (idx *Index) Sounds(ctx context.Context, members []int32) ([]SoundTrack, error) {
	sounds := make([]SoundTrack, len(members))
	err := idx.load(ctx, vectorSection, members, func(i int, values []byte) {
		sounds[i] = SoundTrack{append([]byte(nil), values...), idx.invNorms[members[i]]}
	})
	return sounds, err
}

// EachSound 并行读取 want 选中的曲目。visit 会被多个协程同时调用，每个下标只出现一次。
func (idx *Index) EachSound(ctx context.Context, want func(int32) bool, visit func(int32, SoundTrack)) error {
	return idx.scan(ctx, vectorSection, want, func() func(int32, []byte) {
		return func(at int32, values []byte) { visit(at, SoundTrack{values, idx.invNorms[at]}) }
	})
}

// MainGenres 按下标给出 want 选中的曲目的主流派标签键，没有当前版本标签的为空。只在冷启动分层时使用。
func (idx *Index) MainGenres(ctx context.Context, want func(int32) bool) ([]string, error) {
	genres := make([]string, idx.Len())
	visit := func(at int32, tags []byte) {
		best := 0
		for i := 1; i < sonic.GenreCount; i++ {
			if tags[i] > tags[best] {
				best = i
			}
		}
		genres[at] = tagKeys[best]
	}
	err := idx.scan(ctx, tagSection, func(at int32) bool { return idx.tagged[at] && want(at) }, func() func(int32, []byte) { return visit })
	return genres, err
}
