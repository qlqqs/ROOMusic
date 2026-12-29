package artwork

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	sweepInterval = 7 * 24 * time.Hour
	// sweepMarker 的修改时间是上次清扫完成的时间，重启不会提前触发下一次。
	sweepMarker = ".swept"
	// 生成到一半的临时文件只存在几毫秒，过了这么久还在的是崩溃留下的。
	staleTempAge = time.Hour
)

// RunThumbnailSweep 随应用生命周期每天检查一次，距上次清扫满一周时清扫缩略图缓存。
func (s *Store) RunThumbnailSweep(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		removed, err := s.SweepThumbnails(ctx, time.Now())
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			logger.WarnContext(ctx, "封面缩略图清扫失败", "event", "catalog.thumbnails.sweep_failed", "module", "catalog", "removed", removed, "error", err)
		case removed > 0:
			logger.InfoContext(ctx, "封面缩略图已清扫", "event", "catalog.thumbnails.swept", "module", "catalog", "removed", removed)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// SweepThumbnails 删除原图已不存在的缩略图、崩溃留下的临时文件和分目录之前的平铺文件，返回删除的文件数。
// 只看文件系统，不查数据库；距上次完成不满一周时直接返回，ctx 结束时停在当前文件，下次重新清扫。
func (s *Store) SweepThumbnails(ctx context.Context, now time.Time) (int, error) {
	marker := filepath.Join(s.thumbnails, sweepMarker)
	if info, err := os.Stat(marker); err == nil && now.Sub(info.ModTime()) < sweepInterval {
		return 0, nil
	}
	removed := 0
	remove := func(path string) error {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		removed++
		return nil
	}
	err := eachEntry(ctx, s.thumbnails, func(entry fs.DirEntry) error {
		path := filepath.Join(s.thumbnails, entry.Name())
		if !entry.IsDir() {
			if entry.Name() == sweepMarker {
				return nil
			}
			return remove(path)
		}
		return eachEntry(ctx, path, func(file fs.DirEntry) error {
			orphan, err := s.orphanThumbnail(file, now)
			if err != nil || !orphan {
				return err
			}
			return remove(filepath.Join(path, file.Name()))
		})
	})
	if errors.Is(err, fs.ErrNotExist) {
		return removed, nil
	}
	if err != nil {
		return removed, err
	}
	if err := os.WriteFile(marker, nil, 0o640); err != nil {
		return removed, err
	}
	return removed, os.Chtimes(marker, now, now)
}

func (s *Store) orphanThumbnail(file fs.DirEntry, now time.Time) (bool, error) {
	if strings.HasPrefix(file.Name(), thumbnailTempPrefix) {
		info, err := file.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil && now.Sub(info.ModTime()) >= staleTempAge, err
	}
	// 文件名是“<键>-<档位>.<扩展名>”，键里也可能有连字符，从最后一个断开。
	key := file.Name()
	if index := strings.LastIndexByte(key, '-'); index >= 0 {
		key = key[:index]
	}
	_, err := os.Lstat(filepath.Join(s.directory, key))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

// eachEntry 分批读目录：平铺的旧缓存可能有上百万个文件，不一次读进内存。
func eachEntry(ctx context.Context, directory string, visit func(fs.DirEntry) error) error {
	handle, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer handle.Close()
	for {
		entries, err := handle.ReadDir(1024)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := visit(entry); err != nil {
				return err
			}
		}
	}
}
