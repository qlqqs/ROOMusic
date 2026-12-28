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
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/platform/workpool"
)

// scanSlot 是遍历顺序中的一个条目；worker 只填充 audio 的解析结果，其余效果由 apply 执行。
type scanSlot struct {
	waitUntil                            time.Time
	observedSize                         int64
	relative                             string
	audio                                []scanAudio
	cue                                  *parser.CueDocument
	changedCueParents                    []string
	diagnostics                          []scanDiagnostic
	heldKind                             string
	processed, seen, walkError, excluded bool
	terminalError                        error
}

type scanDiagnostic struct {
	kind, message string
}

// scanAudio 的缓存判定与安全检查由遍历者完成，解析结果不与其他任务共享。
// writebacks 只在调用方协程使用；worker 只读 writebackBase 这份按值复制的基线。
type scanAudio struct {
	writebacks                        *writebackDirectory
	writebackBase                     writebackBaseline
	path, relative                    string
	info                              fs.FileInfo
	createdAt                         time.Time
	observation                       parser.AudioObservation
	externalLyrics                    string
	waitUntil                         time.Time
	prepared, cached                  bool
	err                               error
	diagnosticKind, diagnosticMessage string
}

func (audio scanAudio) deferred() bool {
	return audio.observation.ArtworkMIME != ""
}

type scanPipeline struct {
	writebackPage              map[string]observationPair
	writebackChanges           []string
	ctx                        context.Context
	service                    *Service
	executor                   scanExecutor
	scanID                     string
	root                       registeredRoot
	cache                      *parseCache
	feedback                   *scanFeedback
	pool                       *workpool.Ordered[scanSlot]
	changed                    map[string]error
	staged                     scanWriteBatch[stagedSource]
	stager                     *ingest.ObservationStager
	heldCueParents             map[string]bool
	rejectedSheets             map[string]bool
	pending                    map[string]bool
	waitingPaths               map[string]bool
	waitingDirs                map[string]bool
	incompleteDirs             map[string]bool
	diagnosedDirs              map[string]bool
	waitUntil                  time.Time
	stageFailed                func(error)
	seen                       int64
	walkErrorSeen, excludedHit bool
}

func newScanPipeline(ctx context.Context, service *Service, executor scanExecutor, scanID string, root registeredRoot, cache *parseCache, feedback *scanFeedback, stageFailed func(error)) *scanPipeline {
	pipeline := &scanPipeline{ctx: ctx, service: service, executor: executor, scanID: scanID, root: root,
		cache: cache, feedback: feedback, changed: make(map[string]error), pending: make(map[string]bool), stageFailed: stageFailed}
	pipeline.stager = ingest.NewObservationStager(scanID, root.ID)
	pipeline.staged = scanWriteBatch[stagedSource]{write: asyncBatchWrite(executor, pipeline.writeStaged),
		rollback: pipeline.stager.Rollback, settle: pipeline.settleStaged}
	workers := service.scanWorkerCount()
	pipeline.pool = workpool.NewOrdered(ctx, workers, 2*workers, pipeline.apply)
	return pipeline
}

func (pipeline *scanPipeline) youngUntil(relative string, info fs.FileInfo, writeback writebackBaseline) time.Time {
	if pipeline.service.writeQuietPeriod == 0 || pipeline.root.published.matches(relative, info) || writeback.matches(info) {
		return time.Time{}
	}
	now := time.Now()
	if clock := pipeline.service.watch.clock; clock != nil {
		now = clock.Now()
	}
	due := info.ModTime().Add(pipeline.service.writeQuietPeriod)
	if now.Before(due) {
		return due
	}
	return time.Time{}
}

func (pipeline *scanPipeline) waitForFile(path string, due time.Time) {
	if pipeline.waitingPaths == nil {
		pipeline.waitingPaths = map[string]bool{}
		pipeline.waitingDirs = map[string]bool{}
	}
	if !pipeline.waitingPaths[path] && pipeline.feedback != nil {
		pipeline.feedback.add(&pipeline.feedback.waitingFiles)
	}
	pipeline.waitingPaths[path] = true
	pipeline.waitingDirs[ingest.DirectoryOf(path)] = true
	if due.After(pipeline.waitUntil) {
		pipeline.waitUntil = due
	}
}

func (pipeline *scanPipeline) scheduleWaitingFiles() {
	if !pipeline.waitUntil.IsZero() {
		root := pipeline.root
		root.writebacks = nil
		pipeline.service.watch.waitForFiles(root, slices.Collect(maps.Keys(pipeline.waitingDirs)), pipeline.waitUntil)
	}
}

