package library

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

// 登记根默认遍历整树；局部覆盖由目标选择或签名比对显式设置。
type rootScanScope uint8

const (
	scanWholeTree rootScanScope = iota
	scanChangedDirectories
	scanUnchangedRoot
	scanSpecifiedDirectories
)

func (scope rootScanScope) wholeRequest() bool { return scope != scanSpecifiedDirectories }

func (root registeredRoot) hasReconciliationScope() bool {
	switch root.scope {
	case scanUnchangedRoot:
		return false
	case scanSpecifiedDirectories:
		return len(root.directories) > 0 || root.published != nil
	default:
		return true
	}
}

// nil 范围表示全库；根条目的 nil directories 表示该根整树。
// revision 绑定发起事件时的登记记录，改址后的根不接收旧事件。
type scanTarget struct {
	removedTrees []string
	revision     int64
	directories  []string
	published    *publishedUpload
}

type scanTargets map[string]scanTarget
type prepareScan func(context.Context, *sql.Tx) (scanTargets, error)

func albumDirectory(dir string) string {
	if ingest.IsDiscDirectory(filepath.Base(dir)) {
		return ingest.DirectoryOf(dir)
	}
	return dir
}

// 文件夹封面和多碟的更动都要重扫所属专辑目录。
func dependentAlbumDirectory(dir string) string {
	if artworkSubdirectories[strings.ToLower(filepath.Base(dir))] {
		return ingest.DirectoryOf(dir)
	}
	return albumDirectory(dir)
}

// 局部遍历从登记根逐段校验，避免队列中的旧目录在执行前被换成链接。
func (root registeredRoot) directoryExists(dir string) (bool, error) {
	if dir == "" {
		return true, nil
	}
	if !filepath.IsLocal(dir) || filepath.Clean(dir) != dir {
		return false, fs.ErrInvalid
	}
	excluded := firstExcludedPath(root.filter.exclusions, dir)
	var current string
	for _, name := range strings.Split(dir, "/") {
		current = filepath.Join(current, name)
		if filepath.ToSlash(current) == excluded {
			return false, nil
		}
		info, err := os.Lstat(filepath.Join(root.Path, current))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() {
			return false, nil
		}
	}
	return true, nil
}

// 登记根以下的目录读不了时只保住它自己，与整根遍历一致；登记根本身读不了才让本根失败。
func unreadableSubdirectory(dir string, err error) bool {
	return dir != "" && err != nil && !errors.Is(err, fs.ErrInvalid)
}

func (root registeredRoot) walk(ctx context.Context, db scanExecutor, listing directoryInventory, visit fs.WalkDirFunc) error {
	enter := func(dir string, entry fs.DirEntry) error {
		var baselines map[string]writebackBaseline
		if root.writebacks != nil && listing != nil && !entry.IsDir() && isScanCandidate(entry.Name()) {
			loaded, err := root.writebacks.load(ctx, db, dir)
			if err != nil {
				return err
			}
			baselines = loaded.files
		}
		listing.entry(dir, entry, root.filter, baselines)
		return nil
	}
	if root.scope == scanWholeTree {
		// open 是当前路径上还在列举的目录。遍历离开一个目录后不再回来，随即定稿它的摘要。
		var open []string
		leaveUntil := func(depth int) {
			for ; len(open) > depth; open = open[:len(open)-1] {
				listing.leave(open[len(open)-1])
			}
		}
		defer func() { leaveUntil(0) }()
		return filepath.WalkDir(root.Path, func(path string, entry fs.DirEntry, walkErr error) error {
			if listing == nil || walkErr != nil {
				return visit(path, entry, walkErr)
			}
			dir := safeRelativePath(root.Path, path)
			if dir != "" {
				parent := ingest.DirectoryOf(dir)
				leaveUntil(slices.Index(open, parent) + 1)
				if err := enter(parent, entry); err != nil {
					return err
				}
			}
			err := visit(path, entry, walkErr)
			if err == nil && entry.IsDir() {
				listing.enter(dir)
				open = append(open, dir)
			}
			return err
		})
	}
	if root.published != nil {
		for _, name := range root.published.loose {
			full := filepath.Join(root.Path, name)
			info, err := os.Lstat(full)
			if errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir()) {
				continue
			}
			if err != nil {
				return err
			}
			if err := visit(full, fs.FileInfoToDirEntry(info), nil); err != nil {
				return err
			}
		}
	}
	for _, dir := range root.directories {
		base := filepath.Join(root.Path, dir)
		exists, err := root.directoryExists(dir)
		if err == nil && !exists {
			continue
		}
		var entries []fs.DirEntry
		if err == nil {
			entries, err = os.ReadDir(base)
		}
		if errors.Is(err, fs.ErrNotExist) && dir != "" {
			continue
		}
		if unreadableSubdirectory(dir, err) {
			// 上级目录没有权限时连目录项也取不到，回调按目录处理。
			if err := visit(base, nil, err); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		listing.enter(dir)
		for _, entry := range entries {
			if err := enter(dir, entry); err != nil {
				return err
			}
			if entry.IsDir() {
				continue
			}
			if err := visit(filepath.Join(base, entry.Name()), entry, nil); err != nil {
				return err
			}
		}
		listing.leave(dir)
	}
	return nil
}

