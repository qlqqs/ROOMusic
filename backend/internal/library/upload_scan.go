package library

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// UploadFileType 使用扫描器的扩展名表，区分音频与可随附上传的文件。
func UploadFileType(name string) (audio, allowed bool) {
	ext := strings.ToLower(path.Ext(name))
	audio = isSupportedAudioExtension(ext) || isAudioCandidateExtension(ext)
	return audio, audio || isAttachmentExtension(ext) || ext == ".lrc" || ext == ".cue" || ext == ".log"
}

type publishedUpload struct {
	folders  []string
	loose    []string
	sizes    map[string]int64
	finished time.Time
}

// 本批次已同步并原子发布的文件可以立即解析；发布后又被写过的文件仍等待稳定。
func (published *publishedUpload) matches(relative string, info fs.FileInfo) bool {
	if published == nil {
		return false
	}
	size, ok := published.sizes[relative]
	return ok && info.Size() == size && !info.ModTime().After(published.finished)
}

// 文件夹组展开成扫描器的直属目录列表；零散文件不参与目录缺失对账。
func (p *publishedUpload) directories(ctx context.Context, root registeredRoot) ([]string, error) {
	dirs := []string{}
	if !registeredRootAvailable(root.Path) {
		return dirs, nil
	}
	for _, folder := range p.folders {
		err := filepath.WalkDir(filepath.Join(root.Path, folder), func(full string, entry fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.IsDir() {
				relative := safeRelativePath(root.Path, full)
				if root.filter.skipDir(relative, entry.Name()) {
					return fs.SkipDir
				}
				dirs = append(dirs, relative)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return dirs, nil
}

// ScanUploadBatch 把范围与新扫描在同一事务登记；协调器忙时由上传服务稍后重试。
func (service *Service) ScanUploadBatch(ctx context.Context, batch string) (deferred bool, err error) {
	const record = "UPDATE upload_batches SET scan_id=$2 WHERE id=$1 AND scan_id IS NULL"
	opts := StartOptions{Mode: ScanModeIncremental, prepare: func(ctx context.Context, tx *sql.Tx) (scanTargets, error) {
		var root string
		var revision int64
		published := publishedUpload{sizes: map[string]int64{}}
		err := tx.QueryRowContext(ctx, `SELECT r.id,r.revision,b.finished_at FROM upload_batches b JOIN library_roots r ON r.id=b.root_id AND r.path=b.root_path
			WHERE b.id=$1 AND b.status<>'uploading' AND b.scan_id IS NULL AND r.status='active' FOR UPDATE OF b`, batch).Scan(&root, &revision, &published.finished)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT d.name,f.relative_path,f.size FROM upload_files f
			JOIN upload_folders d ON d.id=f.folder_id WHERE d.batch_id=$1 AND f.state='published' ORDER BY f.relative_path`, batch)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		dirs := map[string]bool{}
		for rows.Next() {
			var folder *string
			var relative string
			var size int64
			if err := rows.Scan(&folder, &relative, &size); err != nil {
				return nil, err
			}
			if folder == nil {
				published.loose = append(published.loose, relative)
			} else {
				dirs[*folder] = true
			}
			published.sizes[relative] = size
		}
		if err := rows.Err(); err != nil || len(published.sizes) == 0 {
			return nil, err
		}
		published.folders = slices.Sorted(maps.Keys(dirs))
		return scanTargets{root: {revision: revision, published: &published}}, nil
	}, onCreate: func(tx *sql.Tx, scan string) error {
		_, err := tx.ExecContext(ctx, record, batch, scan)
		return err
	}}
	result, err := service.StartScan(ctx, opts)
	return err == nil && !result.Started && result.Scan.ID != "", err
}
