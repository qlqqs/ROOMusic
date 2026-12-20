package upload

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding"
	"errors"
	"io/fs"
	"path"
	"sync"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"golang.org/x/sys/unix"
)

const staging = ".roomusic-staging"

type storedFile struct {
	File
	folder    string
	hashState []byte
	digest    []byte
}

type batchLocation struct {
	status string
	rootID *string
	path   string
}

func lockBatch(ctx context.Context, tx *sql.Tx, batch string) (batchLocation, error) {
	var loc batchLocation
	err := tx.QueryRowContext(ctx, "SELECT status,root_id,root_path FROM upload_batches WHERE id=$1 FOR UPDATE", batch).Scan(&loc.status, &loc.rootID, &loc.path)
	return loc, missing(err)
}

func (loc batchLocation) requireActive(ctx context.Context, tx *sql.Tx) error {
	base, err := activeRoot(ctx, tx, loc.rootID)
	if err == nil && base != loc.path {
		return errDisabled
	}
	return err
}

func loadFile(ctx context.Context, tx *sql.Tx, batch, id string) (storedFile, error) {
	var f storedFile
	err := tx.QueryRowContext(ctx, `SELECT f.id,f.folder_id,f.relative_path,f.size,f.received,f.state,f.hash_state,f.sha256
		FROM upload_files f JOIN upload_folders d ON d.id=f.folder_id WHERE d.batch_id=$1 AND f.id=$2`, batch, id).Scan(&f.ID, &f.folder, &f.RelativePath, &f.Size, &f.Received, &f.State, &f.hashState, &f.digest)
	return f, missing(err)
}

// fileLocks 让同一文件的分块串行执行：写盘不在批次行锁内，靠它防止两个请求在同一偏移写入或截断。
type fileLocks struct {
	mu    sync.Mutex
	locks map[string]*fileLock
}

type fileLock struct {
	sync.Mutex
	users int
}

func (l *fileLocks) lock(id string) func() {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = map[string]*fileLock{}
	}
	lock := l.locks[id]
	if lock == nil {
		lock = &fileLock{}
		l.locks[id] = lock
	}
	lock.users++
	l.mu.Unlock()
	lock.Lock()
	return func() {
		lock.Unlock()
		l.mu.Lock()
		if lock.users--; lock.users == 0 {
			delete(l.locks, id)
		}
		l.mu.Unlock()
	}
}

// Put 接收一块数据。批次行锁只用于核对偏移与状态（预留）和提交结果；写盘、fsync、累计哈希与目标比对都在锁外进行。
func (s *Service) Put(ctx context.Context, batch, id string, offset int64, chunk []byte) (File, error) {
	if len(chunk) > MaxChunkSize {
		return File{}, errChunkSize
	}
	defer s.files.lock(id)()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return File{}, err
	}
	defer tx.Rollback()
	loc, err := lockBatch(ctx, tx, batch)
	if err != nil {
		return File{}, err
	}
	f, err := loadFile(ctx, tx, batch, id)
	if err != nil {
		return File{}, err
	}
	if err = loc.requireActive(ctx, tx); err != nil {
		return File{}, err
	}
	if f.Received != offset {
		return File{}, offsetConflict(f.Received)
	}
	if loc.status != "uploading" || (f.State != "pending" && f.State != "failed") {
		// 终块回执丢失时允许空块重试发布或扫描。
		if len(chunk) == 0 && f.Received == f.Size && f.State != "cancelled" {
			tx.Rollback()
			return s.completeFile(ctx, batch, f)
		}
		return File{}, errClosed
	}
	if int64(len(chunk)) > f.Size-offset || (len(chunk) == 0 && offset < f.Size) {
		return File{}, errInvalid
	}
	// 发布失败后的空块交回发布流程，它也能识别已完成 rename 的文件。
	if f.State == "failed" && f.Received == f.Size && len(f.digest) > 0 {
		f.State = "staged"
		return s.saveChunk(ctx, tx, batch, loc, f)
	}
	if err = tx.Rollback(); err != nil {
		return File{}, err
	}
	appendErr := appendChunk(loc.path, batch, &f, chunk)
	tx, err = s.db.BeginTx(ctx, nil)
	if err != nil {
		return File{}, err
	}
	defer tx.Rollback()
	current, err := lockBatch(ctx, tx, batch)
	if err != nil {
		return File{}, err
	}
	latest, err := loadFile(ctx, tx, batch, id)
	if err != nil {
		return File{}, err
	}
	if current.status != "uploading" || latest.State == "cancelled" {
		// 写盘期间批次被取消或中断：清掉可能在锁外重建的暂存。
		folder := f.folder
		if current.status != "uploading" {
			folder = ""
		}
		tx.Rollback()
		return File{}, errors.Join(errClosed, removeStaging(loc.path, batch, folder))
	}
	if latest.Received != offset || (latest.State != "pending" && latest.State != "failed") {
		return File{}, offsetConflict(latest.Received)
	}
	if err = current.requireActive(ctx, tx); err != nil {
		return File{}, err
	}
	if appendErr != nil {
		return File{}, s.commitFailure(ctx, tx, batch, f, appendErr)
	}
	return s.saveChunk(ctx, tx, batch, loc, f)
}

