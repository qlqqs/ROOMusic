package library

import (
	"cmp"
	"context"
	"database/sql"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

type scanFileKey struct{ root, path string }

func (f *scanFeedback) observeFile(root, path string, size int64, unread, moving bool) {
	if f == nil {
		return
	}
	if f.observedFiles == nil {
		f.observedFiles = make(map[scanFileKey]ingest.ConfirmationFile)
	}
	key := scanFileKey{root, path}
	previous := f.observedFiles[key]
	previous.Root, previous.Path, previous.Directory, previous.Size = root, path, ingest.DirectoryOf(path), size
	previous.Unread = previous.Unread || unread
	previous.Moving = previous.Moving || moving
	f.observedFiles[key] = previous
}

func (f *scanFeedback) checkMember(root registeredRoot, relative string, before int64) {
	full := filepath.Join(root.Path, filepath.FromSlash(relative))
	info, err := os.Lstat(full)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		resolved, resolveErr := filepath.EvalSymlinks(full)
		if resolveErr != nil || !isWithin(root.Path, resolved) {
			f.observeFile(root.ID, relative, -1, false, true)
			return
		}
		info, err = os.Stat(resolved)
	}
	if err != nil || !info.Mode().IsRegular() {
		f.observeFile(root.ID, relative, -1, false, true)
		return
	}
	if size := info.Size(); size != before {
		f.observeFile(root.ID, relative, size, false, true)
	}
}

// 在候选保存阶段复查先前读过的文件；共用父音频只检查一次。
func (f *scanFeedback) checkCandidate(root registeredRoot, candidate ingest.OrganizedCandidate) {
	if f == nil {
		return
	}
	sizes := map[string]int64{}
	for _, disc := range candidate.Mediums {
		for _, track := range disc {
			o := track.Observation
			sizes[cmp.Or(o.CueParentRelativePath, o.RelativePath)] = o.SourceSize
			if sheet, ok := f.observedFiles[scanFileKey{root.ID, o.CueSheetPath}]; ok {
				sizes[sheet.Path] = sheet.Size
			}
		}
	}
	for path, before := range sizes {
		f.checkMember(root, path, before)
	}
}

// 封面失败时源数据可能已经提交。单独记文件，避免扩大未读范围或撤销原有确认。
func (f *scanFeedback) excludeCandidate(root registeredRoot, candidate ingest.OrganizedCandidate) {
	if f == nil {
		return
	}
	if f.failedFiles == nil {
		f.failedFiles = make(map[ingest.ConfirmationSource]struct{})
	}
	for _, disc := range candidate.Mediums {
		for _, track := range disc {
			o := track.Observation
			path := cmp.Or(o.CueParentRelativePath, o.RelativePath)
			f.failedFiles[ingest.ConfirmationSource{Root: root.ID, Path: path}] = struct{}{}
			if o.CueSheetPath != "" {
				f.failedFiles[ingest.ConfirmationSource{Root: root.ID, Path: o.CueSheetPath}] = struct{}{}
			}
		}
	}
}

// observeHeld 记下没有读进来的来源。它仍算专辑成员，变化、修好或删掉都会让专辑重新确认；
// 只有 waiting（刚写入、读取期间变化或内容全零，还会自己变）的来源挡住确认。
func (f *scanFeedback) observeHeld(root, relative string, size int64, kind string, waiting bool) {
	if f == nil {
		return
	}
	tree := kind == ingest.HeldDirectory
	ext := strings.ToLower(filepath.Ext(relative))
	if !tree && ext != ".cue" && !isSupportedAudioExtension(ext) {
		return
	}
	f.observeFile(root, relative, size, true, false)
	key := scanFileKey{root, relative}
	file := f.observedFiles[key]
	file.Waiting = file.Waiting || waiting
	file.Tree = tree
	directory := file.Directory
	if tree {
		directory = relative
	}
	file.Scope = ingest.OrganizationScope(ingest.SourceObservation{RelativePath: relative, Directory: directory})
	f.observedFiles[key] = file
}

// 未解析文件没有候选；在本根保存结束前复查它首次读取时的大小。
func (f *scanFeedback) checkHeldFiles(root registeredRoot) {
	if f == nil {
		return
	}
	for _, file := range f.observedFiles {
		if file.Root == root.ID && file.Unread && !file.Tree && file.Size >= 0 {
			f.checkMember(root, file.Path, file.Size)
		}
	}
}

