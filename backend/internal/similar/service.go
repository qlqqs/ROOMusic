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
	available  func() bool
	store      *catalog.Store
	prioritize func(...string)
	random     func() float64
	refresh    singleflight.Group
	index      *Index
	revision   int64
}

// New 接收运行时可用性判断与优先分析入口。
func New(store *catalog.Store, available func() bool, prioritize func(...string), random func() float64) *Service {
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
	return &Service{store: store, available: available, prioritize: prioritize, random: random}
}

func (s *Service) snapshot(ctx context.Context) (*Index, error) {
	if !s.Available() {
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
	if s.index != nil {
		rev, err := s.store.SimilarRevision(ctx)
		if err != nil {
			return nil, err
		}
		if rev == s.revision {
			return s.index, nil
		}
	}
	var revision int64
	index, err := catalog.ReadSnapshot(ctx, s.store, func(q catalog.Queryer) (*Index, error) {
		store := catalog.NewStore(q)
		rev, err := store.SimilarRevision(ctx)
		if err != nil {
			return nil, err
		}
		if s.index != nil && rev == s.revision {
			revision = rev
			return s.index, nil
		}
		members, err := store.SimilarTracks(ctx, sonic.Model)
		if err != nil {
			return nil, err
		}
		next := NewIndex()
		var changed []string
		for _, m := range members {
			var t *track
			if s.index != nil {
				t = s.index.byID[m.ID]
			}
			key := TitleKey(m.Title)
			if t == nil || t.analyzedAt != m.AnalyzedAt || t.rowVersion != m.RowVersion {
				t = &track{id: m.ID, analyzedAt: m.AnalyzedAt, rowVersion: m.RowVersion}
				changed = append(changed, m.ID)
			} else if t.album == m.Album && t.artist == m.Artist && t.title == key {
				next.tracks = append(next.tracks, t)
				next.byID[m.ID] = t
				continue
			} else {
				copy := *t
				t = &copy
			}
			t.album, t.artist, t.title = m.Album, m.Artist, key
			next.tracks = append(next.tracks, t)
			next.byID[m.ID] = t
		}
		for len(changed) > 0 {
			n := min(1000, len(changed))
			err = store.ReadSimilarVectors(ctx, changed[:n], sonic.TagsVersion, func(id string, data, tags []byte) error {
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
				next.byID[id].setVector(&raw, scores)
				return nil
			})
			if err != nil {
				return nil, err
			}
			changed = changed[n:]
		}
		revision = rev
		return next, nil
	})
	if err == nil {
		s.index, s.revision = index, revision
	}
	return index, err
}

// Query 返回有序曲目标识。未指定种类的单个 ID 按目录身份解析，供 Subsonic 使用。
func (s *Service) Query(ctx context.Context, start Start, count int) ([]string, error) {
	if !s.Available() {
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
