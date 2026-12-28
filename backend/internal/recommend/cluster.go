package recommend

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/similar"
)

type center struct {
	vector *similar.Center
	weight float64
}

func nearest(sound similar.SoundTrack, centers []center) (int, float64) {
	best, score := 0, math.Inf(-1)
	for i, c := range centers {
		if v := sound.Cosine(c.vector); v > score {
			best, score = i, v
		}
	}
	return best, score
}

func unit(v *similar.Center) {
	var sum float64
	for _, x := range v {
		sum += x * x
	}
	if sum > 0 {
		norm := math.Sqrt(sum)
		for i := range v {
			v[i] /= norm
		}
	}
}

type tasteTrack struct {
	sound  similar.SoundTrack
	weight float64
}

// tasteSounds 取出口味权重最高的至多 200 首的向量。
func tasteSounds(ctx context.Context, idx *similar.Index, tracks []*candidate) ([]tasteTrack, error) {
	slices.SortStableFunc(tracks, func(a, b *candidate) int { return cmp.Compare(b.weight, a.weight) })
	tracks = tracks[:min(len(tracks), 200)]
	members := make([]int32, len(tracks))
	for i, t := range tracks {
		members[i] = t.at
	}
	sounds, err := idx.Sounds(ctx, members)
	if err != nil {
		return nil, err
	}
	taste := make([]tasteTrack, len(tracks))
	for i, t := range tracks {
		taste[i] = tasteTrack{sounds[i], t.weight}
	}
	return taste, nil
}

// cluster 接收按权重降序的口味曲目，用权重最高的歌初始化，再以距已有中心最远的种子初始化其他中心。
func cluster(taste []tasteTrack) []center {
	if len(taste) == 0 {
		return nil
	}
	k := min(4, max(1, int(math.Round(math.Sqrt(float64(len(taste))/10)))))
	var centers []center
	seed := &taste[0]
	for range k {
		v := new(similar.Center)
		seed.sound.AddTo(v, 1)
		centers = append(centers, center{vector: v})
		least := 1.0
		seed = nil
		for i := range taste {
			_, score := nearest(taste[i].sound, centers)
			if score < least-1e-10 {
				least, seed = score, &taste[i]
			}
		}
		if seed == nil {
			break
		}
	}
	assignments := make([]int, len(taste))
	for iter := 0; iter < 30; iter++ {
		next := make([]center, len(centers))
		for i := range next {
			next[i].vector = new(similar.Center)
		}
		changed := false
		for i, t := range taste {
			at, _ := nearest(t.sound, centers)
			if assignments[i] != at {
				changed = true
				assignments[i] = at
			}
			next[at].weight += t.weight
			t.sound.AddTo(next[at].vector, t.weight)
		}
		for i := range next {
			if next[i].weight > 0 {
				unit(next[i].vector)
			} else {
				next[i].vector = centers[i].vector
			}
		}
		centers = next
		if iter > 0 && !changed {
			break
		}
	}
	return slices.DeleteFunc(centers, func(c center) bool { return c.weight == 0 })
}