func (pipeline *scanPipeline) prepareAudio(path, relative string, info fs.FileInfo) (scanAudio, error) {
	relative = ingest.NormalizedPath(relative)
	var writebacks *writebackDirectory
	if pipeline.root.writebacks != nil {
		var err error
		writebacks, err = pipeline.root.writebacks.load(pipeline.ctx, pipeline.executor, ingest.DirectoryOf(relative))
		if err != nil {
			return scanAudio{}, err
		}
	}
	if due := pipeline.youngUntil(relative, info, writebacks.baseline(relative)); !due.IsZero() {
		return scanAudio{path: path, relative: relative, info: info, waitUntil: due}, nil
	}
	// CUE 与物理条目可能读同一父音频。先应用早先的写缓存，不能让命中与 worker 完成时机有关。
	if pipeline.pending[relative] {
		if err := pipeline.pool.Flush(); err != nil {
			return scanAudio{}, err
		}
	}
	if err := pipeline.changed[relative]; err != nil {
		return scanAudio{path: path, relative: relative, info: info, err: err}, nil
	}
	audio := scanAudio{path: path, relative: relative, info: info, prepared: true,
		writebacks: writebacks, writebackBase: writebacks.baseline(relative),
		createdAt:      fileBirthTime(path, info),
		diagnosticKind: "parse_failure", diagnosticMessage: "CUE 引用音频解析失败"}
	audio.cached = pipeline.cache.lookupObservation(pipeline.ctx, &audio)
	return audio, nil
}

func (pipeline *scanPipeline) prepareCueParent(path string) (scanAudio, error) {
	if path == "" || !isWithin(pipeline.root.Path, path) {
		return scanAudio{err: errors.New("unsafe CUE parent"), diagnosticKind: "cue_reference", diagnosticMessage: "CUE 引用无法安全读取"}, nil
	}
	if !isScannableAudio(strings.ToLower(filepath.Ext(path))) {
		return scanAudio{err: parser.ErrUnknownFormat, diagnosticKind: "unsupported_format", diagnosticMessage: "不支持的 CUE 引用音频格式"}, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return scanAudio{err: err, diagnosticKind: "permission_error", diagnosticMessage: "无法读取 CUE 引用音频"}, nil
	}
	if !info.Mode().IsRegular() {
		return scanAudio{err: errors.New("non-regular CUE parent"), diagnosticKind: "cue_reference", diagnosticMessage: "CUE 引用不是普通文件"}, nil
	}
	return pipeline.prepareAudio(path, safeRelativePath(pipeline.root.Path, path), info)
}

func (pipeline *scanPipeline) prepareCue(slot scanSlot, path string) (scanSlot, error) {
	before, err := os.Stat(path)
	if err != nil {
		slot.diagnostics = []scanDiagnostic{{"permission_error", "无法读取 CUE 文件"}}
		slot.heldKind = ingest.HeldCueSheet
		return slot, nil
	}
	if due := pipeline.youngUntil(slot.relative, before, writebackBaseline{}); !due.IsZero() {
		slot.waitUntil, slot.heldKind = due, ingest.HeldCueSheet
		return slot, nil
	}
	document, err := parser.ParseCueSheet(path, pipeline.root.Path)
	if checkErr := checkReadTime(path, before); checkErr != nil {
		slot.heldKind = ingest.HeldCueSheet
		if errors.Is(checkErr, ingest.ErrSourceChanged) {
			slot.changedCueParents = make([]string, 0, len(document.Files))
			for _, reference := range document.Files {
				if reference.Status == "present" {
					slot.changedCueParents = append(slot.changedCueParents, safeRelativePath(pipeline.root.Path, reference.ResolvedPath))
				}
			}
		} else {
			slot.diagnostics = []scanDiagnostic{{"permission_error", "无法读取 CUE 文件"}}
		}
		return slot, nil
	}
	if err != nil {
		slot.diagnostics = []scanDiagnostic{{"unsupported_cue", "CUE 文件无法解析"}}
		slot.heldKind = ingest.HeldCueSheet
		return slot, nil
	}
	slot.cue = &document
	if state := pipeline.root.state; state != nil {
		for _, ref := range document.Files {
			if ref.Status == "present" {
				if state.cueParents != nil {
					state.cueParents[ingest.DirectoryOf(safeRelativePath(pipeline.root.Path, ref.ResolvedPath))] = true
				}
			} else if list := state.listed[ingest.DirectoryOf(slot.relative)]; list != nil {
				// 引用尚未入库时，父文件的出现无法靠已有 CUE 关系通知 sheet 目录。
				list.unread = true
			}
		}
	}
	parents := make(map[string]bool)
	for _, reference := range document.Files {
		if reference.Status != "present" || parents[reference.ResolvedPath] {
			continue
		}
		parents[reference.ResolvedPath] = true
		audio, err := pipeline.prepareCueParent(reference.ResolvedPath)
		if err != nil {
			return scanSlot{}, err
		}
		// 安全检查失败也保留引用键，应用时才能按原 FILE 次序报告。
		audio.path = reference.ResolvedPath
		slot.audio = append(slot.audio, audio)
	}
	return slot, nil
}

