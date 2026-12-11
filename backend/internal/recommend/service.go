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
}

func New(db *sql.DB, sonic *similar.Service, location *time.Location, clock Clock) *Service {
	if location == nil {
		location = time.UTC
	}
	if clock == nil {
		clock = wallClock{}
	}
	return &Service{db: db, sonic: sonic, location: location, clock: clock, wake: make(chan struct{}, 1)}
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

// DailyMix 仅在生成新结果时加载声音索引，读取索引前释放事务连接。
func (s *Service) DailyMix(ctx context.Context, user string, refresh bool) (*Mix, error) {
	mix, err := s.withMix(ctx, user, refresh, true, nil)
	if !errors.Is(err, errNeedIndex) {
		return mix, err
	}
	idx, err := s.sonic.RecommendationIndex(ctx)
	if errors.Is(err, similar.ErrUnavailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.withMix(ctx, user, refresh, true, idx)
}

var errNeedIndex = errors.New("generation requires sonic index")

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

func (s *Service) withMix(ctx context.Context, user string, refresh, preview bool, idx *similar.RecommendationIndex) (*Mix, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var enabled bool
	if err = tx.QueryRowContext(ctx, `SELECT daily_mix_enabled FROM recommendation_settings WHERE id=1 FOR SHARE`).Scan(&enabled); err != nil {
		return nil, err
	}
	if !enabled && refresh {
		return nil, ErrDisabled
	}
	if !enabled || !s.sonic.Available() {
		return nil, nil
	}
	// 同一账号的读取、换批和调度串行；关闭开关需等待上述设置行的共享锁。
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('daily_mix:'||$1::text,0))`, user); err != nil {
		return nil, err
	}
	now := s.clock.Now().In(s.location)
	m, err := readMix(ctx, tx, user, now.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	if m.Generation == 0 || refresh {
		if idx == nil {
			return nil, errNeedIndex
		}
		tracks, err := candidates(ctx, tx, idx, user, m.Date, now)
		if err != nil {
			return nil, err
		}
		ids, fresh := generate(tracks, user, m.Date, m.Generation+1)
		if len(ids) == 0 {
			if m.Generation == 0 {
				if _, err = tx.ExecContext(ctx, `DELETE FROM personal_playlists WHERE user_id=$1 AND system_kind='daily_mix'`, user); err != nil {
					return nil, err
				}
			}
			return nil, tx.Commit()
		}
		m.Generation++
		m.ids, m.FreshTrackIDs = ids, fresh
		if err = m.save(ctx, tx, user); err != nil {
			return nil, err
		}
	} else if m.PlaylistID == "" {
		// 声音分析重新开启后，用当天保存的结果恢复歌单。
		m.PlaylistID, err = personal.ReplaceDailyMix(ctx, tx, user, m.ids)
		if err != nil {
			return nil, err
		}
	}
	if preview {
		if err = m.loadPreview(ctx, tx); err != nil {
			return nil, err
		}
		if m.TrackCount < 10 {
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
