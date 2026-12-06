package upload

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path"

	"github.com/qlqq/roomusic/backend/internal/library"
	"golang.org/x/sys/unix"
)

func (s *Service) completeFile(ctx context.Context, batch string, f storedFile) (File, error) {
	folder := f.folder
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return File{}, err
	}
	defer tx.Rollback()
	loc, err := lockBatch(ctx, tx, batch)
	if err != nil {
		return File{}, err
	}
	var folderState string
	err = tx.QueryRowContext(ctx, "SELECT status FROM upload_folders WHERE batch_id=$1 AND id=$2", batch, folder).Scan(&folderState)
	if err != nil {
		return File{}, missing(err)
	}
	if loc.status == "uploading" && folderState != "done" && folderState != "cancelled" {
		var waiting bool
		err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM upload_files WHERE folder_id=$1 AND state IN ('pending','failed'))", folder).Scan(&waiting)
		if err != nil {
			return File{}, err
		}
		if !waiting {
			if err = loc.requireActive(ctx, tx); err != nil {
				return File{}, err
			}
			if err := s.publishFolder(ctx, tx, loc.path, batch, folder); err != nil {
				return File{}, err
			}
			folderState = "done"
			if _, err = tx.ExecContext(ctx, "UPDATE upload_folders SET status='done' WHERE id=$1", folder); err != nil {
				return File{}, err
			}
		}
	}
	if err = finishBatch(ctx, tx, batch); err != nil {
		return File{}, err
	}
	err = tx.QueryRowContext(ctx, "SELECT received,state,error FROM upload_files WHERE id=$1", f.ID).Scan(&f.Received, &f.State, &f.Error)
	if err != nil {
		return File{}, missing(err)
	}
	if err = tx.Commit(); err != nil {
		return File{}, err
	}
	if folderState == "done" || folderState == "cancelled" {
		if err = removeStaging(loc.path, batch, folder); err != nil {
			return File{}, err
		}
	}
	if err = s.finalize(ctx, batch); err != nil {
		return File{}, err
	}
	return f.File, nil
}

func (s *Service) publishFolder(ctx context.Context, tx *sql.Tx, base, batch, folder string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,relative_path,sha256 FROM upload_files WHERE folder_id=$1 AND state='staged' ORDER BY relative_path", folder)
	if err != nil {
		return err
	}
	var files []storedFile
	for rows.Next() {
		f := storedFile{folder: folder}
		if err = rows.Scan(&f.ID, &f.RelativePath, &f.digest); err != nil {
			rows.Close()
			return err
		}
		files = append(files, f)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, f := range files {
		state, err := publishFile(base, batch, f)
		if err != nil {
			return s.commitFailure(ctx, tx, batch, f, err)
		}
		if _, err = tx.ExecContext(ctx, "UPDATE upload_files SET state=$2 WHERE id=$1", f.ID, state); err != nil {
			return err
		}
	}
	return nil
}

func publishFile(base, batch string, f storedFile) (string, error) {
	stage, err := openDir(base, path.Join(staging, batch, f.folder), false)
	if err != nil {
		return "", diskError(err)
	}
	defer stage.Close()
	dest, err := openDir(base, path.Dir(f.RelativePath), true)
	if err != nil {
		return "", diskError(err)
	}
	defer dest.Close()
	name := path.Base(f.RelativePath)
	stageFD, destFD := int(stage.Fd()), int(dest.Fd())
	var st unix.Stat_t
	err = unix.Fstatat(stageFD, f.ID, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, fs.ErrNotExist) {
		// rename 已成功但数据库事务未提交时，核对目标内容后补记发布。
		actual, readErr := digestAt(dest, name)
		if readErr == nil && bytes.Equal(actual, f.digest) {
			return "published", nil
		}
		return "", errUnavailable
	}
	if err != nil {
		return "", diskError(err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", errInvalid
	}
	inheritOwner(destFD, stageFD, f.ID)
	err = renameNew(stageFD, f.ID, destFD, name)
	if errors.Is(err, fs.ErrExist) {
		var existing unix.Stat_t
		if unix.Fstatat(destFD, name, &existing, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Dev == existing.Dev && st.Ino == existing.Ino {
			// 硬链接发布后进程中断，清理暂存时会移除原链接。
			return "published", nil
		}
		actual, readErr := digestAt(dest, name)
		if readErr != nil {
			return "", diskError(readErr)
		}
		if bytes.Equal(actual, f.digest) {
			return "same", nil
		}
		return "skipped", nil
	}
	if err != nil {
		return "", diskError(err)
	}
	if err = dest.Sync(); err != nil {
		return "", diskError(err)
	}
	return "published", nil
}

func finishBatch(ctx context.Context, tx *sql.Tx, batch string) error {
	_, err := tx.ExecContext(ctx, `UPDATE upload_batches SET status=CASE WHEN EXISTS(SELECT FROM upload_folders WHERE batch_id=$1 AND status='done') THEN 'finished' ELSE 'cancelled' END,
		finished_at=clock_timestamp(),updated_at=clock_timestamp(),cleanup_pending=true WHERE id=$1 AND status='uploading' AND NOT EXISTS
		(SELECT FROM upload_folders WHERE batch_id=$1 AND status NOT IN ('done','cancelled'))`, batch)
	return err
}

// 在 rename 与数据库提交之间停机后，取消或过期也必须把已经发布的文件纳入扫描。
func reconcilePublished(ctx context.Context, tx *sql.Tx, base, batch, folder string) error {
	rows, err := tx.QueryContext(ctx, `SELECT f.id,d.id,f.relative_path,f.sha256 FROM upload_files f JOIN upload_folders d ON d.id=f.folder_id
		WHERE d.batch_id=$1 AND (NULLIF($2,'') IS NULL OR d.id=NULLIF($2,'')::uuid) AND f.state IN ('staged','failed') AND f.sha256 IS NOT NULL`, batch, folder)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var f storedFile
		if err := rows.Scan(&f.ID, &f.folder, &f.RelativePath, &f.digest); err != nil {
			return err
		}
		dir, err := openDir(base, path.Join(staging, batch, f.folder), false)
		if err == nil {
			var st unix.Stat_t
			err = unix.Fstatat(int(dir.Fd()), f.ID, &st, unix.AT_SYMLINK_NOFOLLOW)
			dir.Close()
		}
		if !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		state, err := destinationState(base, f.RelativePath, f.digest)
		if err == nil && state == "same" {
			ids = append(ids, f.ID)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(ids) > 0 {
		_, err = tx.ExecContext(ctx, "UPDATE upload_files SET state='published',error=NULL WHERE id=ANY($1::uuid[])", ids)
	}
	return err
}

func (s *Service) finalize(ctx context.Context, batch string) error {
	var base string
	var needsScan bool
	err := s.db.QueryRowContext(ctx, `SELECT b.root_path,b.scan_id IS NULL AND EXISTS(
		SELECT FROM upload_folders d JOIN upload_files f ON f.folder_id=d.id WHERE d.batch_id=b.id AND f.state='published')
		FROM upload_batches b WHERE b.id=$1 AND b.status<>'uploading'`, batch).Scan(&base, &needsScan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = removeStaging(base, batch, ""); err != nil {
		return err
	}
	if needsScan {
		deferred, err := s.library.ScanUploadBatch(ctx, batch)
		if deferred || errors.Is(err, library.ErrCoordinationUnavailable) {
			select {
			case s.scanRetry <- struct{}{}:
			default:
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, "UPDATE upload_batches SET cleanup_pending=false WHERE id=$1 AND cleanup_pending", batch)
	return err
}
