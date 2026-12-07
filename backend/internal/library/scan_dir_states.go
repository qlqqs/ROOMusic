package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

const changedDirectoryPercent = 50

type directoryListing struct {
	fileHash, childHash hash.Hash
	files               int64
	unread              bool
}

type directoryInventory map[string]*directoryListing

func (dirs directoryInventory) enter(dir string) {
	if dirs != nil {
		dirs[dir] = &directoryListing{fileHash: sha256.New(), childHash: sha256.New()}
	}
}

// 两次遍历使用同一顺序（按名称排序）。类型、名称边界和数字分隔符都是签名的一部分。
func (dirs directoryInventory) entry(dir string, entry fs.DirEntry, filter scanFilter) {
	list := dirs[dir]
	if list == nil {
		return
	}
	name := entry.Name()
	if entry.IsDir() {
		if !filter.skipDir(filepath.Join(dir, name), name) {
			fmt.Fprintf(list.childHash, "d%s\x00", name)
		}
		return
	}
	if filter.skipFile(name) {
		return
	}
	candidate := isScanCandidate(name)
	if candidate {
		list.files++
	}
	if !entry.Type().IsRegular() {
		// 音频链接的目标可单独变化，仍由正式扫描校验；目录链接不遍历。
		if candidate {
			list.unread = true
		}
		return
	}
	info, err := entry.Info()
	if err != nil {
		list.unread = true
		return
	}
	fmt.Fprintf(list.fileHash, "f%s\x00%d,%d\x00", name, info.Size(), info.ModTime().UnixNano())
}

func (list *directoryListing) signature() string {
	if list == nil || list.unread {
		return ""
	}
	return fmt.Sprintf("%x:%x", list.childHash.Sum(nil), list.fileHash.Sum(nil))
}

type rootDirectoryScan struct {
	preview             directoryInventory
	listed              directoryInventory
	versions            string
	files               int64
	excluded, walkError bool
	cueParents          map[string]bool
}

func directoryVersions(root registeredRoot, options StartOptions) string {
	data, _ := json.Marshal([]any{parser.CacheVersions(options.fileIDKeys), options.fileIDKeys, unknownFormatCacheVersion,
		ingest.GroupingVersion, builtInIgnoredDirectories, slices.Sorted(maps.Keys(root.filter.exclusions))})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (root registeredRoot) wholeRequest() bool {
	return root.directories == nil || root.state != nil
}

func (root registeredRoot) emptyWalk(p *scanPipeline) bool {
	if root.state != nil && root.directories != nil {
		return root.state.files == 0 && !root.state.excluded && !root.state.walkError && p.seen == 0 && !p.walkErrorSeen && !p.excludedHit
	}
	return root.directories == nil && p.seen == 0 && !p.walkErrorSeen && !p.excludedHit
}

// 预遍历取整根的文件数。逐目录的工作量稍后在展开覆盖范围后计算。
func (root registeredRoot) prewalk(ctx context.Context, count *rootCount, f *scanFeedback) (bool, error) {
	complete := true
	var inventory directoryInventory
	if root.state != nil {
		inventory = root.state.preview
	}
	err := root.walk(inventory, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			complete = false
			if root.state != nil {
				root.state.walkError = true
			}
			if path == root.Path {
				return errors.New("root unavailable during counting")
			}
			return nil
		}
		if entry.IsDir() {
			dir := safeRelativePath(root.Path, path)
			if dir != "" && root.filter.skipDir(dir, entry.Name()) {
				if _, ok := root.filter.exclusions[dir]; ok && root.state != nil {
					root.state.excluded = true
				}
				return fs.SkipDir
			}
		} else if !root.filter.skipFile(entry.Name()) && isScanCandidate(path) {
			f.add(&count.files)
			f.add(&f.progress.FilesCounted)
			f.units++
			f.flush(ctx, false)
		}
		return nil
	})
	return complete, err
}

