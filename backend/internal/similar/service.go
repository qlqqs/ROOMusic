package similar

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"

	"golang.org/x/sync/singleflight"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

var (
	ErrUnavailable = errors.New("sonic analysis unavailable")
	ErrPending     = errors.New("sonic analysis pending")
	ErrNotFound    = errors.New("sonic start not found")
)

type Service struct {
	store      *catalog.Store
	prioritize func(...string)
	random     func() float64
	refresh    singleflight.Group
	index      *Index
	revision   catalog.SimilarRevision
}

// New 在后台向量分析不可用时接收空的优先调度函数。
func New(store *catalog.Store, prioritize func(...string), random func() float64) *Service {
	if random == nil {
		random = rand.Float64
	} else {
		var mu sync.Mutex
		draw := random
		random = func() float64 {
			mu.Lock()
			defer mu.Unlock()
			return draw()
		}
	}
	return &Service{store: store, prioritize: prioritize, random: random}
}

func (s *Service) snapshot(ctx context.Context) (*Index, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	value, err, _ := s.refresh.Do("index", func() (any, error) { return s.refreshIndex(ctx) })
	if err != nil {
		return nil, err
	}
	return value.(*Index), nil
}

// 同时到达的请求共用版本检查与重载。发布后的索引只读，选曲无须持锁。
func (s *Service) refreshIndex(ctx context.Context) (*Index, error) {
	rev, err := s.store.SimilarRevision(ctx)
	if err != nil {
		return nil, err
	}
	if s.index != nil && rev == s.revision {
		return s.index, nil
	}
	next := NewIndex()
	err = s.store.ReadSimilarEmbeddings(ctx, sonic.Model, sonic.TagsVersion, func(id, album, artist, title string, data, tags []byte) error {
		raw, err := sonic.DecodeEmbedding(data)
		if err != nil {
			return err
		}
		var scores *sonic.Tags
		if tags != nil {
			decoded, err := sonic.DecodeTags(tags)
			if err != nil {
				return err
			}
			scores = &decoded
		}
		next.Add(id, album, artist, title, &raw, scores)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.index, s.revision = next, rev
	return next, nil
}

// Query 返回有序曲目标识。未指定种类的单个 ID 按目录身份解析，供 Subsonic 使用。
func (s *Service) Query(ctx context.Context, start Start, count int) ([]string, error) {
	if s == nil || s.prioritize == nil {
		return nil, ErrUnavailable
	}
	if start.ID != "" && start.Kind == "" {
		kind, err := s.store.PersonalTargetKind(ctx, start.ID)
		if err != nil {
			return nil, err
		}
		if kind == "" {
			return nil, ErrNotFound
		}
		start.Kind = kind
	}
	idx, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	if ids, ok := idx.Select(start, count, s.random); ok {
		return ids, nil
	}
	if start.ID == "" {
		return nil, ErrPending
	}
	kind, err := s.store.PersonalTargetKind(ctx, start.ID)
	if err != nil {
		return nil, err
	}
	if kind != start.Kind {
		return nil, ErrNotFound
	}
	ids, err := s.store.SimilarPriorityTracks(ctx, kind, start.ID)
	if err != nil {
		return nil, err
	}
	s.prioritize(ids...)
	return nil, ErrPending
}

// WeightedTracks 用调用者提供的权重合成起点，并排除队列或历史中已有的曲目标识。
func (s *Service) WeightedTracks(ctx context.Context, tracks []WeightedTrack, exclude []string, count int) ([]string, error) {
	ids, err := s.Query(ctx, Start{Tracks: tracks, Exclude: exclude}, count)
	if errors.Is(err, ErrPending) {
		pending := make([]string, 0, len(tracks))
		for _, track := range tracks {
			pending = append(pending, track.ID)
		}
		s.prioritize(pending...)
	}
	return ids, err
}