func finishCurationObservation(ctx context.Context, tx *sql.Tx, scanID string, roots []string, feedback *scanFeedback, succeeded, localFailure bool) error {
	scan := ingest.ConfirmationScan{ID: scanID, RootIDs: roots, Succeeded: succeeded, LocalFailure: localFailure}
	if feedback != nil {
		read := feedback.readDirectories()
		if succeeded {
			if err := feedback.observeSkippedDirectories(ctx, tx, &scan, read); err != nil {
				return err
			}
		} else {
			scan.Coverage = feedback.coverage.json()
			scan.FailedFiles = slices.Collect(maps.Keys(feedback.failedFiles))
		}
		scan.ReadDirectories = read.json()
		scan.HeldMedia = feedback.heldMedia
		scan.AffectedReleases = feedback.affectedReleases
		scan.Files = slices.Collect(maps.Values(feedback.observedFiles))
	}
	return ingest.FinishScanConfirmation(ctx, tx, scan)
}

// 记下写入前的发行，才能看到局部扫描中成员转移或删除后留下的发行。
func (f *scanFeedback) rememberCoveredReleases(ctx context.Context, coverage scanCoverage) error {
	if coverage == nil {
		return nil
	}
	var roots, dirs []string
	for root, directories := range coverage {
		for _, dir := range directories {
			roots = append(roots, root)
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	rows, err := f.executor.QueryContext(ctx, `WITH dirs AS (
		SELECT * FROM unnest($1::uuid[],$2::text[]) d(root_id,directory)
	), media_in_scope AS (
		SELECT t.medium_id FROM dirs d JOIN scan_track_paths t ON t.root_id=d.root_id
			AND scan_same_directory(scan_path_directory(t.audio_path),d.directory)
		UNION
		SELECT t.medium_id FROM dirs d JOIN scan_track_paths t ON t.root_id=d.root_id
			AND t.sheet_path IS NOT NULL AND scan_same_directory(scan_path_directory(t.sheet_path),d.directory)
	)
	SELECT DISTINCT m.release_id::text FROM media_in_scope s JOIN media m ON m.id=s.medium_id`, roots, dirs)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		f.affectedReleases = append(f.affectedReleases, id)
	}
	return rows.Err()
}

// 在写入目录之前补记新发现的 CUE 父目录，缺失对账和成员确认使用同一份范围。
func (f *scanFeedback) extendCueCoverage(ctx context.Context, root registeredRoot, added []string) error {
	f.coverage[root.ID] = root.directories
	var files int64
	for _, dir := range added {
		if listing := root.state.preview[dir]; listing != nil {
			files += listing.files
		}
	}
	if files > 0 {
		f.counts[f.current].files += files
		f.progress.Total += files
		*f.progress.FilesTotal += files
		f.denominator = *f.progress.FilesTotal
		f.weight = f.counts[f.current].files
	}
	return f.rememberCoveredReleases(ctx, scanCoverage{root.ID: added})
}

// StartCurationConfirmation 在扫描锁内领取仍到期的成员窗口，与启动扫描同事务。
func (s *Service) StartCurationConfirmation(ctx context.Context) error {
	due, err := ingest.HasDueConfirmation(ctx, s.database)
	if err != nil || !due {
		return err
	}
	_, err = s.StartScan(ctx, StartOptions{Mode: ScanModeIncremental, Trigger: ScanTriggerScheduled, prepare: s.claimConfirmations})
	return err
}

func (s *Service) claimConfirmations(ctx context.Context, tx *sql.Tx) (scanTargets, error) {
	albums, err := ingest.DueConfirmations(ctx, tx)
	if err != nil {
		return nil, err
	}
	targets := scanTargets{}
	for _, album := range albums {
		if slices.ContainsFunc(album.Directories, func(dir ingest.ConfirmationDirectory) bool {
			return s.directoryWriting(dir.RootID, dir.Path)
		}) {
			continue
		}
		claimed, err := ingest.ClaimConfirmation(ctx, tx, album)
		if err != nil {
			return nil, err
		}
		if !claimed {
			continue
		}
		for _, dir := range album.Directories {
			target := targets[dir.RootID]
			target.revision = dir.RootRevision
			target.directories = append(target.directories, dir.Path)
			targets[dir.RootID] = target
		}
	}
	return targets, nil
}
