package tagwriteback

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

var (
	ErrBusy          = errors.New("标签写入暂不可用，请稍后重试")
	errSuperseded    = errors.New("标签已被其他程序修改")
	errSourceChanged = errors.New("音频文件已变化")
	errHardLinked    = errors.New("音频文件有硬链接")
)

func (item *source) warn(message string, err error) {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	slog.Warn(message, "root_id", item.RootID, "relative_path", item.RelativePath, "error", err)
}

type batchRequest struct {
	// 运行开始时固定发行顺序。按运行恢复时先用 restoreReleaseIDs 取范围，再原样持久化。
	ReleaseIDs   []string
	RootID       string
	MaxBytes     int64
	RunID        string
	RestoreRunID string
	Cursor       int64
	Limit        int
	Checkpoint   func(context.Context, *sql.Tx, batchResult) error
	recovered    map[string][]string
}

type batchResult struct {
	Files   []File  `json:"files"`
	Summary Summary `json:"summary"`
	Next    int64   `json:"next"`
	Done    bool    `json:"done"`
}

func (service *Service) writeBatch(ctx context.Context, request batchRequest) (batchResult, error) {
	return service.batch(ctx, request, false)
}

func (service *Service) restoreBatch(ctx context.Context, request batchRequest) (batchResult, error) {
	return service.batch(ctx, request, true)
}

