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

// directoryListing 列举期间累积两个摘要，离开目录时由 leave 定稿并释放哈希状态。
type directoryListing struct {
	fileHash, childHash hash.Hash
	fileSum, childSum   [sha256.Size]byte
	cueSizes            map[string]int64
	files               int64
	unread              bool
}

type directoryInventory map[string]*directoryListing

func (dirs directoryInventory) enter(dir string) {
	if dirs != nil {
		dirs[dir] = &directoryListing{fileHash: sha256.New(), childHash: sha256.New()}
	}
}

func (dirs directoryInventory) leave(dir string) {
	if list := dirs[dir]; list != nil {
		list.fileHash.Sum(list.fileSum[:0])
		list.childHash.Sum(list.childSum[:0])
		list.fileHash, list.childHash = nil, nil
	}
}

// 两次遍历使用同一顺序（按名称排序）。类型、名称边界和数字分隔符都是签名的一部分。
func (dirs directoryInventory) entry(dir string, entry fs.DirEntry, filter scanFilter, baselines map[string]writebackBaseline) {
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
	// 成员确认视图只存父音频大小。跳过读标签时，sheet 的大小沿用本次 stat。
	if strings.EqualFold(filepath.Ext(name), ".cue") {
		if list.cueSizes == nil {
			list.cueSizes = make(map[string]int64)
		}
		list.cueSizes[filepath.Join(dir, name)] = info.Size()
	}
	size, ns := info.Size(), info.ModTime().UnixNano()
	if len(baselines) > 0 {
		if baseline, ok := baselines[filepath.Join(dir, name)]; ok && baseline.matches(info) {
			size, ns = baseline.originalSize, baseline.originalNS
		}
	}
	fmt.Fprintf(list.fileHash, "f%s\x00%d,%d\x00", name, size, ns)
}

func (list *directoryListing) signature() string {
	if list == nil || list.unread {
		return ""
	}
	return fmt.Sprintf("%x:%x", list.childSum, list.fileSum)
}

type rootDirectoryScan struct {
	preview             directoryInventory
	listed              directoryInventory
	versions            string
	files               int64
	excluded, walkError bool
	cueParents          map[string]bool
	// matched 是按签名跳过的目录；整树遍历时为空，签名命中的目录改记在 unchanged。
	matched, unchanged directoryInventory
}

