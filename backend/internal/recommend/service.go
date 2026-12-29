package recommend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

var ErrDisabled = errors.New("daily mix disabled")

type Service struct {
	db       *sql.DB
	sonic    *similar.Service
	location *time.Location
	clock    Clock
	wake     chan struct{}
	// turn 使生成依次进行：每次生成都要并行读完整个声音索引，同一账号的并发请求也由此直接用上先完成的结果。
	turn chan struct{}
}

func New(db *sql.DB, sonic *similar.Service, location *time.Location, clock Clock) *Service {
	if location == nil {
		location = time.UTC
	}
	if clock == nil {
		clock = wallClock{}
	}
	return &Service{db: db, sonic: sonic, location: location, clock: clock, wake: make(chan struct{}, 1), turn: make(chan struct{}, 1)}
}

type Settings struct {
	Enabled        bool   `json:"daily_mix_enabled"`
	Available      bool   `json:"sonic_available"`
	GeneratedToday int    `json:"generated_today"`
	Timezone       string `json:"timezone"`
}

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	return s.readSettings(ctx, s.db)
}

type settingsReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Service) readSettings(ctx context.Context, db settingsReader) (Settings, error) {
	out := Settings{Available: s.sonic.Available(), Timezone: s.location.String()}
	err := db.QueryRowContext(ctx, `SELECT daily_mix_enabled,(SELECT count(*) FROM daily_mixes WHERE mix_date=$1::date) FROM recommendation_settings WHERE id=1`, s.clock.Now().In(s.location).Format(time.DateOnly)).Scan(&out.Enabled, &out.GeneratedToday)
	return out, err
}
func (s *Service) SetEnabled(ctx context.Context, enabled bool) (Settings, error) {
	if enabled && !s.sonic.Available() {
		return Settings{}, similar.ErrUnavailable
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE recommendation_settings SET daily_mix_enabled=$1 WHERE id=1`, enabled); err != nil {
		return Settings{}, err
	}
	if !enabled {
		if _, err = tx.ExecContext(ctx, `DELETE FROM personal_playlists WHERE system_kind='daily_mix'`); err != nil {
			return Settings{}, err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM daily_mixes`); err != nil {
			return Settings{}, err
		}
	}
	settings, err := s.readSettings(ctx, tx)
	if err != nil {
		return Settings{}, err
	}
	if err = tx.Commit(); err != nil {
		return Settings{}, err
	}
	if enabled {
		s.Wake()
	}
	return settings, nil
}

// Wake 让调度器按最新的声音分析和每日推荐设置重新检查。
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type Mix struct {
	Date            string                 `json:"date"`
	Generation      int                    `json:"generation"`
	PlaylistID      string                 `json:"playlist_id"`
	TrackCount      int                    `json:"track_count"`
	DurationSeconds float64                `json:"duration_seconds"`
	FreshTrackIDs   []string               `json:"fresh_track_ids"`
	Preview         []catalog.TrackSummary `json:"preview"`
}

// DailyMix 仅在生成新结果时加载声音索引，读取索引和选曲期间不占用事务连接。
func (s *Service) DailyMix(ctx context.Context, user string, refresh bool) (*Mix, error) {
	mix, plan, err := s.load(ctx, user, refresh, true, nil)
	if plan == nil || err != nil {
		return mix, err
	}
	return s.generateCurrent(ctx, user, refresh, true)
}

// generateCurrent 用当前索引生成，索引文件读坏时重建后再生成一次。声音分析不可用时返回空。
func (s *Service) generateCurrent(ctx context.Context, user string, refresh, preview bool) (*Mix, error) {
	var mix *Mix
	err := s.sonic.WithRecommendationIndex(ctx, func(idx *similar.Index) (err error) {
		mix, err = s.generateMix(ctx, user, refresh, preview, idx)
		return err
	})
	if errors.Is(err, similar.ErrUnavailable) {
		return nil, nil
	}
	return mix, err
}

type storedMix struct {
	Mix
	ids []string
}