func prepareDirectoryTargets(ctx context.Context, db scanExecutor, scanID string, roots []registeredRoot, options StartOptions, f *scanFeedback) error {
	var total int64
	var coveredDirectories bool
	for i := range roots {
		root := &roots[i]
		if !f.counts[i].complete {
			root.state = nil
			continue
		}
		if root.state != nil {
			root.state.files = f.counts[i].files
			root.state.versions = directoryVersions(*root, options)
			if err := root.selectDirectories(ctx, db, scanID, options.Mode); err != nil {
				return err
			}
			if root.directories != nil {
				f.counts[i].files = 0
				for _, dir := range root.directories {
					if list := root.state.preview[dir]; list != nil {
						f.counts[i].files += list.files
					}
				}
			}
		} else {
			// 监听及上传有自己的扫描范围。先使这些目录的旧签名失效，以便失败或文件还原后重读。
			dirs := slices.Clone(root.directories)
			if root.published != nil && len(root.published.loose) > 0 {
				dirs = append(dirs, "")
			}
			// 新目录可能在下次扫描前消失，根行失效使下一轮核对没有签名行的旧来源。
			if _, err := db.ExecContext(ctx, `DELETE FROM library_directory_states s WHERE root_id=$1 AND (
				directory=ANY($2::text[]) OR (directory='' AND EXISTS (
					SELECT FROM unnest($2::text[]) d WHERE NOT EXISTS (
						SELECT FROM library_directory_states old WHERE old.root_id=$1 AND old.directory=d))))`, root.ID, dirs); err != nil {
				return err
			}
		}
		coveredDirectories = coveredDirectories || len(root.directories) > 0
		total += f.counts[i].files
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.setCoverage(roots)
	f.progress.FilesTotal = &total
	f.denominator = total
	if total == 0 {
		f.denominator = int64(len(roots))
	}
	if coveredDirectories {
		return f.rememberCoveredReleases(ctx, f.coverage)
	}
	return nil
}

func (root *registeredRoot) selectDirectories(ctx context.Context, db scanExecutor, scanID, mode string) error {
	state := root.state
	previous, reusable, err := root.previousSignatures(ctx, db)
	if err != nil {
		return err
	}
	full := !reusable || mode == ScanModeFull || state.walkError
	target := scanTarget{directories: []string{}}
	var childrenChanged bool
	for dir, list := range state.preview {
		signature := list.signature()
		if signature == "" || previous[dir] != signature {
			target.directories = append(target.directories, dir)
			// 单改文件时子目录摘要仍相同，可以省掉从曲库反查未留签名的消失目录。
			oldChildren, _, _ := strings.Cut(previous[dir], ":")
			childrenChanged = childrenChanged || oldChildren != fmt.Sprintf("%x", list.childHash.Sum(nil))
		}
	}
	for dir := range previous {
		if state.preview[dir] == nil {
			target.removedTrees = append(target.removedTrees, dir)
		}
	}
	full = full || state.aboveThreshold(target)
	if !full && childrenChanged {
		// 静默期或归组失效会删掉目录行。如果此后整棵子树消失，还须从已入库来源取回其目录。
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT regexp_replace(path,'(^|/)[^/]*$','') FROM curation_scan_files
			WHERE root_id=$1 EXCEPT SELECT unnest($2::text[])`, root.ID, slices.Collect(maps.Keys(state.preview)))
		if err != nil {
			return err
		}
		missing, err := readScanDirectories(rows)
		if err != nil {
			return err
		}
		for _, dir := range missing {
			if _, known := previous[dir]; !known {
				target.removedTrees = append(target.removedTrees, dir)
			}
		}
		full = state.aboveThreshold(target)
	}
	dirs := append(slices.Clone(target.directories), target.removedTrees...)
	if full {
		dirs = append(slices.Collect(maps.Keys(state.preview)), target.removedTrees...)
	}
	if len(dirs) == 0 && !full {
		root.directories = []string{}
		state.preview = nil
		return nil
	}
	// 先登记无有效签名的本轮占位。并发归组、合并等删除此行后，终态 UPDATE 无法重新发布旧结论。
	if err := reserveDirectoryStates(ctx, db, root.ID, scanID, state.versions, dirs); err != nil {
		return err
	}
	if full {
		return nil
	}
	target.directories = dirs
	for _, dir := range dirs {
		if artworkSubdirectories[strings.ToLower(filepath.Base(dir))] {
			target.directories = append(target.directories, ingest.DirectoryOf(dir))
		}
	}
	root.directories, err = root.expandDirectories(ctx, db, target)
	if err != nil {
		return err
	}
	// 展开补进的依赖目录只能更新原记录；已被并发写者失效的目录下轮重读。
	return root.reserveDependencies(ctx, db, scanID, root.directories)
}

func (root registeredRoot) previousSignatures(ctx context.Context, db scanExecutor) (map[string]string, bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT directory,coalesce(signature,''),versions_digest FROM library_directory_states WHERE root_id=$1`, root.ID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	previous := map[string]string{}
	matching := true
	hasSignature := false
	for rows.Next() {
		var dir, signature, versions string
		if err := rows.Scan(&dir, &signature, &versions); err != nil {
			return nil, false, err
		}
		previous[dir] = signature
		hasSignature = hasSignature || signature != ""
		matching = matching && versions == root.state.versions
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return previous, hasSignature && matching, nil
}

func (root registeredRoot) reserveDependencies(ctx context.Context, db scanExecutor, scanID string, dirs []string) error {
	_, err := db.ExecContext(ctx, `UPDATE library_directory_states SET signature=NULL,scan_run_id=$3 WHERE root_id=$1 AND directory=ANY($2::text[]) AND scan_run_id<>$3`, root.ID, dirs, scanID)
	return err
}

func (state *rootDirectoryScan) aboveThreshold(target scanTarget) bool {
	return 100*(len(target.directories)+len(target.removedTrees)) > changedDirectoryPercent*(len(state.preview)+len(target.removedTrees))
}

func reserveDirectoryStates(ctx context.Context, db scanExecutor, rootID, scanID, versions string, dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, `INSERT INTO library_directory_states(root_id,directory,signature,versions_digest,scan_run_id)
		SELECT DISTINCT $1::uuid,dir,NULL,$3::text,$4::uuid FROM unnest($2::text[]) dir
		ON CONFLICT(root_id,directory) DO UPDATE SET signature=NULL,versions_digest=excluded.versions_digest,scan_run_id=excluded.scan_run_id`, rootID, dirs, versions, scanID)
	return err
}

// 已入库的 CUE 关系在预遍历后展开。新增或改指向的 sheet 以本次解析结果补齐父目录。
func (root *registeredRoot) walkScan(ctx context.Context, db scanExecutor, scanID string, f *scanFeedback, visit fs.WalkDirFunc) error {
	if root.state == nil {
		return root.walk(nil, visit)
	}
	state := root.state
	defer func() { state.preview = nil }()
	if root.directories == nil {
		return root.walk(state.listed, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr == nil && entry.IsDir() {
				dir := safeRelativePath(root.Path, path)
				if state.preview[dir] == nil && !root.filter.skipDir(dir, entry.Name()) {
					// 整根的正式遍历可能见到预遍历之后才出现的目录。
					if err := reserveDirectoryStates(ctx, db, root.ID, scanID, state.versions, []string{dir}); err != nil {
						return err
					}
				}
			}
			return visit(path, entry, walkErr)
		})
	}
	state.cueParents = map[string]bool{}
	covered := map[string]bool{}
	batch := *root
	for len(batch.directories) > 0 {
		for _, dir := range batch.directories {
			covered[dir] = true
		}
		if err := batch.walk(state.listed, visit); err != nil {
			return err
		}
		var newParents []string
		for dir := range state.cueParents {
			if !covered[dir] {
				newParents = append(newParents, dir)
			}
		}
		clear(state.cueParents)
		if len(newParents) == 0 {
			break
		}
		dependencies, err := root.expandDirectories(ctx, db, scanTarget{directories: newParents})
		if err != nil {
			return err
		}
		batch.directories = slices.DeleteFunc(dependencies, func(dir string) bool { return covered[dir] })
		if err := root.reserveDependencies(ctx, db, scanID, batch.directories); err != nil {
			return err
		}
		root.directories = append(root.directories, batch.directories...)
		if err := f.extendCueCoverage(ctx, *root, batch.directories); err != nil {
			return err
		}
	}
	return nil
}

// 发布与缺失对账同事务，取消或多根中途失败都让下轮重新检查未完成的范围。
func (root registeredRoot) publishDirectories(ctx context.Context, tx *sql.Tx, scanID string) error {
	if root.state == nil || root.directories != nil && len(root.directories) == 0 {
		return nil
	}
	signatures := map[string]string{}
	for dir, list := range root.state.listed {
		if sum := list.signature(); sum != "" {
			signatures[dir] = sum
		}
	}
	if len(signatures) > 0 {
		raw, err := json.Marshal(signatures)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE library_directory_states s SET signature=v.value FROM jsonb_each_text($3) v
			WHERE root_id=$1 AND scan_run_id=$2 AND directory=v.key`, root.ID, scanID, raw); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM library_directory_states WHERE root_id=$1 AND scan_run_id=$2 AND signature IS NULL`, root.ID, scanID)
	return err
}

func (service *Service) checkEmptyRoot(ctx context.Context, db scanExecutor, scanID string, root registeredRoot, p *scanPipeline) error {
	if !root.emptyWalk(p) {
		return nil
	}
	present, err := ingest.RootHasPresentTracks(ctx, db, root.ID)
	if err != nil {
		return errors.Join(err, service.recordDiagnosticWith(ctx, db, scanID, "", "database_error", "无法读取目录来源"))
	}
	if present {
		return errors.Join(errors.New("empty root"), service.recordDiagnosticWith(ctx, db, scanID, "", "root_empty", "目录是空的，可能还没挂载"))
	}
	return nil
}

func (root registeredRoot) excludeUnstableDirectories(p *scanPipeline, f *scanFeedback) {
	if root.state == nil {
		return
	}
	listed := root.state.listed
	if p.walkErrorSeen {
		clear(listed)
		return
	}
	for dir := range p.waitingDirs {
		delete(listed, dir)
	}
	for path := range p.changed {
		delete(listed, ingest.DirectoryOf(path))
	}
	if f != nil {
		for _, file := range f.observedFiles {
			if file.Root == root.ID && (file.Unread || file.Moving) {
				delete(listed, file.Directory)
			}
		}
	}
}
