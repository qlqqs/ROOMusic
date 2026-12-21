package backup

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

type BackupInspection struct {
	Name            string           `json:"name"`
	CreatedAt       time.Time        `json:"created_at"`
	SizeBytes       int64            `json:"size_bytes"`
	BackupMigration MigrationSummary `json:"backup_migration"`
	NewerVersion    bool             `json:"-"`
}

type WebRestorePreview struct {
	BackupInspection
	CurrentMigration MigrationSummary `json:"current_migration"`
	BlockedReason    *string          `json:"blocked_reason"`
}

func (s *Service) InspectBackup(ctx context.Context, name string) (BackupInspection, error) {
	r, err := s.openRestore(ctx, name, true)
	if err != nil {
		return BackupInspection{}, err
	}
	defer r.Close()
	p := r.Preview
	return BackupInspection{Name: p.Name, CreatedAt: p.CreatedAt, SizeBytes: p.SizeBytes, BackupMigration: p.BackupMigrations, NewerVersion: p.NewerVersion}, nil
}

func (s *Service) openRestore(ctx context.Context, name string, requireMigrations bool) (*RestoreSession, error) {
	file, _, err := s.OpenBackup(name)
	if err != nil {
		return nil, err
	}
	r := &RestoreSession{service: s, file: file}
	if err := r.inspect(ctx, name, requireMigrations); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func (r *RestoreSession) inspect(ctx context.Context, name string, requireMigrations bool) error {
	invalid := &RestoreError{Reason: "invalid_backup"}
	info, err := r.file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return invalid
	}
	_, env, err := connectionArguments(r.service.settings.DatabaseURL)
	if err != nil {
		return err
	}
	// 只保留目录开头的创建时间，大型曲库的目录可以远超缓冲区。
	header := &boundedBuffer{limit: 4096}
	if err = r.service.verify(ctx, r.file, env, header); err != nil {
		return invalid
	}
	created, err := archiveCreatedAt(header.String())
	if err != nil {
		return invalid
	}
	migrations, err := r.service.archiveMigrations(ctx, r.file, env)
	if err != nil || (requireMigrations && migrations.Rows == 0) {
		return invalid
	}
	latest, err := postgres.LatestMigrationVersion()
	if err != nil {
		return &RestoreError{Reason: "prepare"}
	}
	r.Preview = RestorePreview{Name: name, CreatedAt: created, SizeBytes: info.Size(), BackupMigrations: migrations, NewerVersion: migrations.Version > latest}
	return nil
}

func archiveCreatedAt(header string) (time.Time, error) {
	for line := range strings.SplitSeq(header, "\n") {
		if stamp, ok := strings.CutPrefix(strings.TrimSpace(line), "; Archive created at "); ok {
			for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05"} {
				if at, err := time.ParseInLocation(layout, strings.TrimSpace(stamp), time.Local); err == nil {
					return at.UTC(), nil
				}
			}
		}
	}
	return time.Time{}, errors.New("备份创建时间无效")
}

func (s *Service) PreviewRestore(ctx context.Context, db *sql.DB, name string) (WebRestorePreview, error) {
	inspection, err := s.InspectBackup(ctx, name)
	if err != nil {
		return WebRestorePreview{}, err
	}
	preview := WebRestorePreview{BackupInspection: inspection}
	_, _, permitted, err := restorePermission(ctx, db)
	if err != nil {
		return WebRestorePreview{}, err
	}
	preview.CurrentMigration, err = databaseMigrations(ctx, db)
	if err != nil {
		return WebRestorePreview{}, &RestoreError{Reason: "connect"}
	}
	if inspection.NewerVersion {
		reason := "newer_version"
		preview.BlockedReason = &reason
	} else if !permitted {
		reason := "permission"
		preview.BlockedReason = &reason
	}
	return preview, nil
}

// 每秒检查一次其他客户端连接，最多等 30 秒。检查的期限比等待晚 10 秒：
// 两者相同时，最后一次检查会因拨号到期而失败，把仍有连接误报为连不上数据库。
func waitConnections(ctx context.Context, wait bool, check func(context.Context) error) error {
	if !wait {
		return check(ctx)
	}
	deadline := time.Now().Add(30 * time.Second)
	ctx, cancel := context.WithDeadline(ctx, deadline.Add(10*time.Second))
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		err := check(ctx)
		var re *RestoreError
		if !errors.As(err, &re) || re.Reason != "connections" || !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-ticker.C:
		}
	}
}
