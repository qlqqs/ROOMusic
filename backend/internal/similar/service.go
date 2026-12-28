package similar

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"

	"golang.org/x/sync/singleflight"

	"github.com/qlqq/roomusic/backend/internal/catalog"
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
	snapshot   func(context.Context, func(reader) error) error
	lifecycle  context.Context
	logger     *slog.Logger

	index       atomic.Pointer[Index]
	loading     singleflight.Group
	wake        chan struct{}
	nextRefresh atomic.Int64

	// refreshing 使装入与刷新依次执行，并保护以下两项。
	refreshing sync.Mutex
	state      refreshState
	cache      *fileCache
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
	return &Service{
		store: store, available: available, prioritize: prioritize, random: random,
		snapshot: func(ctx context.Context, read func(reader) error) error {
			_, err := catalog.ReadSnapshot(ctx, store, func(q catalog.Queryer) (struct{}, error) {
				return struct{}{}, read(catalog.NewStore(q))
			})
			return err
		},
		lifecycle: context.Background(), logger: slog.Default(), wake: make(chan struct{}, 1),
	}
}

// current 直接返回已发布的索引，并提醒后台核对版本。只有还没有可用索引时才等待装入，
// 同时到达的请求共用一次装入。
func (s *Service) current(ctx context.Context) (*Index, error) {
	if !s.Available() {
		return nil, ErrUnavailable
	}
	if idx := s.index.Load(); idx.usable() {
		select {
		case s.wake <- struct{}{}:
		default:
		}
		return idx, nil
	}
	loaded := s.loading.DoChan("index", func() (any, error) {
		s.refreshing.Lock()
		defer s.refreshing.Unlock()
		if s.index.Load().usable() {
			return nil, nil
		}
		return nil, s.refresh(s.lifecycle)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-loaded:
		return s.index.Load(), result.Err
	}
}

// read 用当前索引执行一次查询。索引文件读坏时重建后再查一次。
func (s *Service) read(ctx context.Context, query func(*Index) error) error {
	idx, err := s.current(ctx)
	if err != nil {
		return err
	}
	if err = query(idx); !errors.Is(err, errVectorFile) {
		return err
	}
	if idx, err = s.current(ctx); err != nil {
		return err
	}
	return query(idx)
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
	var ids []string
	var ok bool
	err := s.read(ctx, func(idx *Index) (err error) {
		ids, ok, err = idx.Select(ctx, start, count, s.random)
		return err
	})
	if ok || err != nil {
		return ids, err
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
	pending, err := s.store.SimilarPriorityTracks(ctx, kind, start.ID)
	if err != nil {
		return nil, err
	}
	s.prioritize(pending...)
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
