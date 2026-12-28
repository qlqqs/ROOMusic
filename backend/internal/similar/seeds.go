package similar

import (
	"context"
	"math"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

// Seed 是一个独立的加权起点；专辑、艺人先在自己的向量集合内取中心。
type Seed struct {
	Type   string   `json:"type"`
	ID     string   `json:"id"`
	Weight *float64 `json:"weight,omitempty"`
}

func (s Seed) weight() float64 {
	if s.Weight == nil {
		return 1
	}
	return *s.Weight
}

func (s *Service) SeededTracks(ctx context.Context, seeds []Seed, allow map[string]bool, exclude []string, count int) ([]string, int, error) {
	if !s.Available() {
		return nil, 0, ErrUnavailable
	}
	ids := make([]string, len(seeds))
	var maxWeight float64
	for i, seed := range seeds {
		ids[i] = seed.ID
		maxWeight = max(maxWeight, seed.weight())
	}
	kinds, err := s.store.PersonalTargetKinds(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for _, seed := range seeds {
		if kinds[seed.ID] != seed.Type {
			return nil, 0, ErrNotFound
		}
	}
	var tracks []string
	var matched int
	err = s.read(ctx, func(idx *Index) (err error) {
		tracks, matched, err = idx.selectSeeded(ctx, seeds, Start{Allow: allow, Exclude: exclude, OmitStart: true}, maxWeight, count, s.random)
		return err
	})
	return tracks, matched, err
}

func (idx *Index) selectSeeded(ctx context.Context, seeds []Seed, start Start, maxWeight float64, count int, random func() float64) ([]string, int, error) {
	start.Exclude = slices.Clone(start.Exclude)
	seedAlbums := map[string]bool{}
	var sum [sonic.EmbeddingDim]float64
	for _, seed := range seeds {
		v, ok, err := idx.seed(ctx, Start{Kind: seed.Type, ID: seed.ID})
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			return nil, 0, ErrPending
		}
		w := seed.weight()
		for i, x := range v.values {
			sum[i] += float64(x) * v.invNorm * (w / maxWeight)
		}
		switch seed.Type {
		case "track":
			start.Exclude = append(start.Exclude, seed.ID)
		case "album":
			seedAlbums[seed.ID] = true
		}
		if len(seeds) == 1 {
			start.Kind, start.ID = seed.Type, seed.ID
		}
	}
	// 先按峰值缩放，避免非常小的种子权重在转为 float32 时丢失。
	var peak float64
	for _, x := range sum {
		peak = max(peak, math.Abs(x))
	}
	var raw sonic.Embedding
	if peak > 0 {
		for i, x := range sum {
			raw[i] = float32(x / peak)
		}
	}
	v := quantize(&raw)
	return idx.selectWithSeed(ctx, start, count, random, &v, seedAlbums)
}