func (pipeline *scanPipeline) parseAudio(audio *scanAudio) (parser.AudioObservation, error) {
	// 媒体文件按规范跟随符号链接。
	file, err := parser.OpenMediaFile(audio.path)
	if err != nil {
		return parser.AudioObservation{}, err
	}
	defer file.Close()
	return parser.ParseOpenedAudioFileWithFileIDs(file, pipeline.root.Path, audio.relative, pipeline.cache.fileIDKeys)
}

func (pipeline *scanPipeline) submit(slot scanSlot) error {
	needsParse := false
	for _, audio := range slot.audio {
		if audio.prepared && !audio.cached {
			needsParse = true
			pipeline.pending[audio.relative] = true
		}
	}
	if !needsParse {
		return pipeline.pool.Ready(slot)
	}
	return pipeline.pool.Submit(func(ctx context.Context) scanSlot {
		for index := range slot.audio {
			if ctx.Err() != nil {
				break
			}
			audio := &slot.audio[index]
			if audio.prepared && !audio.cached {
				audio.info, audio.err = os.Stat(audio.path)
				if audio.err == nil {
					if audio.waitUntil = pipeline.youngUntil(audio.relative, audio.info, audio.writebackBase); !audio.waitUntil.IsZero() {
						continue
					}
					audio.observation, audio.err = pipeline.parseAudio(audio)
					if err := checkReadTime(audio.path, audio.info); err != nil {
						audio.err = err
					}
				}
			}
		}
		return slot
	})
}

func (pipeline *scanPipeline) apply(slot scanSlot) error {
	if slot.processed {
		defer pipeline.feedback.processed(pipeline.ctx)
	}
	if slot.seen {
		pipeline.seen++
	}
	pipeline.walkErrorSeen = pipeline.walkErrorSeen || slot.walkError
	pipeline.excludedHit = pipeline.excludedHit || slot.excluded
	if !slot.waitUntil.IsZero() {
		pipeline.waitForFile(slot.relative, slot.waitUntil)
	}
	for i := range slot.audio {
		if err := pipeline.applyAudio(slot.relative, &slot.audio[i]); err != nil {
			return err
		}
	}
	if slot.cue != nil {
		for _, audio := range slot.audio {
			if !audio.waitUntil.IsZero() || errors.Is(audio.err, parser.ErrIncompleteFile) {
				pipeline.waitingDirs[ingest.DirectoryOf(slot.relative)] = true
				pipeline.feedback.observeHeld(pipeline.root.ID, slot.relative, slot.observedSize, ingest.HeldCueSheet, true)
				return pipeline.hold(ingest.HeldCueSheet, slot.relative, nil)
			}
		}
		return pipeline.applyCue(slot)
	}
	if len(slot.audio) > 0 {
		audio := slot.audio[0]
		if errors.Is(audio.err, ingest.ErrSourceChanged) || errors.Is(audio.err, parser.ErrIncompleteFile) {
			return nil
		}
		if audio.err != nil {
			slot.diagnostics = []scanDiagnostic{{"parse_failure", "音频文件解析失败"}}
			if errors.Is(audio.err, parser.ErrUnknownFormat) || errors.Is(audio.err, parser.ErrUnsupportedEncoding) {
				slot.diagnostics = []scanDiagnostic{{"unsupported_format", "不支持的音频格式"}}
			}
			slot.heldKind = ingest.HeldFile
		} else {
			if pipeline.heldCueParents[audio.relative] {
				return nil
			}
			if audio.externalLyrics != "" {
				parser.ApplyExternalLyrics(&audio.observation, audio.externalLyrics)
			}
			observation := buildPhysicalSourceObservation(audio.observation, slot.relative, pipeline.cache.fileIDKeys[audio.observation.Format]...)
			observation.ArtworkDeferred = audio.deferred()
			if observation.ArtworkDeferred {
				observation.Artwork = nil
			}
			observation.SourceSize, observation.SourceModifiedAt = audio.info.Size(), audio.info.ModTime()
			observation.SourceCreatedAt = audio.createdAt
			if observation.Directory == "" && observation.InferredFields["album"] {
				observation.Album = ""
			}
			return pipeline.stage(stagedSource{relative: slot.relative, parent: audio.relative, observedSize: slot.observedSize,
				heldKind: ingest.HeldFile, message: "无法暂存音频观察"}, observation)
		}
	}
	for _, diagnostic := range slot.diagnostics {
		if err := pipeline.diagnose(slot.relative, diagnostic.kind, diagnostic.message); err != nil {
			return err
		}
	}
	if slot.heldKind != "" {
		// 文件刚写入不久或读取期间变化时等它稳定；其余读不了的来源不挡专辑确认。
		waiting := !slot.waitUntil.IsZero() || slot.changedCueParents != nil
		pipeline.feedback.observeHeld(pipeline.root.ID, slot.relative, slot.observedSize, slot.heldKind, waiting)
		return pipeline.hold(slot.heldKind, slot.relative, slot.changedCueParents)
	}
	return slot.terminalError
}