func offsetConflict(received int64) error {
	return &Error{Code: "offset_conflict", Message: i18n.T("请从已接收的位置继续上传。", "Resume the upload where it left off."), Offset: received}
}

// saveChunk 在持有批次行锁的事务里提交文件进度并收尾。
func (s *Service) saveChunk(ctx context.Context, tx *sql.Tx, batch string, loc batchLocation, f storedFile) (File, error) {
	_, err := tx.ExecContext(ctx, "UPDATE upload_files SET received=$2,hash_state=$3,sha256=$4,state=$5,error=NULL WHERE id=$1", f.ID, f.Received, f.hashState, f.digest, f.State)
	if err != nil {
		return File{}, err
	}
	if err = updateProgress(ctx, tx, batch, f.folder); err != nil {
		return File{}, err
	}
	if err = tx.Commit(); err != nil {
		return File{}, err
	}
	if f.State == "same" || f.State == "skipped" {
		if err = discardFile(loc.path, batch, f); err != nil {
			return File{}, err
		}
	}
	if f.State == "pending" {
		return f.File, nil
	}
	return s.completeFile(ctx, batch, f)
}

func appendChunk(base, batch string, f *storedFile, chunk []byte) error {
	if err := checkTarget(base, f.RelativePath); err != nil {
		return diskError(err)
	}
	stageDir := path.Join(staging, batch, f.folder)
	dir, err := openDir(base, stageDir, true)
	if errors.Is(err, fs.ErrNotExist) {
		// 另一个批次可能恰好删除了刚打开的空暂存目录。
		dir, err = openDir(base, stageDir, true)
	}
	if err != nil {
		return diskError(err)
	}
	defer dir.Close()
	flags := unix.O_WRONLY
	if f.Received == 0 {
		flags |= unix.O_CREAT
	}
	file, err := fileAt(dir, f.ID, flags)
	if err != nil {
		return diskError(err)
	}
	defer file.Close()
	var stat unix.Stat_t
	if err = unix.Fstat(int(file.Fd()), &stat); err != nil {
		return diskError(err)
	}
	if stat.Nlink != 1 {
		return errInvalid
	}
	info, err := file.Stat()
	if err != nil {
		return diskError(err)
	}
	if info.Size() < f.Received {
		return errUnavailable
	}
	if info.Size() > f.Received {
		if err = file.Truncate(f.Received); err != nil {
			return diskError(err)
		}
	}
	if f.Received == 0 {
		if err = file.Chmod(0644); err != nil {
			return diskError(err)
		}
	}
	sum := sha256.New()
	if len(f.hashState) > 0 {
		if err = sum.(encoding.BinaryUnmarshaler).UnmarshalBinary(f.hashState); err != nil {
			return err
		}
	}
	// 发布失败可用空块重试，此时最终摘要已落库。
	if len(f.digest) == 0 {
		if _, err = file.WriteAt(chunk, f.Received); err != nil {
			return diskError(err)
		}
		if err = file.Sync(); err != nil {
			return diskError(err)
		}
		sum.Write(chunk)
		f.Received += int64(len(chunk))
		if f.Received < f.Size {
			f.hashState, err = sum.(encoding.BinaryMarshaler).MarshalBinary()
			f.State = "pending"
			return err
		}
		f.hashState = nil
		f.digest = sum.Sum(nil)
	}
	f.State, err = destinationState(base, f.RelativePath, f.digest)
	return err
}

func destinationState(base, relative string, digest []byte) (string, error) {
	dir, err := openDir(base, path.Dir(relative), false)
	if errors.Is(err, fs.ErrNotExist) {
		return "staged", nil
	}
	if err != nil {
		return "", diskError(err)
	}
	defer dir.Close()
	other, err := digestAt(dir, path.Base(relative))
	if errors.Is(err, fs.ErrNotExist) {
		return "staged", nil
	}
	if err != nil {
		return "", diskError(err)
	}
	if bytes.Equal(other, digest) {
		return "same", nil
	}
	return "skipped", nil
}

func updateProgress(ctx context.Context, tx *sql.Tx, batch, folder string) error {
	_, err := tx.ExecContext(ctx, `UPDATE upload_folders SET status=CASE WHEN EXISTS(SELECT FROM upload_files WHERE folder_id=$1 AND state='failed')
		THEN 'failed' ELSE 'uploading' END WHERE id=$1`, folder)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE upload_batches SET updated_at=clock_timestamp() WHERE id=$1", batch)
	return err
}

func (s *Service) commitFailure(ctx context.Context, tx *sql.Tx, batch string, f storedFile, cause error) error {
	var known *Error
	if !errors.As(cause, &known) {
		return cause
	}
	_, err := tx.ExecContext(ctx, "UPDATE upload_files SET state='failed',error=$2 WHERE id=$1", f.ID, known.Code)
	if err != nil {
		return err
	}
	if err = updateProgress(ctx, tx, batch, f.folder); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return cause
}

func discardFile(base, batch string, f storedFile) error {
	dir, err := openDir(base, path.Join(staging, batch, f.folder), false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return diskError(err)
	}
	defer dir.Close()
	err = unix.Unlinkat(int(dir.Fd()), f.ID, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return diskError(err)
}