// sourceDirectories 返回本根已入库来源所在的全部目录：物理音频、CUE 父音频和 CUE 文件。
func (root registeredRoot) sourceDirectories(ctx context.Context, db scanExecutor) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT scan_path_directory(audio_path) FROM scan_track_paths WHERE root_id=$1::uuid
		UNION SELECT scan_path_directory(sheet_path) FROM scan_track_paths WHERE root_id=$1::uuid AND sheet_path IS NOT NULL`, root.ID)
	if err != nil {
		return nil, err
	}
	return readScanDirectories(rows)
}

// withinTree 判断 dir 是 trees 中的某个目录或在它之下。登记根自身不算一棵被删的子树。
func withinTree(dir string, trees map[string]bool) bool {
	for ; dir != ""; dir = ingest.DirectoryOf(dir) {
		if trees[dir] {
			return true
		}
	}
	return false
}

// CUE 所在目录和其引用的父音频目录共用一次规划。按数据库中已有的引用展开，
// 新 sheet 引用的音频仍交给现有解析器读取。
func (root registeredRoot) expandDirectories(ctx context.Context, db scanExecutor, target scanTarget) ([]string, error) {
	// 不可用时交给正式遍历记录 root_unavailable，不展开链接指向的目录。
	if !registeredRootAvailable(root.Path) {
		return slices.Clone(target.directories), nil
	}
	dirs := map[string]bool{}
	queue := slices.Clone(target.directories)
	if len(target.removedTrees) > 0 {
		sources, err := root.sourceDirectories(ctx, db)
		if err != nil {
			return nil, err
		}
		removed := make(map[string]bool, len(target.removedTrees))
		for _, dir := range target.removedTrees {
			removed[dir] = true
		}
		for _, dir := range sources {
			if withinTree(dir, removed) {
				queue = append(queue, dir)
			}
		}
	}
	for len(queue) > 0 {
		batch := []string{}
		for _, dir := range queue {
			if !dirs[dir] {
				dirs[dir] = true
				batch = append(batch, dir)
			}
		}
		if len(batch) == 0 {
			break
		}
		queue = nil
		for _, dir := range batch {
			parent := albumDirectory(dir)
			if parent != dir {
				queue = append(queue, parent)
				continue
			}
			exists, err := root.directoryExists(parent)
			if err == nil && !exists {
				continue
			}
			var entries []fs.DirEntry
			if err == nil {
				entries, err = os.ReadDir(filepath.Join(root.Path, parent))
			}
			// 读不了的目录仍在范围内，由正式遍历记录诊断并保住。
			if errors.Is(err, fs.ErrNotExist) || unreadableSubdirectory(parent, err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				child := filepath.Join(parent, entry.Name())
				if entry.IsDir() && ingest.IsDiscDirectory(entry.Name()) && !root.filter.skipDir(child, entry.Name()) {
					queue = append(queue, child)
				}
			}
		}
		rows, err := db.QueryContext(ctx, `WITH dirs AS (SELECT unnest($2::text[]) AS directory),
			refs AS NOT MATERIALIZED (
				SELECT scan_path_directory(sheet_path) AS sheet,
					scan_path_directory(audio_path) AS parent
				FROM scan_track_paths WHERE root_id=$1::uuid AND sheet_path IS NOT NULL
			)
			SELECT sheet FROM dirs JOIN refs ON scan_same_directory(parent,dirs.directory)
			UNION SELECT parent FROM dirs JOIN refs ON scan_same_directory(sheet,dirs.directory) UNION SELECT unnest(`+ingest.GroupingScanDirectoriesSQL("g.directories")+`) FROM local_model_groupings g
			WHERE g.root_id=$1 AND `+ingest.GroupingScanDirectoriesSQL("g.directories")+` && $2::text[]`, root.ID, batch)
		if err != nil {
			return nil, err
		}
		dependencies, err := readScanDirectories(rows)
		if err != nil {
			return nil, err
		}
		queue = append(queue, dependencies...)
	}
	result := slices.AppendSeq(make([]string, 0, len(dirs)), maps.Keys(dirs))
	slices.Sort(result)
	return result, nil
}

func readScanDirectories(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var result []string
	for rows.Next() {
		var dir string
		if err := rows.Scan(&dir); err != nil {
			return nil, err
		}
		result = append(result, dir)
	}
	return result, rows.Err()
}

func scopedRoots(ctx context.Context, db scanExecutor, roots []registeredRoot, targets scanTargets) ([]registeredRoot, error) {
	if targets == nil {
		return roots, nil
	}
	selected := []registeredRoot{}
	for _, root := range roots {
		target, ok := targets[root.ID]
		if !ok {
			continue
		}
		if root.revision != target.revision {
			return nil, errors.New("扫描目录配置已变更")
		}
		if target.published != nil {
			dirs, err := target.published.directories(ctx, root)
			if err != nil {
				return nil, err
			}
			root.scope = scanSpecifiedDirectories
			root.directories = dirs
		} else if target.directories != nil {
			dirs, err := root.expandDirectories(ctx, db, target)
			if err != nil {
				return nil, err
			}
			root.scope = scanSpecifiedDirectories
			root.directories = dirs
		}
		root.published = target.published
		selected = append(selected, root)
	}
	if len(selected) != len(targets) {
		return nil, errors.New("扫描目录已停用")
	}
	return selected, nil
}