func (pipeline *scanPipeline) applyAudio(relative string, audio *scanAudio) error {
	if !audio.waitUntil.IsZero() {
		audio.err = ingest.ErrSourceChanged
	}
	previous := pipeline.changed[audio.relative]
	if previous != nil {
		audio.err = previous
		audio.cached = false
	}
	if audio.writebacks != nil && audio.prepared && !audio.cached && audio.err == nil {
		if err := pipeline.recognizeWriteback(audio); err != nil {
			return err
		}
	}
	incomplete := errors.Is(audio.err, parser.ErrIncompleteFile)
	if incomplete && previous == nil {
		if err := pipeline.diagnose(audio.relative, "incomplete_file", incompleteFileMessage); err != nil {
			return err
		}
	}
	if incomplete {
		if pipeline.incompleteDirs == nil {
			pipeline.incompleteDirs = make(map[string]bool)
		}
		pipeline.incompleteDirs[ingest.DirectoryOf(audio.relative)] = true
		pipeline.incompleteDirs[ingest.DirectoryOf(relative)] = true
	}
	if !audio.waitUntil.IsZero() || incomplete && previous == nil {
		pipeline.waitForFile(audio.relative, audio.waitUntil)
		pipeline.feedback.observeHeld(pipeline.root.ID, audio.relative, audio.info.Size(), ingest.HeldFile, true)
	}
	if (incomplete || errors.Is(audio.err, ingest.ErrSourceChanged)) && previous == nil {
		// 撤回要看到本轮已读到的观察和缓存，先写入攒下的部分。
		if err := pipeline.staged.flush(pipeline.ctx); err != nil {
			return err
		}
		pipeline.cache.flushWrites(pipeline.ctx)
		discarded, err := ingest.DiscardChangedFile(pipeline.ctx, pipeline.executor, pipeline.scanID, pipeline.root.ID, audio.relative)
		if err != nil {
			return err
		}
		pipeline.stager.Forget(discarded.Paths)
		pipeline.changed[audio.relative] = audio.err
		for range discarded.Held {
			if pipeline.feedback != nil {
				pipeline.feedback.skip(pipeline.ctx)
			}
		}
	}
	if audio.waitUntil.IsZero() {
		pipeline.cache.applyAudio(pipeline.ctx, *audio)
	}
	delete(pipeline.pending, audio.relative)
	return nil
}

