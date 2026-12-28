package similar

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

const (
	fetchBatch = 1000
	// 进程内的向量超过这么多首、且超过文件的十分之一时重写文件。
	rewriteMinimum = 50000

	refreshInterval = 30 * time.Second
	// 刷新越慢间隔越长，使它最多占用约六分之一的时间。
	refreshIdleFactor = 5
)

// reader 是一次刷新在同一个目录快照内用到的读取。
type reader interface {
	SimilarRevision(ctx context.Context) (catalog.SimilarRevision, error)
	SimilarActiveRoots(ctx context.Context) (string, error)
	SimilarTracks(ctx context.Context, model string, ids []string, visit func(catalog.SimilarTrack) error) error
	SimilarVectorVersions(ctx context.Context, model string, visit func(id string, analyzedAt time.Time, rowVersion uint32) error) error
	ReadSimilarVectors(ctx context.Context, ids []string, tagsVersion int16, visit func(string, []byte, []byte) error) error
}

type fetchVectors func(ctx context.Context, members []int32, visit func(at int32, r *record, invNorm float64, tagged bool)) error

// refreshState 记录已发布索引对应的目录状态，由 Service.refreshing 保护。
type refreshState struct {
	revision catalog.SimilarRevision
	roots    string
	// outsiders 是有向量但不属于索引成员的曲目。目录未变时它们的资格不变，不必每次刷新重新核对。
	outsiders map[trackID]version
}

// WithBackground 接入服务的生命周期与数据目录：首次装入不随单个请求取消，向量存进目录下的缓存文件。
// 接入后由 Run 执行后台刷新。
func (s *Service) WithBackground(lifecycle context.Context, dataDirectory string, logger *slog.Logger) *Service {
	s.lifecycle, s.logger = lifecycle, logger
	s.cache = &fileCache{directory: filepath.Join(dataDirectory, "cache", "similar"), logger: logger, rewriteMinimum: rewriteMinimum}
	return s
}

// Run 在查询之后检查目录与分析的版本，变化时在后台换上新索引。返回时没有仍在进行的装入。
func (s *Service) Run(ctx context.Context) {
	defer func() {
		s.refreshing.Lock()
		defer s.refreshing.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
		if s.index.Load() == nil {
			continue
		}
		timer := time.NewTimer(time.Until(time.Unix(0, s.nextRefresh.Load())))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if err := s.Refresh(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn("声音相似索引刷新失败，继续使用现有索引", "event", "similar.index.refresh_failed", "module", "similar", "error", err)
		}
	}
}

// Refresh 核对版本并在有变化时发布新索引，失败时保留现有索引。
func (s *Service) Refresh(ctx context.Context) error {
	s.refreshing.Lock()
	defer s.refreshing.Unlock()
	return s.refresh(ctx)
}

func (s *Service) refresh(ctx context.Context) error {
	started := time.Now()
	stale, err := s.reload(ctx)
	if errors.Is(err, errVectorFile) {
		// 读坏的文件已被标记，再来一次时从数据库重建。
		stale, err = s.reload(ctx)
	}
	if stale || err != nil {
		finished := time.Now()
		s.nextRefresh.Store(finished.Add(max(refreshInterval, refreshIdleFactor*finished.Sub(started))).UnixNano())
	}
	return err
}

// reload 返回版本是否有变化，即这次是否付出了重读的代价。
func (s *Service) reload(ctx context.Context) (stale bool, err error) {
	previous := s.index.Load()
	usable := previous.usable()
	var next *Index
	state := s.state
	err = s.snapshot(ctx, func(r reader) error {
		revision, err := r.SimilarRevision(ctx)
		if err != nil {
			return err
		}
		if usable && revision == s.state.revision {
			return nil
		}
		stale = true
		roots, err := r.SimilarActiveRoots(ctx)
		if err != nil {
			return err
		}
		var missing []int32
		if usable && revision.Catalog == s.state.revision.Catalog && roots == s.state.roots {
			next, missing, state.outsiders, err = mergeAnalyzed(ctx, r, previous, s.state.outsiders)
		} else {
			next, missing, err = readMembers(ctx, r, previous, s.cache.current())
			state.outsiders = nil
		}
		if err != nil {
			return err
		}
		state.revision, state.roots = revision, roots
		if next == nil {
			return nil
		}
		return s.fill(ctx, r, next, missing)
	})
	if err != nil {
		return stale, err
	}
	s.state = state
	if next != nil {
		s.index.Store(next)
	}
	return stale, nil
}

