package upload

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"time"

	"golang.org/x/sys/unix"
)

func removeStaging(base, batch, folder string) error {
	parent, name := staging, batch
	if folder != "" {
		parent, name = path.Join(staging, batch), folder
	}
	dir, err := openDir(base, parent, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return diskError(err)
	}
	defer dir.Close()
	if err := removeTreeAt(dir, name); err != nil || folder != "" {
		return diskError(err)
	}
	root, err := openDir(base, "", false)
	if err != nil {
		return diskError(err)
	}
	defer root.Close()
	err = unix.Unlinkat(int(root.Fd()), staging, unix.AT_REMOVEDIR)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
		return nil
	}
	return diskError(err)
}

func removeTreeAt(parent *os.File, name string) error {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		err = unix.Unlinkat(int(parent.Fd()), name, 0)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	for {
		names, readErr := dir.Readdirnames(64)
		for _, child := range names {
			if err = removeTreeAt(dir, child); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	err = unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Service) Cancel(ctx context.Context, batch, folder string) (Batch, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback()
	loc, err := lockBatch(ctx, tx, batch)
	if err != nil {
		return Batch{}, err
	}
	if folder != "" {
		var status string
		err = tx.QueryRowContext(ctx, "SELECT status FROM upload_folders WHERE batch_id=$1 AND id=$2", batch, folder).Scan(&status)
		if err != nil {
			return Batch{}, missing(err)
		}
		if status == "done" {
			return Batch{}, errClosed
		}
	}
	if loc.status == "uploading" {
		if err = stopFolders(ctx, tx, loc.path, batch, folder, false); err != nil {
			return Batch{}, err
		}
		if folder == "" {
			_, err = tx.ExecContext(ctx, "UPDATE upload_batches SET status='cancelled',updated_at=now(),finished_at=now(),cleanup_pending=true WHERE id=$1", batch)
		} else {
			if _, err = tx.ExecContext(ctx, "UPDATE upload_batches SET updated_at=now() WHERE id=$1", batch); err == nil {
				err = finishBatch(ctx, tx, batch)
			}
		}
		if err != nil {
			return Batch{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Batch{}, err
	}
	if err = removeStaging(loc.path, batch, folder); err != nil {
		return Batch{}, err
	}
	if err = s.finalize(ctx, batch); err != nil {
		return Batch{}, err
	}
	return s.Get(ctx, batch)
}

func stopFolders(ctx context.Context, tx *sql.Tx, base, batch, folder string, interrupted bool) error {
	if err := reconcilePublished(ctx, tx, base, batch, folder); err != nil {
		return err
	}
	fileState, folderState := "cancelled", "cancelled"
	var reason *string
	if interrupted {
		fileState, folderState = "failed", "failed"
		code := "upload_interrupted"
		reason = &code
	}
	_, err := tx.ExecContext(ctx, `UPDATE upload_files f SET state=$3,error=$4,hash_state=NULL FROM upload_folders d WHERE f.folder_id=d.id
		AND d.batch_id=$1 AND (NULLIF($2,'') IS NULL OR d.id=NULLIF($2,'')::uuid) AND d.status NOT IN ('done','cancelled')
		AND f.state NOT IN ('published','same','skipped','cancelled')`, batch, folder, fileState, reason)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE upload_folders SET status=$3 WHERE batch_id=$1 AND (NULLIF($2,'') IS NULL OR id=NULLIF($2,'')::uuid)
		AND status NOT IN ('done','cancelled')`, batch, folder, folderState)
	return err
}

func (s *Service) expire(ctx context.Context, batch string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var base string
	err = tx.QueryRowContext(ctx, `UPDATE upload_batches SET status='interrupted',finished_at=now(),updated_at=now(),cleanup_pending=true
		WHERE id=$1 AND status='uploading' AND updated_at<now()-interval '24 hours' RETURNING root_path`, batch).Scan(&base)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		if err = stopFolders(ctx, tx, base, batch, "", true); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return s.finalize(ctx, batch)
}

func (s *Service) Cleanup(ctx context.Context) error {
	var after string
	var firstError error
	for {
		rows, err := s.db.QueryContext(ctx, `SELECT id FROM upload_batches WHERE (cleanup_pending OR (status='uploading' AND updated_at<now()-interval '24 hours'))
			AND (NULLIF($1,'') IS NULL OR id>NULLIF($1,'')::uuid) ORDER BY id LIMIT 100`, after)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			if err = rows.Scan(&after); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, after)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if err = s.expire(ctx, id); err != nil && firstError == nil {
				firstError = err
			}
		}
		if len(ids) < 100 {
			return firstError
		}
	}
}

func (s *Service) RunCleanup(ctx context.Context, logger *slog.Logger) {
	timer := time.NewTicker(time.Hour)
	defer timer.Stop()
	for {
		if err := s.Cleanup(ctx); err != nil && ctx.Err() == nil {
			logger.Error("上传暂存清理失败", "event", "library.upload.cleanup_failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-s.scanRetry:
			// 活动扫描可能只覆盖别的目录，等协调锁可用后再领取待扫描批次。
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
	}
}