// 变化的 sheet 可能尚未读全 FILE 声明，合并上次入库与本次安全解析出的父路径。
// 撤回先遍历到的物理观察，同时记住后续物理条目；其他稳定 sheet 仍可使用父文件的缓存。
func (pipeline *scanPipeline) holdCueParents(sheet string, parsed []string) error {
	if err := pipeline.staged.flush(pipeline.ctx); err != nil {
		return err
	}
	rows, err := pipeline.executor.QueryContext(pipeline.ctx, `WITH parents(path) AS (
 SELECT unnest($4::text[]) UNION
 SELECT cue_parent_relative_path FROM tracks WHERE source_root_id=$2 AND source_status='present'
 AND cue_sheet_path=$3 AND cue_parent_relative_path IS NOT NULL
 ), held AS (
 INSERT INTO scan_held_sources(scan_run_id,root_id,kind,relative_path)
 SELECT $1::uuid,$2::uuid,'file',path FROM parents ON CONFLICT DO NOTHING
 ), discarded AS (
 DELETE FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2 AND relative_path=fingerprint_path
 AND relative_path IN (SELECT path FROM parents) RETURNING relative_path
 ) SELECT path,path IN (SELECT relative_path FROM discarded) FROM parents`, pipeline.scanID, pipeline.root.ID, sheet, parsed)
	if err != nil {
		return err
	}
	defer rows.Close()
	if pipeline.heldCueParents == nil {
		pipeline.heldCueParents = make(map[string]bool)
	}
	for rows.Next() {
		var path string
		var discarded bool
		if err := rows.Scan(&path, &discarded); err != nil {
			return err
		}
		pipeline.heldCueParents[path] = true
		if discarded {
			pipeline.stager.Forget([]string{path})
		}
	}
	return rows.Err()
}

func (pipeline *scanPipeline) applyCue(slot scanSlot) error {
	parents := make(map[string]scanAudio, len(slot.audio))
	for _, audio := range slot.audio {
		parents[audio.path] = audio
	}
	document := parser.ResolveCueDurations(*slot.cue, func(path string) (float64, error) {
		audio := parents[path]
		return audio.observation.DurationSeconds, audio.err
	})
	for _, diagnostic := range document.Diagnostics {
		if err := pipeline.diagnose(slot.relative, "cue_reference", diagnostic); err != nil {
			return err
		}
	}
	parentFacts := make(map[string]scanAudio, len(document.Files))
	cueFailed, parentChanged := false, false
	for _, reference := range document.Files {
		if cueReferenceNeedsHold(reference.Status) {
			cueFailed = true
		}
		if reference.Status != "present" {
			continue
		}
		audio := parents[reference.ResolvedPath]
		if audio.err != nil {
			cueFailed = true
			if errors.Is(audio.err, ingest.ErrSourceChanged) {
				parentChanged = true
				continue
			}
			kind, message := audio.diagnosticKind, audio.diagnosticMessage
			if errors.Is(audio.err, parser.ErrUnknownFormat) || errors.Is(audio.err, parser.ErrUnsupportedEncoding) {
				kind, message = "unsupported_format", "不支持的 CUE 引用音频格式"
			}
			if err := pipeline.diagnose(slot.relative, kind, message); err != nil {
				return err
			}
			continue
		}
		parentFacts[reference.Path] = audio
	}
	if cueFailed {
		pipeline.feedback.observeHeld(pipeline.root.ID, slot.relative, slot.observedSize, ingest.HeldCueSheet, parentChanged)
		return pipeline.hold(ingest.HeldCueSheet, slot.relative, nil)
	}
	for _, cue := range document.Tracks {
		if err := pipeline.ctx.Err(); err != nil {
			return err
		}
		if !cueTrackCanBeStaged(cue) {
			continue
		}
		audio, ok := parentFacts[cue.ReferencedFile]
		if !ok {
			continue
		}
		observation := buildCueVirtualObservation(audio.observation, document, cue, slot.relative, pipeline.cache.fileIDKeys[audio.observation.Format]...)
		observation.ArtworkDeferred = audio.deferred()
		if observation.ArtworkDeferred {
			observation.Artwork = nil
		}
		observation.SourceSize, observation.SourceModifiedAt = audio.info.Size(), audio.info.ModTime()
		observation.SourceCreatedAt = audio.createdAt
		if err := pipeline.stage(stagedSource{relative: slot.relative, observedSize: slot.observedSize,
			heldKind: ingest.HeldCueSheet, message: "无法暂存 CUE 观察"}, observation); err != nil {
			return err
		}
		if pipeline.rejectedSheets[slot.relative] {
			return nil
		}
	}
	return nil
}

// diagnose 记录文件诊断，并让所在目录不留签名：下一轮增量仍进入该目录，扫描报告照常列出这些文件。
func (pipeline *scanPipeline) diagnose(relative, kind, message string) error {
	// 诊断有条数上限，先写入攒下的观察，让它们的失败诊断仍按遍历次序登记。
	if err := pipeline.staged.flush(pipeline.ctx); err != nil {
		return err
	}
	if relative != "" {
		if pipeline.diagnosedDirs == nil {
			pipeline.diagnosedDirs = map[string]bool{}
		}
		pipeline.diagnosedDirs[ingest.DirectoryOf(relative)] = true
	}
	return pipeline.service.recordDiagnosticWith(pipeline.ctx, pipeline.executor, pipeline.scanID, relative, kind, message)
}

