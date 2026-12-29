package app

import (
	"context"
	"database/sql"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

// WithDiagnostics 把进程入口的日志环和启动时间注入应用。
func WithDiagnostics(logs *diagnostics.LogRing, startedAt time.Time) Option {
	return func(o *options) { o.diagnosticLogs = logs; o.startedAt = startedAt }
}

func WithReadOnlyDatabase(pool *sql.DB) Option {
	return func(o *options) { o.readOnlyDatabase = pool }
}

func newDiagnostics(database *sql.DB, settings config.Server, scans *library.Service, store *catalog.Store, assembly options) *diagnostics.Service {
	logs := assembly.diagnosticLogs
	started := assembly.startedAt
	if started.IsZero() {
		started = time.Now()
	}
	return &diagnostics.Service{
		Database: database, ReadOnlyDatabase: assembly.readOnlyDatabase, StartedAt: started, Logs: logs,
		DataDirectory: settings.DataDirectory, BackupDirectory: settings.Backup.Directory, DeployDirectory: settings.DeployDirectory,
		CatalogStats: func(ctx context.Context) (any, error) { return store.CatalogStats(ctx) },
		MusicDirectories: func(ctx context.Context) ([]diagnostics.Directory, error) {
			registered, err := scans.ListRootLocations(ctx)
			if err != nil {
				return nil, err
			}
			out := []diagnostics.Directory{}
			for _, root := range registered {
				if root.Active {
					out = append(out, diagnostics.Directory{Kind: "music", RootID: root.ID, Path: root.Path})
				}
			}
			return out, nil
		},
	}
}

func (d diagnosticSettings) registerReports(service *diagnostics.Service, store *catalog.Store, scans *library.Service) {
	service.Features = d.features
	service.ReleaseGroupReport = func(ctx context.Context, id string) (any, error) { return releaseGroupReport(ctx, id, store, scans, d) }
}
