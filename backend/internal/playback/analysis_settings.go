package playback

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
)

const (
	MaxAnalysisWorkers = 16
	loudnessLibrary    = "library"
	loudnessPlayback   = "playback"
	loudnessOff        = "off"
)

var (
	ErrAnalysisSettingsInput = errors.New("invalid audio analysis settings")
	ErrSonicUnsupported      = errors.New("sonic analysis unavailable")
	ErrSonicDisabled         = errors.New("sonic analysis disabled")
	ErrLoudnessUnavailable   = errors.New("loudness analysis unavailable")
)

// AnalysisDeployment 是进程启动时确定的分析能力和默认首数。
type AnalysisDeployment struct {
	SonicAllowed, SonicReady, LoudnessAvailable bool
	WorkersFromEnv                              int
}

type AudioAnalysisSettings struct {
	SonicStatus       string `json:"sonic_status"`
	SonicPaused       bool   `json:"sonic_paused"`
	Workers           int    `json:"workers"`
	LoudnessAvailable bool   `json:"loudness_available"`
	LoudnessMode      string `json:"loudness_mode"`
}

type AnalysisSettingsUpdate struct {
	SonicEnabled, SonicPaused *bool
	Workers                   *int
	LoudnessMode              *string
}

// AnalysisSettings 在单行设置提交后发布新状态。写请求串行，分析期间读取设置不需要数据库连接。
type AnalysisSettings struct {
	db                   *sql.DB
	deployment           AnalysisDeployment
	updateMu             sync.Mutex
	mu                   sync.RWMutex
	current              AudioAnalysisSettings
	changed              chan struct{}
	modeVersion          uint64
	onModeChange         func(AudioAnalysisSettings)
	onAvailabilityChange func()
}

func NewAnalysisSettings(db *sql.DB, deployment AnalysisDeployment) *AnalysisSettings {
	deployment.WorkersFromEnv = max(1, deployment.WorkersFromEnv)
	s := &AnalysisSettings{db: db, deployment: deployment, changed: make(chan struct{})}
	s.current = s.view(false, false, deployment.WorkersFromEnv, loudnessLibrary)
	return s
}

func (s *AnalysisSettings) view(enabled, paused bool, workers int, loudnessMode string) AudioAnalysisSettings {
	status := "disabled"
	switch {
	case !s.deployment.SonicAllowed:
		status = "deployment_off"
	case !s.deployment.SonicReady || !s.deployment.LoudnessAvailable:
		status = "unavailable"
	case enabled:
		status = "enabled"
	}
	return AudioAnalysisSettings{
		SonicStatus: status, SonicPaused: status == "enabled" && paused, Workers: workers,
		LoudnessAvailable: s.deployment.LoudnessAvailable, LoudnessMode: loudnessMode,
	}
}

// Load 在启动工作者和监听请求前载入迁移创建的单行。
func (s *AnalysisSettings) Load(ctx context.Context) error {
	var enabled, paused bool
	var workers int
	var loudnessMode string
	err := s.db.QueryRowContext(ctx, `SELECT sonic_enabled, sonic_paused, COALESCE(workers, $1::integer), loudness_mode
 FROM audio_analysis_settings WHERE id=1`, s.deployment.WorkersFromEnv).Scan(&enabled, &paused, &workers, &loudnessMode)
	if err != nil {
		return fmt.Errorf("load audio analysis settings: %w", err)
	}
	s.current = s.view(enabled, paused, workers, loudnessMode)
	return nil
}

func (s *AnalysisSettings) Settings() AudioAnalysisSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

func (s *AnalysisSettings) SonicAvailable() bool { return s.Settings().SonicStatus == "enabled" }

// OnAvailabilityChange 在装配时连接每日推荐调度器。
func (s *AnalysisSettings) OnAvailabilityChange(wake func()) { s.onAvailabilityChange = wake }

func (s *AnalysisSettings) Update(ctx context.Context, patch AnalysisSettingsUpdate) (AudioAnalysisSettings, error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	before := s.Settings()
	if patch == (AnalysisSettingsUpdate{}) {
		return before, ErrAnalysisSettingsInput
	}
	if patch.Workers != nil && (*patch.Workers < 1 || *patch.Workers > MaxAnalysisWorkers) {
		return before, ErrAnalysisSettingsInput
	}
	if patch.LoudnessMode != nil {
		switch *patch.LoudnessMode {
		case loudnessLibrary, loudnessPlayback, loudnessOff:
		default:
			return before, ErrAnalysisSettingsInput
		}
	}
	if !before.LoudnessAvailable && (patch.Workers != nil || patch.LoudnessMode != nil) {
		return before, ErrLoudnessUnavailable
	}
	enabled := before.SonicStatus == "enabled"
	pauseUpdate := patch.SonicPaused
	if patch.SonicEnabled != nil {
		if *patch.SonicEnabled && (before.SonicStatus == "deployment_off" || before.SonicStatus == "unavailable") {
			return before, ErrSonicUnsupported
		}
		if *patch.SonicEnabled != enabled && pauseUpdate == nil {
			reset := false
			pauseUpdate = &reset
		}
		enabled = *patch.SonicEnabled
	}
	if patch.SonicPaused != nil && !enabled {
		return before, ErrSonicDisabled
	}
	var storedEnabled, storedPaused bool
	var workers int
	var loudnessMode string
	err := s.db.QueryRowContext(ctx, `UPDATE audio_analysis_settings
 SET sonic_enabled=COALESCE($1,sonic_enabled), sonic_paused=COALESCE($2,sonic_paused),
 workers=COALESCE($3,workers), loudness_mode=COALESCE($4,loudness_mode)
 WHERE id=1 RETURNING sonic_enabled,sonic_paused,COALESCE(workers,$5::integer),loudness_mode`,
		patch.SonicEnabled, pauseUpdate, patch.Workers, patch.LoudnessMode, s.deployment.WorkersFromEnv).
		Scan(&storedEnabled, &storedPaused, &workers, &loudnessMode)
	if err != nil {
		return before, err
	}
	after := s.view(storedEnabled, storedPaused, workers, loudnessMode)
	if before != after {
		sonicChanged := before.SonicStatus != after.SonicStatus || before.SonicPaused != after.SonicPaused
		s.mu.Lock()
		s.current = after
		if sonicChanged || before.LoudnessMode != after.LoudnessMode {
			s.modeVersion++
		}
		if sonicChanged && s.onModeChange != nil {
			s.onModeChange(after)
		}
		close(s.changed)
		s.changed = make(chan struct{})
		s.mu.Unlock()
		if before.SonicStatus != after.SonicStatus && s.onAvailabilityChange != nil {
			s.onAvailabilityChange()
		}
	}
	return after, nil
}

func (s *AnalysisSettings) snapshot() (AudioAnalysisSettings, uint64, <-chan struct{}) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current, s.modeVersion, s.changed
}