// readMembers 重读全部成员的元数据，返回还没有向量的下标。文件键与成员同序归并，
// 重新启用的根目录等曾经入过索引的曲目也能直接沿用文件里的向量。
func readMembers(ctx context.Context, r reader, previous *Index, base *vectorFile) (*Index, []int32, error) {
	capacity := base.count()
	if previous != nil {
		capacity = max(capacity, previous.Len())
	}
	next := newIndex(capacity)
	next.base = base
	keys := base.keys()
	var missing []int32
	err := r.SimilarTracks(ctx, sonic.Model, nil, func(m catalog.SimilarTrack) error {
		at, err := next.addMember(m)
		if err != nil {
			return err
		}
		id, v := next.ids[at], next.versions[at]
		record, ok, err := keys.seek(id, v)
		if err != nil {
			return err
		}
		if ok {
			next.inFile(at, record, keys.key.InvNorm, keys.key.Tagged != 0)
		} else if !next.keepFrom(at, previous) {
			missing = append(missing, at)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return next, missing, keys.finish()
}

// mergeAnalyzed 处理目录未变、只有分析结果变化的情况：按版本找出变化的向量，只为它们查询成员资格与元数据。
// 没有影响成员的变化时返回空索引。
func mergeAnalyzed(ctx context.Context, r reader, previous *Index, outsiders map[trackID]version) (*Index, []int32, map[trackID]version, error) {
	var changed []string
	changedVersions := map[trackID]version{}
	stillOutside := map[trackID]version{}
	current := make([]bool, previous.Len())
	at := 0
	err := r.SimilarVectorVersions(ctx, sonic.Model, func(text string, analyzedAt time.Time, row uint32) error {
		id, err := parseMemberID(text)
		if err != nil {
			return err
		}
		v := versionOf(analyzedAt, row)
		for at < previous.Len() && previous.ids[at].compare(id) < 0 {
			at++
		}
		if at < previous.Len() && previous.ids[at] == id && previous.versions[at] == v {
			current[at] = true
		} else if known, ok := outsiders[id]; ok && known == v {
			stillOutside[id] = v
		} else {
			changed = append(changed, text)
			changedVersions[id] = v
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	var members []catalog.SimilarTrack
	var memberIDs []trackID
	for batch := range slices.Chunk(changed, fetchBatch) {
		if err := r.SimilarTracks(ctx, sonic.Model, batch, func(m catalog.SimilarTrack) error {
			id, err := parseMemberID(m.ID)
			members, memberIDs = append(members, m), append(memberIDs, id)
			delete(changedVersions, id)
			return err
		}); err != nil {
			return nil, nil, nil, err
		}
	}
	maps.Copy(stillOutside, changedVersions)
	if len(members) == 0 && !slices.Contains(current, false) {
		return nil, nil, stillOutside, nil
	}
	next := newIndex(previous.Len() + len(members))
	next.base = previous.base
	next.albumKeys, next.artistKeys = previous.albumKeys.clone(), previous.artistKeys.clone()
	var missing []int32
	// 每批各自有序，批次又按曲目 ID 切分，因此成员整体有序。
	for at, member := 0, 0; at < previous.Len() || member < len(members); {
		if at < previous.Len() && !current[at] {
			at++
			continue
		}
		if member < len(members) && (at == previous.Len() || memberIDs[member].compare(previous.ids[at]) < 0) {
			added, err := next.addMember(members[member])
			if err != nil {
				return nil, nil, nil, err
			}
			missing = append(missing, added)
			member++
			continue
		}
		next.carry(previous, int32(at))
		at++
	}
	return next, missing, stillOutside, nil
}

// fill 补齐缺少的向量。增量足够多或还没有文件时写成新文件，否则留在进程内。
func (s *Service) fill(ctx context.Context, r reader, next *Index, missing []int32) error {
	fetch := func(ctx context.Context, members []int32, visit func(int32, *record, float64, bool)) error {
		return fetchRecords(ctx, r, next, members, visit)
	}
	inProcess := len(next.delta) + len(missing)
	if s.cache != nil && !s.cache.readOnly && next.Len() > 0 && (next.base == nil || inProcess > max(s.cache.rewriteMinimum, next.base.count()/10)) {
		file, err := s.cache.write(ctx, next, missing, fetch)
		if err == nil {
			for at := range next.loc {
				next.loc[at] = uint32(at)
			}
			next.base, next.delta = file, nil
			return nil
		}
		if !errors.Is(err, errCacheWrite) {
			return err
		}
		s.cache.disable(err)
	}
	for batch := range slices.Chunk(missing, fetchBatch) {
		if err := fetch(ctx, batch, next.keep); err != nil {
			return err
		}
	}
	return nil
}

// fetchRecords 从数据库读取一批向量并量化。
func fetchRecords(ctx context.Context, r reader, idx *Index, members []int32, visit func(int32, *record, float64, bool)) error {
	if len(members) == 0 {
		return nil
	}
	ids := make([]string, len(members))
	for i, at := range members {
		ids[i] = idx.ids[at].String()
	}
	return r.ReadSimilarVectors(ctx, ids, sonic.TagsVersion, func(text string, data, tags []byte) error {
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
		at, _ := idx.Find(text)
		stored, invNorm := newRecord(&raw, scores)
		visit(at, stored, invNorm, scores != nil)
		return nil
	})
}

func newRecord(raw *sonic.Embedding, tags *sonic.Tags) (*record, float64) {
	v := quantize(raw)
	r := new(record)
	for i, x := range v.values {
		r.vector[i] = byte(x)
	}
	if tags != nil {
		for i, score := range tags {
			r.tags[i] = uint8(score*255 + 0.5)
		}
	}
	return r, v.invNorm
}
