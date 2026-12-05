// Package updatecheck 读取最新正式版并保存管理员的新版本提示设置。
package updatecheck

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type Options struct {
	Version   string
	ForcedOff bool
	MockURL   string
}

type Service struct {
	db       *sql.DB
	options  Options
	endpoint string
	client   *http.Client
	wake     chan struct{}
	mu       sync.Mutex
	cancel   context.CancelFunc
}

func New(db *sql.DB, opts Options) *Service {
	base := "https://api.github.com"
	if opts.MockURL != "" {
		base = strings.TrimRight(opts.MockURL, "/") + "/github"
	}
	repo := strings.TrimPrefix(buildinfo.ProjectURL, "https://github.com/")
	mock := sources.NewMockHost(opts.MockURL)
	client, err := egress.NewClient(mock.EgressOptions(egress.Options{Policy: egress.PublicOnly, Timeout: 10 * time.Second}))
	if err != nil {
		panic(err)
	}
	return &Service{db: db, options: opts, client: client, endpoint: base + "/repos/" + repo + "/releases/latest", wake: make(chan struct{}, 1)}
}

type Status struct {
	Enabled         bool       `json:"enabled"`
	ForcedOff       bool       `json:"forced_off"`
	CurrentVersion  *string    `json:"current_version"`
	LatestVersion   *string    `json:"latest_version"`
	ReleaseURL      *string    `json:"release_url"`
	UpdateAvailable bool       `json:"update_available"`
	LastAttemptAt   *time.Time `json:"last_attempt_at"`
	LastSuccessAt   *time.Time `json:"last_success_at"`
	LastError       *string    `json:"last_error"`
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	status := Status{ForcedOff: s.options.ForcedOff}
	err := s.db.QueryRowContext(ctx, `SELECT enabled, latest_version, release_url, last_attempt_at, last_success_at, last_error
		FROM update_check WHERE id`).Scan(&status.Enabled, &status.LatestVersion, &status.ReleaseURL, &status.LastAttemptAt, &status.LastSuccessAt, &status.LastError)
	if err != nil {
		return Status{}, err
	}
	if version := s.options.Version; version != "" {
		status.CurrentVersion = &version
	}
	status.Enabled = status.Enabled && !status.ForcedOff
	if !status.Enabled {
		status.LatestVersion, status.ReleaseURL = nil, nil
	} else if status.LatestVersion != nil {
		status.UpdateAvailable = newerVersion(s.options.Version, *status.LatestVersion)
	}
	return status, nil
}

var ErrForcedOff = errors.New("部署配置已关闭新版本检查")

func (s *Service) SetEnabled(ctx context.Context, enabled bool) error {
	if s.options.ForcedOff {
		return ErrForcedOff
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `UPDATE update_check SET enabled=$1 WHERE id`, enabled); err != nil {
		return err
	}
	if !enabled && s.cancel != nil {
		s.cancel()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}
