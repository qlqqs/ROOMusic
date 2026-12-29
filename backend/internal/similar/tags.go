package similar

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

var ErrTagCondition = errors.New("声音标签条件无效")

var tagKeys = sonic.TagKeys()

// TagCondition 的上下限均包含端点，可只指定一侧。
type TagCondition struct {
	Key      string
	Min, Max *float64
}

// TagMatch 按条件的传入顺序返回量化还原的分数。
type TagMatch struct {
	TrackID string
	Scores  []float64
}

func probability(score uint8) float64 { return float64(score) / 255 }

func validProbability(value float64) bool { return value >= 0 && value <= 1 }

// TagMatches 返回满足全部条件的曲目，按首个条件分数降序、同分按曲目 ID 升序。
func (s *Service) TagMatches(ctx context.Context, conditions []TagCondition) ([]TagMatch, error) {
	if len(conditions) == 0 {
		return nil, fmt.Errorf("%w：需要至少一个条件", ErrTagCondition)
	}
	columns := make([]int, len(conditions))
	for i, c := range conditions {
		col := slices.Index(tagKeys[:], c.Key)
		if col < 0 {
			return nil, fmt.Errorf("%w：未知标签 %q", ErrTagCondition, c.Key)
		}
		if (c.Min == nil && c.Max == nil) ||
			(c.Min != nil && !validProbability(*c.Min)) ||
			(c.Max != nil && !validProbability(*c.Max)) ||
			(c.Min != nil && c.Max != nil && *c.Min > *c.Max) {
			return nil, fmt.Errorf("%w：标签 %q 需要有效的分数范围", ErrTagCondition, c.Key)
		}
		columns[i] = col
	}
	var matches []TagMatch
	err := s.read(ctx, func(idx *Index) (err error) {
		matches, err = idx.tagMatches(ctx, conditions, columns)
		return err
	})
	return matches, err
}

func (idx *Index) hasTags(at int32) bool { return idx.tagged[at] }

func (idx *Index) tagMatches(ctx context.Context, conditions []TagCondition, columns []int) ([]TagMatch, error) {
	var parts []*[]TagMatch
	err := idx.scan(ctx, tagSection, idx.hasTags, func() func(int32, []byte) {
		part := new([]TagMatch)
		parts = append(parts, part)
		return func(at int32, tags []byte) {
			for i, c := range conditions {
				value := probability(tags[columns[i]])
				if c.Min != nil && value < *c.Min || c.Max != nil && value > *c.Max {
					return
				}
			}
			m := TagMatch{TrackID: idx.ids[at].String(), Scores: make([]float64, len(columns))}
			for i, col := range columns {
				m.Scores[i] = probability(tags[col])
			}
			*part = append(*part, m)
		}
	})
	if err != nil {
		return nil, err
	}
	matches := []TagMatch{}
	for _, part := range parts {
		matches = append(matches, *part...)
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Scores[0] == matches[j].Scores[0] {
			return matches[i].TrackID < matches[j].TrackID
		}
		return matches[i].Scores[0] > matches[j].Scores[0]
	})
	return matches, nil
}

// TagCounts 返回达到给定阈值的曲目数，含计数为零的标签键。
func (s *Service) TagCounts(ctx context.Context, threshold float64) (map[string]int, error) {
	if !validProbability(threshold) {
		return nil, fmt.Errorf("invalid tag threshold %g", threshold)
	}
	var counts [sonic.TagCount]int
	err := s.read(ctx, func(idx *Index) (err error) {
		counts, err = idx.tagCounts(ctx, threshold)
		return err
	})
	if err != nil {
		return nil, err
	}
	result := make(map[string]int, len(counts))
	for i, n := range counts {
		result[tagKeys[i]] = n
	}
	return result, nil
}

// tagCounts 把结果随索引缓存，换上新索引后重算。分数只有 256 级，达到阈值的最低一级就是缓存键。
func (idx *Index) tagCounts(ctx context.Context, threshold float64) ([sonic.TagCount]int, error) {
	lowest := 0
	for probability(uint8(lowest)) < threshold {
		lowest++
	}
	idx.countsMu.Lock()
	defer idx.countsMu.Unlock()
	if counts, ok := idx.counts[lowest]; ok {
		return counts, nil
	}
	var parts []*[sonic.TagCount]int
	err := idx.scan(ctx, tagSection, idx.hasTags, func() func(int32, []byte) {
		part := new([sonic.TagCount]int)
		parts = append(parts, part)
		return func(_ int32, tags []byte) {
			for i, v := range tags {
				if int(v) >= lowest {
					part[i]++
				}
			}
		}
	})
	var counts [sonic.TagCount]int
	if err != nil {
		return counts, err
	}
	for _, part := range parts {
		for i, n := range part {
			counts[i] += n
		}
	}
	if idx.counts == nil {
		idx.counts = map[int][sonic.TagCount]int{}
	}
	idx.counts[lowest] = counts
	return counts, nil
}
