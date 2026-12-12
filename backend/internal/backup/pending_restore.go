package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

const restoreStateName = ".roomusic-restore-state.json"

type LastRestore struct {
	SafetyBackup    *string    `json:"safety_backup"`
	Name            string     `json:"name"`
	BackupCreatedAt time.Time  `json:"backup_created_at"`
	RequestedAt     time.Time  `json:"requested_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	Result          string     `json:"result"`
	Reason          *string    `json:"reason"`
}

type restoreState struct {
	LastRestore
	Version int    `json:"version"`
	Phase   string `json:"phase"`
	ActorID string `json:"actor_id"`
}

func (s *Service) readRestoreState() (*restoreState, error) {
	f, err := os.OpenFile(filepath.Join(s.settings.Directory, restoreStateName), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	unreadable := failure("restore", "state_unreadable")
	if err != nil {
		return nil, unreadable
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, unreadable
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	var st restoreState
	if err != nil || len(data) > 65536 || json.Unmarshal(data, &st) != nil || !st.valid() {
		return nil, unreadable
	}
	return &st, nil
}

func (st restoreState) valid() bool {
	if st.Version != 1 || st.ActorID == "" || st.RequestedAt.IsZero() || st.BackupCreatedAt.IsZero() {
		return false
	}
	if !fileNamePattern.MatchString(st.Name) && !(st.Phase == "finished" && st.ActorID == "cli" && filepath.IsLocal(st.Name) && filepath.Base(st.Name) == st.Name) {
		return false
	}
	if st.SafetyBackup != nil {
		source, _, ok := parseName(*st.SafetyBackup)
		if !ok || source != SourcePreRestore {
			return false
		}
	}
	switch st.Phase {
	case "requested", "restoring":
		return (st.Phase == "restoring") == (st.SafetyBackup != nil) && st.FinishedAt == nil && st.Result == "" && st.Reason == nil
	case "blocked":
		return st.SafetyBackup != nil && st.Result == "failed" && st.Reason != nil && *st.Reason == "rollback_failed" && st.FinishedAt != nil && !st.FinishedAt.IsZero()
	case "finished":
		if st.FinishedAt == nil || st.FinishedAt.IsZero() {
			return false
		}
		switch st.Result {
		case "restored":
			return (st.SafetyBackup != nil || st.ActorID == "cli") && st.Reason == nil
		case "rolled_back":
			return st.SafetyBackup != nil && st.Reason != nil && *st.Reason == "restore"
		case "failed":
			if st.Reason == nil {
				return false
			}
			switch *st.Reason {
			case "connections", "safety_backup", "permission", "invalid_backup", "newer_version", "restore":
				return true
			}
		}
	}
	return false
}

func (s *Service) saveRestore(st *restoreState) error {
	if err := s.writeJSONState(restoreStateName, st); err != nil {
		return err
	}
	reason := ""
	if st.Reason != nil {
		reason = *st.Reason
	}
	s.logger.Info("恢复阶段已记录", "reason", reason, "event", "backup.restore.phase", "phase", st.Phase, "file", st.Name, "actor_id", st.ActorID, "result", st.Result)
	return nil
}

func (s *Service) RequestRestore(ctx context.Context, db *sql.DB, name, actorID string) (time.Time, error) {
	s.restoreMu.Lock()
	defer s.restoreMu.Unlock()
	// 文件检验与等待数据库连接时不占用备份服务的状态锁。
	check := func() error {
		st, err := s.readRestoreState()
		if err != nil {
			return err
		}
		if st != nil && st.Phase != "finished" {
			return &RestoreError{Reason: "restore_pending"}
		}
		if s.running != nil {
			return ErrBusy
		}
		if s.closing {
			return &RestoreError{Reason: "prepare"}
		}
		return nil
	}
	s.mu.Lock()
	err := check()
	s.mu.Unlock()
	if err != nil {
		return time.Time{}, err
	}
	preview, err := s.PreviewRestore(ctx, db, name)
	if err != nil {
		return time.Time{}, err
	}
	if preview.BlockedReason != nil {
		return time.Time{}, &RestoreError{Reason: *preview.BlockedReason}
	}
	release, err := s.acquire(ctx, db, false)
	if err != nil {
		return time.Time{}, err
	}
	defer release()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = check(); err != nil {
		return time.Time{}, err
	}
	at := s.now().UTC()
	st := restoreState{
		Version: 1, Phase: "requested", ActorID: actorID,
		LastRestore: LastRestore{Name: name, BackupCreatedAt: preview.CreatedAt, RequestedAt: at},
	}
	if err = s.saveRestore(&st); err != nil {
		return time.Time{}, err
	}
	s.closing = true
	return at, nil
}

func (s *Service) finishRestore(st *restoreState, result, reason string) error {
	at := s.now().UTC()
	st.Phase = "finished"
	st.Result = result
	st.FinishedAt = &at
	st.Reason = nil
	if reason != "" {
		st.Reason = &reason
	}
	if reason == "rollback_failed" {
		st.Phase = "blocked"
	}
	return s.saveRestore(st)
}

func (s *Service) blocked(st *restoreState) error {
	command := "docker compose run --rm app restore " + *st.SafetyBackup
	if config.UseEmbeddedPostgres() {
		command = "docker compose stop app && " + command
	}
	s.logger.Error("请停止应用，使用恢复前备份还原数据库", "event", "backup.restore.blocked", "command", command)
	return &RestoreError{Reason: "rollback_failed"}
}

func (s *Service) rollbackRestore(ctx context.Context, st *restoreState) error {
	r, err := s.openRestore(ctx, *st.SafetyBackup, false)
	if err == nil {
		defer r.Close()
		if err = r.prepareRecovery(ctx, true); err == nil {
			_, err = r.rebuild(ctx, *st.SafetyBackup)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return s.finishRestore(st, "rolled_back", "restore")
	}
	if err = s.finishRestore(st, "failed", "rollback_failed"); err != nil {
		return err
	}
	return s.blocked(st)
}

// RunPendingRestore 在迁移之前运行。读取或持久化阶段失败时必须停止启动。
func (s *Service) RunPendingRestore(ctx context.Context) error {
	st, err := s.readRestoreState()
	if err != nil || st == nil || st.Phase == "finished" {
		return err
	}
	if st.Phase == "blocked" {
		return s.blocked(st)
	}
	if st.Phase == "restoring" {
		return s.rollbackRestore(ctx, st)
	}
	r, err := s.openRestore(ctx, st.Name, true)
	if err == nil {
		defer r.Close()
		if r.Preview.NewerVersion {
			err = &RestoreError{Reason: "newer_version"}
		} else {
			err = r.prepareDatabase(ctx, true)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return s.finishRestore(st, "failed", restoreFailureReason(err))
	}
	safety, err := s.RunNow(ctx, r.db, SourcePreRestore)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return s.finishRestore(st, "failed", "safety_backup")
	}
	st.SafetyBackup = &safety.Name
	if err = waitConnections(ctx, true, r.checkConnections); err != nil {
		return s.finishRestore(st, "failed", restoreFailureReason(err))
	}
	st.Phase = "restoring"
	if err = s.saveRestore(st); err != nil {
		return err
	}
	_, err = r.rebuild(ctx, safety.Name)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return s.finishRestore(st, "restored", "")
	}
	var re *RestoreError
	if errors.As(err, &re) && re.SafetyBackup == "" {
		return s.finishRestore(st, "failed", restoreFailureReason(err))
	}
	return s.rollbackRestore(ctx, st)
}

func restoreFailureReason(err error) string {
	if errors.Is(err, ErrNotFound) {
		return "invalid_backup"
	}
	var re *RestoreError
	if errors.As(err, &re) {
		switch re.Reason {
		case "invalid_backup", "permission", "connections", "newer_version":
			return re.Reason
		}
	}
	return "restore"
}
