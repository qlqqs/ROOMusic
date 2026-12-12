package tagwriteback

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"golang.org/x/sys/unix"
)

const coordinationKey = `hashtextextended('roomusic/tag-writeback/'||current_schema(),0)`

func (service *Service) claim(ctx context.Context) (*Service, func(), error) {
	if service.pool == nil {
		return service, func() {}, nil
	}
	conn, err := service.pool.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	var locked bool
	var key int64
	err = conn.QueryRowContext(ctx, `SELECT key,pg_try_advisory_lock(key) FROM (SELECT `+coordinationKey+` AS key) k`).Scan(&key, &locked)
	if err != nil || !locked {
		if err != nil {
			conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		conn.Close()
		if err == nil {
			err = ErrBusy
		}
		return nil, nil, err
	}
	bound := *service
	bound.db, bound.pool = conn, nil
	return &bound, func() {
		release, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(release, `SELECT pg_advisory_unlock($1)`, key); err != nil {
			conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		conn.Close()
	}, nil
}

func (service *Service) Cleanup(ctx context.Context) error {
	var exists bool
	if err := service.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM tag_writeback_files WHERE state='writing')`).Scan(&exists); err != nil || !exists {
		return err
	}
	service, unlock, err := service.claim(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	rows, err := service.db.QueryContext(ctx, `SELECT w.root_id::text,r.path,w.relative_path,w.track_ids[1]::text,w.pending,w.original_tags,coalesce(w.original_cover,'')
	 FROM tag_writeback_files w JOIN library_roots r ON r.id=w.root_id WHERE w.state='writing'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var completed []*preparedFile
	var abandoned []string
	var files []replacement
	for rows.Next() {
		file := &preparedFile{item: &source{}}
		item := file.item
		var pendingData, original []byte
		if err := rows.Scan(&item.RootID, &item.base, &item.RelativePath, &item.TrackID, &pendingData, &original, &file.cover); err != nil {
			return err
		}
		if err := json.Unmarshal(pendingData, &file.pending); err != nil {
			return err
		}
		if err := json.Unmarshal(original, &file.original); err != nil {
			return err
		}
		if err := file.recoverFile(); err != nil {
			return err
		}
		if file.published {
			files = append(files, file.replacement())
			completed = append(completed, file)
		} else {
			abandoned = append(abandoned, file.pending.Temp)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := service.abandon(ctx, abandoned); err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}
	tx, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = guard(ctx, tx); err != nil {
		return err
	}
	if err = rebase(ctx, tx, files); err != nil {
		return err
	}
	recovered := map[string]map[string][]string{}
	for _, file := range completed {
		id := file.pending.RunID
		if id == "" {
			continue
		}
		if recovered[id] == nil {
			recovered[id] = map[string][]string{}
		}
		recovered[id][file.item.TrackID] = file.pending.ChangedFields
	}
	for id, tracks := range recovered {
		if _, err = tx.ExecContext(ctx, `UPDATE tag_writeback_runs SET recovered=recovered || $2::jsonb WHERE id=$1 AND state='running'`, id, tracks); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return service.discardCovers(ctx, completed)
}

func (file *preparedFile) recoverFile() error {
	item, job := file.item, file.pending
	suffix, ok := strings.CutPrefix(job.Temp, ".roomusic-tagwrite-")
	if !ok || !uuid.Valid(suffix) || !fs.ValidPath(item.RelativePath) {
		return fs.ErrInvalid
	}
	dir, err := library.OpenMusicDirectory(item.base, filepath.Dir(item.RelativePath))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = unix.Unlinkat(int(dir.Fd()), job.Temp, 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	current, err := regularAt(dir, filepath.Base(item.RelativePath), unix.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer current.Close()
	info, err := current.Stat()
	if err != nil {
		return err
	}
	file.published = job.matches(info)
	return nil
}