// unchangedFiles 返回预遍历签名命中、正式遍历时文件仍未变化的目录。
func (state *rootDirectoryScan) unchangedFiles() []string {
	if state == nil {
		return nil
	}
	var dirs []string
	for dir, before := range state.unchanged {
		if now := state.listed[dir]; now != nil && now.fileSum == before.fileSum {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func directoryVersions(root registeredRoot, options StartOptions) string {
	data, _ := json.Marshal([]any{parser.CacheVersions(options.fileIDKeys), options.fileIDKeys, unknownFormatCacheVersion,
		ingest.GroupingVersion, builtInIgnoredDirectories, slices.Sorted(maps.Keys(root.filter.exclusions))})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (root registeredRoot) emptyWalk(p *scanPipeline) bool {
	if root.scope == scanChangedDirectories || root.scope == scanUnchangedRoot {
		return root.state.files == 0 && !root.state.excluded && !root.state.walkError && p.seen == 0 && !p.walkErrorSeen && !p.excludedHit
	}
	return root.scope == scanWholeTree && p.seen == 0 && !p.walkErrorSeen && !p.excludedHit
}

// 预遍历取整根的文件数。逐目录的工作量稍后在展开覆盖范围后计算。
func (root registeredRoot) prewalk(ctx context.Context, count *rootCount, f *scanFeedback) (bool, error) {
	complete := true
	var inventory directoryInventory
	if root.state != nil {
		inventory = root.state.preview
	}
	err := root.walk(ctx, f.executor, inventory, func(path string, entry fs.DirEntry, walkErr error) error {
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
		if root.scope == scanSpecifiedDirectories {
			dirs := slices.Clone(root.directories)
			if root.published != nil && len(root.published.loose) > 0 {
				dirs = append(dirs, "")
			}
			scope := ingest.DirectoryStateScope{RootID: root.ID, Directories: dirs, CheckUntracked: true}
			if err := ingest.InvalidateDirectoryStates(ctx, db, scope); err != nil {
				return err
			}
		} else if f.counts[i].complete {
			root.state.files = f.counts[i].files
			root.state.versions = directoryVersions(*root, options)
			if err := root.selectDirectories(ctx, db, scanID, options.Mode); err != nil {
				return err
			}
			if root.scope != scanWholeTree {
				f.counts[i].files = 0
				for _, dir := range root.directories {
					if list := root.state.preview[dir]; list != nil {
						f.counts[i].files += list.files
					}
				}
			}
		} else {
			root.state = nil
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
	var childrenChanged, listedRemoved bool
	state.matched = make(directoryInventory)
	for dir, list := range state.preview {
		signature := list.signature()
		if signature == "" || previous[dir] != signature {
			target.directories = append(target.directories, dir)
			// 单改文件时子目录摘要仍相同，可以省掉从曲库反查未留签名的消失目录。
			oldChildren, _, _ := strings.Cut(previous[dir], ":")
			childrenChanged = childrenChanged || oldChildren != fmt.Sprintf("%x", list.childSum)
		} else {
			state.matched[dir] = list
		}
	}
	for dir := range previous {
		if state.preview[dir] == nil {
			target.removedTrees = append(target.removedTrees, dir)
		}
	}
	if !full && childrenChanged && !state.aboveThreshold(target) {
		// 静默期内的目录没有目录行，只经监听扫描过的新目录也没有。如果此后整棵子树消失，还须从已入库来源取回其目录。
		sources, err := root.sourceDirectories(ctx, db)
		if err != nil {
			return err
		}
		for _, dir := range sources {
			if _, known := previous[dir]; !known && state.preview[dir] == nil {
				target.removedTrees = append(target.removedTrees, dir)
			}
		}
		// 不在磁盘上的来源目录至此已全部列入，展开范围时不必再按子树查一遍。
		listedRemoved = true
	}
	full = full || state.aboveThreshold(target)
	dirs := append(slices.Clone(target.directories), target.removedTrees...)
	if full {
		if reusable && mode == ScanModeIncremental {
			state.unchanged = state.matched
		}
		state.matched = nil
		dirs = append(slices.Collect(maps.Keys(state.preview)), target.removedTrees...)
	}
	if len(dirs) == 0 && !full {
		root.scope = scanUnchangedRoot
		root.directories = []string{}
		state.preview = nil
		return nil
	}
	// 先登记无有效签名的本轮占位。并发归组、合并等让出占位后，终态 UPDATE 无法重新发布旧结论。
	if err := reserveDirectoryStates(ctx, db, root.ID, scanID, state.versions, dirs); err != nil {
		return err
	}
	if full {
		return nil
	}
	target.directories = dirs
	if listedRemoved {
		target.removedTrees = nil
	}
	for _, dir := range dirs {
		if parent := dependentAlbumDirectory(dir); parent != dir {
			target.directories = append(target.directories, parent)
		}
	}
	root.scope = scanChangedDirectories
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
	_, err := db.ExecContext(ctx, `UPDATE library_directory_states SET signature=NULL,scan_run_id=$3
		WHERE root_id=$1 AND directory=ANY($2::text[]) AND scan_run_id<>$3 AND signature IS NOT NULL`, root.ID, dirs, scanID)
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
		return root.walk(ctx, db, nil, visit)
	}
	state := root.state
	defer func() { state.preview = nil }()
	if root.scope == scanWholeTree {
		return root.walk(ctx, db, state.listed, func(path string, entry fs.DirEntry, walkErr error) error {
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
		if err := batch.walk(ctx, db, state.listed, visit); err != nil {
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
	if root.scope == scanUnchangedRoot || root.state == nil {
		return nil
	}
	directories := make([]string, 0, len(root.state.listed))
	signatures := make([]string, 0, len(root.state.listed))
	for dir, list := range root.state.listed {
		if sum := list.signature(); sum != "" {
			directories = append(directories, dir)
			signatures = append(signatures, sum)
		}
	}
	if len(directories) > 0 {
		// 规划器可按数组长度估算行数，避免反复扫描目录签名集合。
		if _, err := tx.ExecContext(ctx, `UPDATE library_directory_states s SET signature=v.signature
			FROM unnest($3::text[], $4::text[]) AS v(directory,signature)
			WHERE s.root_id=$1 AND s.scan_run_id=$2 AND s.directory=v.directory`, root.ID, scanID, directories, signatures); err != nil {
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
	exclude := func(dir string) {
		delete(root.state.listed, dir)
		delete(root.state.matched, dir)
	}
	if p.walkErrorSeen {
		clear(root.state.listed)
		clear(root.state.matched)
		return
	}
	for dir := range p.waitingDirs {
		exclude(dir)
	}
	for dir := range p.diagnosedDirs {
		exclude(dir)
	}
	for path := range p.changed {
		exclude(ingest.DirectoryOf(path))
	}
	if f != nil {
		for _, file := range f.observedFiles {
			if file.Root == root.ID && (file.Unread || file.Moving) {
				exclude(file.Directory)
			}
		}
	}
}

// 预遍历签名命中的目录也提供了本轮观察，在目录状态上各记一次。缺失对账已完成，这里只把成员确认扩大到整根。
// read 是本轮读过的目录；扫描期间被撤下签名的目录补进去，其中发行的成员可能已经变化。
func (f *scanFeedback) observeSkippedDirectories(ctx context.Context, tx *sql.Tx, scan *ingest.ConfirmationScan, read scanCoverage) error {
	coverage := maps.Clone(f.coverage)
	for _, root := range f.completedWholeRoots {
		if root.state == nil || len(root.state.matched) == 0 {
			continue
		}
		skipped := maps.Clone(root.state.matched)
		// 覆盖范围包含多碟、模型归组，以及正式遍历根据新 CUE 补进的目录。
		for _, dir := range f.coverage[root.ID] {
			delete(skipped, dir)
		}
		if len(skipped) == 0 {
			continue
		}
		dirs := slices.Collect(maps.Keys(skipped))
		rows, err := tx.QueryContext(ctx, `WITH observed AS (
			UPDATE library_directory_states s SET observed_at=now()
			FROM unnest($2::text[]) AS skipped(directory)
			WHERE s.root_id=$1 AND s.directory=skipped.directory
			RETURNING s.directory,s.signature
		) SELECT directory FROM observed WHERE signature IS NULL`, root.ID, dirs)
		if err != nil {
			return err
		}
		invalidated, err := readScanDirectories(rows)
		if err != nil {
			return err
		}
		read[root.ID] = append(slices.Clone(read[root.ID]), invalidated...)
		scan.Skipped = true
		for _, list := range skipped {
			for path, size := range list.cueSizes {
				f.observeFile(root.ID, path, size, false, false)
			}
		}
		if !slices.Contains(scan.RootIDs, root.ID) {
			scan.RootIDs = append(scan.RootIDs, root.ID)
		}
		// 完整预遍历已经看过整棵树：确认按整根处理，与完整扫描一致。逐目录列出时确认语句要在数千项的数组里线性查找。
		coverage[root.ID] = nil
	}
	scan.Coverage = coverage.json()
	return nil
}
