package upload

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"golang.org/x/sys/unix"
)

type Service struct {
	db        *sql.DB
	library   *library.Service
	scanRetry chan struct{}
}

func New(db *sql.DB, lib *library.Service) *Service {
	return &Service{db: db, library: lib, scanRetry: make(chan struct{}, 1)}
}

func (s *Service) Targets(ctx context.Context) ([]Target, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,path FROM library_roots WHERE status='active' ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Target{}
	for rows.Next() {
		var target Target
		if err := rows.Scan(&target.RootID, &target.Path); err != nil {
			return nil, err
		}
		target.Name = filepath.Base(target.Path)
		target.Writable, target.AvailableBytes, _ = probeTarget(target.Path)
		items = append(items, target)
	}
	return items, rows.Err()
}

func probeTarget(base string) (writable bool, available int64, spaceKnown bool) {
	dir, err := openDir(base, "", false)
	if err != nil {
		return false, 0, false
	}
	defer dir.Close()
	var stat unix.Statfs_t
	if unix.Fstatfs(int(dir.Fd()), &stat) == nil {
		available = int64(stat.Bavail) * int64(stat.Bsize)
		spaceKnown = true
	}
	name := ".roomusic-probe-" + uuid.New()
	probe, err := fileAt(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err == nil {
		closeErr := probe.Close()
		removeErr := unix.Unlinkat(int(dir.Fd()), name, 0)
		writable = closeErr == nil && removeErr == nil
	}
	return writable, available, spaceKnown
}

// 锁住登记行至写入事务结束，使停用、移除和改址与发布有确定顺序。
func activeRoot(ctx context.Context, tx *sql.Tx, id *string) (string, error) {
	if id == nil {
		return "", errDisabled
	}
	var base string
	err := tx.QueryRowContext(ctx, "SELECT path FROM library_roots WHERE id=$1 AND status='active' FOR SHARE", *id).Scan(&base)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errDisabled
	}
	return base, err
}

// 清单内同时防止重复文件，以及把某个文件用作另一个文件的父目录。
func manifest(base string, input Manifest) ([]Folder, int64, error) {
	var folders []Folder
	names := map[string]bool{}
	paths := map[string]bool{}
	var total int64
	for _, group := range input.Folders {
		name := ""
		if group.Name != nil {
			name = *group.Name
			if !validRelative(name) || strings.Contains(name, "/") {
				return nil, 0, errInvalid
			}
		}
		if names[name] || len(group.Files) == 0 {
			return nil, 0, errInvalid
		}
		names[name] = true
		folder := Folder{ID: uuid.New(), Name: group.Name, Status: "pending"}
		for _, file := range group.Files {
			audio, allowed := library.UploadFileType(file.RelativePath)
			first, _, nested := strings.Cut(file.RelativePath, "/")
			if nested != (group.Name != nil) || (nested && first != name) {
				return nil, 0, errInvalid
			}
			if !allowed || !validRelative(file.RelativePath) || paths[file.RelativePath] || file.Size < 0 || file.Size > math.MaxInt64-total {
				return nil, 0, errInvalid
			}
			if err := checkTarget(base, file.RelativePath); err != nil {
				return nil, 0, diskError(err)
			}
			paths[file.RelativePath] = true
			folder.Files = append(folder.Files, File{ID: uuid.New(), RelativePath: file.RelativePath, Size: file.Size, State: "pending"})
			if audio {
				folder.TrackCount++
			}
			folder.TotalBytes += file.Size
			total += file.Size
		}
		folders = append(folders, folder)
	}
	for name := range paths {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if paths[dir] {
				return nil, 0, errInvalid
			}
		}
	}
	if len(folders) == 0 {
		return nil, 0, errInvalid
	}
	return folders, total, nil
}

func (s *Service) Create(ctx context.Context, actor string, source *TokenRef, input Manifest) (Batch, error) {
	if !uuid.Valid(input.RootID) {
		return Batch{}, errInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback()
	rootID := strings.ToLower(input.RootID)
	base, err := activeRoot(ctx, tx, &rootID)
	if err != nil {
		return Batch{}, err
	}
	writable, available, known := probeTarget(base)
	if !writable {
		return Batch{}, errUnavailable
	}
	folders, total, err := manifest(base, input)
	if err != nil {
		return Batch{}, err
	}
	if known && available < total {
		return Batch{}, errSpace
	}
	name := filepath.Base(base)
	batch := Batch{BatchInfo: BatchInfo{ID: uuid.New(), Status: "uploading", RootID: &rootID, RootName: &name}, Folders: folders}
	var tokenID *string
	if source != nil {
		tokenID, batch.TokenName = &source.ID, &source.Name
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO upload_batches(id,created_by,root_id,root_path,token_id,token_name)
        VALUES($1,$2,$3,$4,$5,$6) RETURNING created_at,updated_at`, batch.ID, actor, rootID, base, tokenID, batch.TokenName).Scan(&batch.CreatedAt, &batch.UpdatedAt)
	if err != nil {
		return Batch{}, err
	}
	for pos, folder := range folders {
		_, err = tx.ExecContext(ctx, "INSERT INTO upload_folders(id,batch_id,name,position,track_count,total_bytes) VALUES($1,$2,$3,$4,$5,$6)", folder.ID, batch.ID, folder.Name, pos, folder.TrackCount, folder.TotalBytes)
		if err != nil {
			return Batch{}, err
		}
		for _, file := range folder.Files {
			audio, _ := library.UploadFileType(file.RelativePath)
			_, err = tx.ExecContext(ctx, "INSERT INTO upload_files(id,folder_id,relative_path,size,is_audio) VALUES($1,$2,$3,$4,$5)", file.ID, folder.ID, file.RelativePath, file.Size, audio)
			if err != nil {
				return Batch{}, err
			}
		}
	}
	return batch, tx.Commit()
}