func guard(ctx context.Context, tx *sql.Tx) error {
	locked, err := library.TryLockScanCoordination(ctx, tx)
	if err != nil {
		return err
	}
	if !locked {
		return busyReason("scan_running")
	}
	if err = operations.GuardRedoWrite(ctx, tx, true); err != nil {
		var failure *operations.Failure
		if errors.As(err, &failure) && failure.Code == "redo_running" {
			return busyReason("redo_running")
		}
		return err
	}
	held, err := postgres.BackupLockHeld(ctx, tx)
	if err != nil {
		return err
	}
	if held {
		return busyReason("backup_running")
	}
	var scan bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock_shared($1),EXISTS(SELECT FROM curation_redo_runs WHERE state='running'),EXISTS(SELECT FROM scan_runs WHERE status='running')`, postgres.BackupAdvisoryLockKey).Scan(&locked, &held, &scan); err != nil {
		return err
	}
	if held {
		return busyReason("redo_running")
	}
	if !locked {
		return busyReason("backup_running")
	}
	if scan {
		return busyReason("scan_running")
	}
	return nil
}

func (service *Service) batch(ctx context.Context, request batchRequest, restore bool) (batchResult, error) {
	var result batchResult
	if request.Limit <= 0 || request.Cursor < 0 || request.RunID != "" && !uuid.Valid(request.RunID) || request.RestoreRunID != "" && (!restore || !uuid.Valid(request.RestoreRunID)) {
		return result, fs.ErrInvalid
	}
	service, unlock, err := service.claim(ctx)
	if err != nil {
		return result, err
	}
	defer unlock()
	probe, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	err = guard(ctx, probe)
	probe.Rollback()
	if err != nil {
		return result, err
	}
	items, err := service.page(ctx, request, restore, &result)
	if err != nil {
		return result, err
	}
	prior, err := service.priorFiles(ctx, items)
	if err != nil {
		return result, err
	}
	var conflicts []fileKey
	var prepared []*preparedFile
	defer func() {
		for _, file := range prepared {
			file.close()
		}
	}()
	for index := range items {
		if err = ctx.Err(); err != nil {
			break
		}
		item := &items[index]
		if fields, ok := request.recovered[item.TrackID]; ok {
			item.Reason = ""
			for _, field := range fields {
				item.Changes = append(item.Changes, Change{Field: field})
			}
			continue
		}
		if item.Reason != "" {
			continue
		}
		opened, reason := service.inspect(item)
		item.Reason = reason
		if opened == nil {
			continue
		}
		if reason != "" || !restore && len(item.Changes) == 0 {
			opened.close()
			continue
		}
		file := &preparedFile{item: item, opened: opened, pending: pending{Restore: restore, RunID: request.RunID}}
		if registerErr := service.snapshotFile(ctx, file, prior[item.key()]); registerErr != nil {
			opened.close()
			if errors.Is(registerErr, errSuperseded) {
				item.Reason = "superseded"
				conflicts = append(conflicts, item.key())
			} else {
				item.warn("准备标签原值失败", registerErr)
				item.Reason = "write_failed"
			}
			continue
		}
		prepared = append(prepared, file)
		opened.front.data = nil
	}
	if err == nil {
		err = supersede(ctx, service.db, conflicts)
	}
	if err == nil {
		err = service.registerFiles(ctx, prepared)
	}
	for _, file := range prepared {
		if err != nil {
			break
		}
		opened := file.opened
		if copyErr := service.prepareCopy(ctx, file); copyErr != nil {
			file.item.warn("准备标签副本失败", copyErr)
			file.item.Reason = "write_failed"
		}
		opened.newCover = nil
		opened.current, file.original.Tags, file.original.Front.data = nil, nil, nil
		file.observation = nil
	}
	if err == nil {
		err = service.saveCopies(ctx, prepared)
	}
	if err == nil {
		err = service.publish(ctx, items, prepared, request, &result)
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var abandoned []string
	for _, file := range prepared {
		if !file.started {
			if removeErr := file.unlink(); removeErr != nil {
				err = errors.Join(err, removeErr)
			} else {
				abandoned = append(abandoned, file.pending.Temp)
			}
		}
	}
	if len(abandoned) > 0 {
		err = errors.Join(err, abandon(cleanupCtx, service.db, abandoned))
	}
	if err == nil {
		err = service.discardCovers(cleanupCtx, prepared)
	}
	if err != nil {
		return batchResult{}, err
	}
	return result, nil
}

func (service *Service) page(ctx context.Context, request batchRequest, restore bool, result *batchResult) ([]source, error) {
	// 高 32 位定位发行，低 32 位是该发行内的文件序号。恢复删除登记不会使游标前移。
	index, offset := int(request.Cursor>>32), int(uint32(request.Cursor))
	if request.RestoreRunID != "" && len(request.ReleaseIDs) == 0 {
		return nil, fs.ErrInvalid
	}
	var items []source
	var size int64
	writable := map[string]bool{}
	for index < len(request.ReleaseIDs) && len(items) < request.Limit {
		limit := request.Limit - len(items)
		end := min(index+limit, len(request.ReleaseIDs))
		ids := request.ReleaseIDs[index:end]
		page, err := plans(ctx, service.db, ids, request.RootID, offset, limit+1, writable, restore)
		if err != nil {
			return nil, err
		}
		for position, item := range page[:min(limit, len(page))] {
			if request.MaxBytes > 0 && len(items)+position > 0 && item.size > request.MaxBytes-size {
				limit = position
				break
			}
			size += max(item.size, 0)
		}
		if len(page) > limit {
			items = append(items, page[:limit]...)
			next := page[limit].ReleaseID
			if next != ids[0] {
				offset = 0
				index += slices.Index(ids, next)
			}
			for _, item := range page[:limit] {
				if item.ReleaseID == next {
					offset++
				}
			}
			break
		}
		items = append(items, page...)
		index = end
		offset = 0
	}
	result.Next = int64(index)<<32 | int64(offset)
	result.Done = index >= len(request.ReleaseIDs)
	if request.RestoreRunID == "" || len(items) == 0 {
		return items, nil
	}
	var ids []string
	for _, item := range items {
		ids = append(ids, item.TrackID)
	}
	rows, err := service.db.QueryContext(ctx, `SELECT unnest(track_ids)::text FROM tag_writeback_files WHERE run_ids @> ARRAY[$1::uuid] AND track_ids && $2::uuid[]`, request.RestoreRunID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		matches[id] = true
	}
	for index := range items {
		if !matches[items[index].TrackID] {
			items[index].Reason = "not_written"
		}
	}
	return items, rows.Err()
}

func (service *Service) publish(ctx context.Context, items []source, prepared []*preparedFile, request batchRequest, result *batchResult) (err error) {
	release, locked, err := library.TryLockScanSession(ctx, service.connection)
	if err != nil {
		return err
	}
	if !locked {
		return busyReason("scan_running")
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err = errors.Join(err, release(unlockCtx))
	}()
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = guard(ctx, tx); err != nil {
		return err
	}
	var ids []string
	for _, file := range prepared {
		ids = append(ids, file.item.RootID)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,path FROM library_roots WHERE id=ANY($1::uuid[]) AND status='active' AND tag_writeback_enabled ORDER BY id FOR SHARE`, ids)
	if err != nil {
		return err
	}
	allowed := map[string]string{}
	for rows.Next() {
		var id, base string
		if err := rows.Scan(&id, &base); err != nil {
			rows.Close()
			return err
		}
		allowed[id] = base
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var names []string
	for _, file := range prepared {
		if file.item.Reason == "" {
			names = append(names, file.pending.Temp)
		}
	}
	if len(names) > 0 {
		var count int
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM (
		 SELECT w.root_id FROM tag_writeback_files w JOIN tracks t ON t.id=w.track_ids[1]
		 WHERE w.state='writing' AND w.pending->>'Temp'=ANY($1::text[]) AND t.source_root_id=w.root_id AND t.relative_path=w.relative_path
		 AND t.source_status='present' AND t.source_size=(w.pending->>'OldSize')::bigint
		 AND (extract(epoch FROM t.source_modified_at)*1000000)::bigint=(w.pending->>'OldNS')::bigint/1000
		 ORDER BY t.id FOR UPDATE OF w,t) locked`, names).Scan(&count)
		if err != nil {
			return err
		}
		if count != len(names) {
			return ErrBusy
		}
	}
	var files []replacement
	for _, file := range prepared {
		item := file.item
		if item.Reason != "" {
			continue
		}
		if allowed[item.RootID] != item.base {
			item.Reason = "root_not_authorized"
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := file.replace(); err != nil {
			item.warn("发布标签失败", err)
			item.Reason = "write_failed"
			if file.started {
				return err
			}
			switch {
			case errors.Is(err, errHardLinked):
				item.Reason = "hard_linked"
			case errors.Is(err, errSourceChanged), errors.Is(err, fs.ErrNotExist):
				item.Reason = "source_changed"
			}
			continue
		}
		files = append(files, file.replacement())
	}
	if err = syncPublished(prepared); err != nil {
		return err
	}
	for _, item := range items {
		result.Files = append(result.Files, item.File)
	}
	result.Summary = tally(result.Files)
	err = rebase(ctx, tx, files)
	if err == nil && request.Checkpoint != nil {
		err = request.Checkpoint(ctx, tx, *result)
	}
	if err == nil {
		err = tx.Commit()
	} else {
		tx.Rollback()
	}
	if err != nil && len(files) > 0 {
		recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		err = errors.Join(err, service.cleanupPending(recoveryCtx))
	}
	return err
}

func syncPublished(files []*preparedFile) error {
	synced := map[string]bool{}
	for _, file := range files {
		if !file.published {
			continue
		}
		directory := filepath.Dir(file.item.RelativePath)
		key := filepath.Join(file.item.base, directory)
		if synced[key] {
			continue
		}
		if file.opened != nil {
			if err := file.opened.dir.Sync(); err != nil {
				return err
			}
		} else {
			dir, err := library.OpenMusicDirectory(file.item.base, directory)
			if err != nil {
				return err
			}
			if err = errors.Join(dir.Sync(), dir.Close()); err != nil {
				return err
			}
		}
		synced[key] = true
	}
	return nil
}

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func abandon(ctx context.Context, db executor, names []string) error {
	if len(names) == 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, `UPDATE tag_writeback_files SET state=CASE WHEN written_observation IS NULL THEN 'failed' ELSE 'done' END,
	 pending=NULL,updated_at=now() WHERE state='writing' AND pending->>'Temp'=ANY($1::text[])`, names)
	return err
}

func (service *Service) discardCovers(ctx context.Context, files []*preparedFile) error {
	var keys []string
	for _, file := range files {
		if file.pending.Restore && file.published && (file.cover != "" || file.original.Front.Digest != "" || file.original.Wave != "") {
			keys = append(keys, file.cover, file.original.Front.Digest, file.original.Wave)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	rows, err := service.db.QueryContext(ctx, `SELECT DISTINCT key FROM unnest($1::text[]) key WHERE key<>'' AND NOT EXISTS
	 (SELECT FROM tag_writeback_files f WHERE f.original_cover=key OR nullif(f.original_tags->>'Wave','')=key OR nullif(f.original_tags#>>'{Front,Digest}','')=key)`, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	root, err := os.OpenRoot(service.dataDirectory)
	if err != nil {
		return err
	}
	defer root.Close()
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return err
		}
		if !slices.Contains(keys, key) || len(key) != 64 || !fs.ValidPath(key) {
			return fs.ErrInvalid
		}
		if err = root.Remove(library.WritebackCovers + "/" + key); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return rows.Err()
}