func readMix(ctx context.Context, tx *sql.Tx, user, date string) (*storedMix, error) {
	m := storedMix{Mix: Mix{Date: date}}
	var ids, fresh []byte
	err := tx.QueryRowContext(ctx, `SELECT generation,array_to_json(track_ids),array_to_json(fresh_track_ids),coalesce(p.id::text,'')
 FROM daily_mixes m LEFT JOIN personal_playlists p ON p.user_id=m.user_id AND p.system_kind='daily_mix'
 WHERE m.user_id=$1 AND m.mix_date=$2::date`, user, date).Scan(&m.Generation, &ids, &fresh, &m.PlaylistID)
	if errors.Is(err, sql.ErrNoRows) {
		return &m, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(ids, &m.ids); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(fresh, &m.FreshTrackIDs); err != nil {
		return nil, err
	}
	return &m, nil
}

// mixPlan 是一次生成在事务内读到的全部输入。
type mixPlan struct {
	mix    *storedMix
	listed []*candidate
}

// generateMix 在事务外选曲，再另开事务保存。选曲期间该账号的结果被别的请求换掉时，按新的状态从头再来。
func (s *Service) generateMix(ctx context.Context, user string, refresh, preview bool, idx *similar.Index) (*Mix, error) {
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for {
		mix, plan, err := s.load(ctx, user, refresh, preview, idx)
		if plan == nil || err != nil {
			return mix, err
		}
		ids, fresh, err := generate(ctx, idx, plan.listed, user, plan.mix.Date, plan.mix.Generation+1)
		if err != nil {
			return nil, err
		}
		mix, err = s.store(ctx, user, refresh, preview, plan.mix, ids, fresh)
		if !errors.Is(err, errMixChanged) {
			return mix, err
		}
	}
}

// begin 开始一次对账号当日推荐的读写，不可用时返回空事务。
func (s *Service) begin(ctx context.Context, user string, refresh bool) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	var enabled bool
	if err = tx.QueryRowContext(ctx, `SELECT daily_mix_enabled FROM recommendation_settings WHERE id=1 FOR SHARE`).Scan(&enabled); err == nil {
		switch {
		case !enabled && refresh:
			err = ErrDisabled
		case !enabled || !s.sonic.Available():
			return nil, tx.Rollback()
		default:
			// 同一账号的读取、换批和调度串行；关闭开关需等待上述设置行的共享锁。
			_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('daily_mix:'||$1::text,0))`, user)
		}
	}
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// load 返回已保存的当日推荐；需要生成时改为返回计划，idx 为空的计划不含候选。
func (s *Service) load(ctx context.Context, user string, refresh, preview bool, idx *similar.Index) (*Mix, *mixPlan, error) {
	tx, err := s.begin(ctx, user, refresh)
	if tx == nil || err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	now := s.clock.Now().In(s.location)
	m, err := readMix(ctx, tx, user, now.Format(time.DateOnly))
	if err != nil {
		return nil, nil, err
	}
	if m.Generation == 0 || refresh {
		plan := &mixPlan{mix: m}
		if idx != nil {
			if plan.listed, err = candidates(ctx, tx, idx, user, m.Date, now); err != nil {
				return nil, nil, err
			}
		}
		return nil, plan, tx.Commit()
	}
	if m.PlaylistID == "" {
		// 声音分析重新开启后，用当天保存的结果恢复歌单。
		if m.PlaylistID, err = personal.ReplaceDailyMix(ctx, tx, user, m.ids); err != nil {
			return nil, nil, err
		}
	}
	mix, err := m.finish(ctx, tx, preview)
	return mix, nil, err
}

var errMixChanged = errors.New("daily mix changed during generation")

// store 核对选曲期间当日推荐没有变过，再保存新的一批。
func (s *Service) store(ctx context.Context, user string, refresh, preview bool, planned *storedMix, ids, fresh []string) (*Mix, error) {
	tx, err := s.begin(ctx, user, refresh)
	if tx == nil || err != nil {
		return nil, err
	}
	defer tx.Rollback()
	m, err := readMix(ctx, tx, user, planned.Date)
	if err != nil {
		return nil, err
	}
	if m.Generation != planned.Generation {
		return nil, errMixChanged
	}
	if ids, err = presentTracks(ctx, tx, ids); err != nil {
		return nil, err
	}
	if len(ids) < minimumMix {
		if m.Generation == 0 {
			if _, err = tx.ExecContext(ctx, `DELETE FROM personal_playlists WHERE user_id=$1 AND system_kind='daily_mix'`, user); err != nil {
				return nil, err
			}
		}
		return nil, tx.Commit()
	}
	m.Generation++
	m.ids = ids
	m.FreshTrackIDs = slices.DeleteFunc(fresh, func(id string) bool { return !slices.Contains(ids, id) })
	if err = m.save(ctx, tx, user); err != nil {
		return nil, err
	}
	return m.finish(ctx, tx, preview)
}

// presentTracks 去掉已不可播放的曲目。声音索引在后台刷新，选出的曲目可能刚被移除。
func presentTracks(ctx context.Context, tx *sql.Tx, ids []string) ([]string, error) {
	present, err := activeTracks(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(present, id) }), nil
}

func (m *storedMix) finish(ctx context.Context, tx *sql.Tx, preview bool) (*Mix, error) {
	if preview {
		if err := m.loadPreview(ctx, tx); err != nil {
			return nil, err
		}
		if m.TrackCount < minimumMix {
			return nil, tx.Commit()
		}
	}
	return &m.Mix, tx.Commit()
}

func (m *storedMix) save(ctx context.Context, tx *sql.Tx, user string) error {
	id, err := personal.ReplaceDailyMix(ctx, tx, user, m.ids)
	if err != nil {
		return err
	}
	m.PlaylistID = id
	if _, err = tx.ExecContext(ctx, `INSERT INTO daily_mixes(user_id,mix_date,generation,track_ids,fresh_track_ids)
 VALUES($1,$2::date,$3,$4::text[]::uuid[],$5::text[]::uuid[]) ON CONFLICT(user_id,mix_date)
 DO UPDATE SET generation=EXCLUDED.generation,track_ids=EXCLUDED.track_ids,fresh_track_ids=EXCLUDED.fresh_track_ids,created_at=now()`, user, m.Date, m.Generation, m.ids, m.FreshTrackIDs); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM daily_mixes WHERE user_id=$1 AND mix_date<$2::date-7`, user, m.Date)
	return err
}

func (m *storedMix) loadPreview(ctx context.Context, tx *sql.Tx) error {
	summaries, err := catalog.NewStore(tx).LoadTrackSummaries(ctx, m.ids)
	if err != nil {
		return err
	}
	m.FreshTrackIDs = slices.DeleteFunc(m.FreshTrackIDs, func(id string) bool { _, ok := summaries[id]; return !ok })
	m.Preview = make([]catalog.TrackSummary, 0, min(10, len(m.ids)))
	for _, id := range m.ids {
		t, ok := summaries[id]
		if !ok {
			continue
		}
		m.TrackCount++
		if t.DurationSeconds != nil {
			m.DurationSeconds += *t.DurationSeconds
		}
		if len(m.Preview) < 10 {
			m.Preview = append(m.Preview, t)
		}
	}
	return nil
}
