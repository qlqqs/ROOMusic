package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// TrackEntryRemover 在目录事务中更新播放队列，返回提交后发布到播放区的函数。
type TrackEntryRemover interface {
	RemoveTrackEntries(context.Context, *sql.Tx, []string) (publish func(), err error)
}

func (service *Service) SetTrackEntryRemover(remover TrackEntryRemover) {
	service.queueEntries = remover
}

// RemoveRoot 在同一事务中清理已停用目录的曲库数据、写入收据并移除登记。
func (service *Service) RemoveRoot(ctx context.Context, operation RootOperation, id string, expectedRevision int64) (RootOperationResult, error) {
	if !uuid.Valid(id) {
		return RootOperationResult{}, &RootOperationError{Code: "invalid_id", Message: i18n.T("目录标识无效。", "The music folder ID is invalid.")}
	}
	if expectedRevision < 1 {
		return RootOperationResult{}, &RootOperationError{Code: "invalid_input", Message: i18n.T("目录版本无效。", "The music folder revision is invalid.")}
	}
	id = strings.ToLower(id)
	key := strings.TrimSpace(operation.IdempotencyKey)
	fp := operationFingerprint(map[string]any{"root_id": id, "expected_revision": expectedRevision})
	tx, replay, err := service.beginRootOperation(ctx, operation.ActorID, apicontract.LibraryRootOperationRemove, key, fp)
	if err != nil || tx == nil {
		return replay, err
	}
	defer tx.Rollback()
	locked, err := TryLockScanCoordination(ctx, tx)
	if err != nil {
		return RootOperationResult{}, &RootOperationError{Code: "database_unavailable", Message: i18n.T("服务暂时不可用。", "The service is temporarily unavailable."), Err: err}
	}
	if !locked {
		return RootOperationResult{}, rootScanRunningError()
	}
	var path, status string
	var rev int64
	err = tx.QueryRowContext(ctx, "SELECT path,status,revision FROM library_roots WHERE id=$1::uuid FOR UPDATE", id).Scan(&path, &status, &rev)
	if err == sql.ErrNoRows {
		return RootOperationResult{}, &RootOperationError{Code: "not_found", Message: i18n.T("目录不存在。", "Music folder not found.")}
	}
	if err != nil {
		return RootOperationResult{}, &RootOperationError{Code: "database_unavailable", Message: i18n.T("服务暂时不可用。", "The service is temporarily unavailable."), Err: err}
	}
	if rev != expectedRevision || status != apicontract.LibraryRootDisabled {
		return RootOperationResult{}, &RootOperationError{Code: "revision_conflict", Message: i18n.T("目录版本或状态已变化。", "The music folder revision or status has changed.")}
	}
	var publish func()
	removed, err := ingest.RemoveRootCatalog(ctx, tx, id, func(trackIDs []string) error {
		if len(trackIDs) == 0 {
			return nil
		}
		if service.queueEntries == nil {
			return errors.New("移除目录所需的播放队列服务未装配")
		}
		var err error
		publish, err = service.queueEntries.RemoveTrackEntries(ctx, tx, trackIDs)
		return err
	})
	if err != nil {
		return RootOperationResult{}, &RootOperationError{Code: "operation_failed", Message: i18n.T("无法移除目录。", "Couldn't remove the music folder."), Err: err, RecordFailure: true}
	}
	path = filepathBase(path)
	body, _ := json.Marshal(map[string]any{"id": id, "path": path, "status": "removed", "revision": rev})
	before, _ := json.Marshal(map[string]any{"root_id": id, "path": path, "status": status, "revision": rev, "track_count": removed.TrackCount, "release_count": removed.ReleaseCount})
	_, err = tx.ExecContext(ctx, `INSERT INTO library_root_operations
		(id,root_id,actor_id,operation_type,status,idempotency_key,fingerprint,expected_revision,result_revision,before_state,response,request_id)
		VALUES($1,$2,$3,$4,'succeeded',$5,$6,$7,$7,$8,$9,$10)`, uuid.New(), id, operation.ActorID, apicontract.LibraryRootOperationRemove, key, fp, rev, string(before), string(body), operation.RequestID)
	if err != nil {
		return RootOperationResult{}, rootOperationPersistenceError(err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM library_roots WHERE id=$1", id); err != nil {
		return RootOperationResult{}, &RootOperationError{Code: "operation_failed", Message: i18n.T("无法移除目录。", "Couldn't remove the music folder."), Err: err, RecordFailure: true}
	}
	if err := tx.Commit(); err != nil {
		return RootOperationResult{}, &RootOperationError{Code: "database_unavailable", Message: i18n.T("服务暂时不可用。", "The service is temporarily unavailable."), Err: err}
	}
	if publish != nil {
		publish()
	}
	store := artwork.NewStore(service.dataDirectory)
	for _, storageKey := range removed.ArtworkKeys {
		if err := store.Discard(service.scanContext, service.database, storageKey); err != nil {
			service.logger.WarnContext(ctx, "移除目录后清理受管封面失败", "root_id", id, "request_id", operation.RequestID, "error", err)
		}
	}
	wakeWatch(service.watch.refresh)
	return RootOperationResult{Response: body}, nil
}