// hold 保住读不了的来源；cueParents 是这次从 CUE 里解析出的父音频，没有就传 nil。
func (pipeline *scanPipeline) hold(kind, relative string, cueParents []string) error {
	switch kind {
	case ingest.HeldFile:
		relative = ingest.NormalizedPath(relative)
	case ingest.HeldCueSheet:
		// 保住库里原有的分轨时，整轨不能再另算一首歌；没有分轨时不影响整轨入库。
		if err := pipeline.holdCueParents(relative, cueParents); err != nil {
			return err
		}
	}
	inserted, err := ingest.HoldSourceOnce(pipeline.ctx, pipeline.executor, pipeline.scanID, pipeline.root.ID, kind, relative)
	if err != nil {
		return errors.Join(err, pipeline.diagnose(relative, "staging_write_failure", "无法登记保住的来源"))
	}
	if inserted && pipeline.feedback != nil {
		pipeline.feedback.skip(pipeline.ctx)
	}
	return nil
}

// stagedSource 是一条等待暂存的观察和它写不进去时要保住的来源。
type stagedSource struct {
	observation  ingest.StagedObservation
	relative     string // 来源文件；CUE 虚拟轨是 sheet
	parent       string // 物理观察对应的音频，CUE 虚拟轨为空
	observedSize int64
	heldKind     string
	message      string
}

// stage 攒下一条观察，由 settleStaged 处理写入结果。
func (pipeline *scanPipeline) stage(source stagedSource, observation ingest.SourceObservation) error {
	encoded, err := encodeStagedObservation(pipeline.root.ID, observation)
	if err != nil {
		if err := pipeline.staged.flush(pipeline.ctx); err != nil {
			return err
		}
		if pipeline.withdrawn(source) {
			return nil
		}
		return pipeline.settleStaged(source, err)
	}
	source.observation = encoded
	if err := pipeline.staged.add(pipeline.ctx, source, encoded.Bytes()); err != nil {
		return err
	}
	return pipeline.ctx.Err()
}

func (pipeline *scanPipeline) writeStaged(ctx context.Context, tx *sql.Tx, sources []stagedSource) error {
	observations := make([]ingest.StagedObservation, 0, len(sources))
	for _, source := range sources {
		if !pipeline.withdrawn(source) {
			observations = append(observations, source.observation)
		}
	}
	return pipeline.stager.Write(ctx, tx, observations...)
}

// withdrawn 判断同批靠前的条目被拒后，这条观察是否已不该暂存。
func (pipeline *scanPipeline) withdrawn(source stagedSource) bool {
	if source.heldKind == ingest.HeldCueSheet {
		return pipeline.rejectedSheets[source.relative]
	}
	return pipeline.heldCueParents[source.parent]
}

// settleStaged 处理一条观察的写入结果。数据本身存不进去时只暂缓这个来源，扫描照常完整；
// 连接中断、取消或超时让本根不完整。
func (pipeline *scanPipeline) settleStaged(source stagedSource, err error) error {
	if err == nil {
		return nil
	}
	rejected := localCandidateFailure(err)
	if !rejected {
		pipeline.stageFailed(err)
	}
	if err := pipeline.diagnose(source.relative, "staging_write_failure", source.message); err != nil || !rejected {
		return err
	}
	if source.heldKind == ingest.HeldCueSheet {
		// 一条虚拟轨存不进去时整张 sheet 按读不了处理，不留下缺轨的分轨专辑。
		if pipeline.rejectedSheets == nil {
			pipeline.rejectedSheets = make(map[string]bool)
		}
		pipeline.rejectedSheets[source.relative] = true
		discarded, err := ingest.DiscardStagedSheet(pipeline.ctx, pipeline.executor, pipeline.scanID, pipeline.root.ID, source.relative)
		if err != nil {
			return err
		}
		pipeline.stager.Forget(discarded)
	}
	pipeline.feedback.observeHeld(pipeline.root.ID, source.relative, source.observedSize, source.heldKind, false)
	return pipeline.hold(source.heldKind, source.relative, nil)
}

func checkReadTime(path string, before fs.FileInfo) error {
	after, err := os.Stat(path)
	if err != nil {
		return err
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return ingest.ErrSourceChanged
	}
	return nil
}
