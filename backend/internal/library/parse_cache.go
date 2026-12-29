package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

const (
	parseCacheDirectoryLimit = 2000
	maxParseCacheBytes       = 1 << 20
)

// 升级后，下次扫描重新判型旧的未知格式缓存项。
var unknownFormatCacheVersion = "c" + strconv.Itoa(parser.CommonVersion) + ".unknown3"

type incrementalStats struct {
	filesParsed, parseCacheHits, parseCacheWrites              int64
	candidatesWritten, candidatesSkipped, artworkDeferredLoads int64
}

func (service *Service) logIncrementalSummary(scanID, rootID, mode string, stats *incrementalStats) {
	if service.logger != nil {
		service.logger.Info("扫描增量统计", "event", "library.scan.incremental_summary", "module", "library",
			"scan_run_id", scanID, "library_root_id", rootID, "mode", mode,
			"files_parsed", stats.filesParsed, "parse_cache_hits", stats.parseCacheHits,
			"parse_cache_writes", stats.parseCacheWrites, "candidates_written", stats.candidatesWritten,
			"candidates_skipped", stats.candidatesSkipped, "artwork_deferred_loads", stats.artworkDeferredLoads)
	}
}

type parseCacheEntry struct {
	size        int64
	modifiedAt  time.Time
	version     string
	observation []byte
}

// parseCache 只保留当前目录至多 2000 项；跨目录的 CUE 引用与超出预取的文件逐项查询。
// 缓存错误仅记安全类别，不改变扫描完整性，也不输出来源路径或标签。
type parseCache struct {
	service              *Service
	executor             scanExecutor
	scanID, rootID, mode string
	stats                *incrementalStats
	directory            string
	loaded, overflow     bool
	entries              map[string]parseCacheEntry
	fileIDKeys           map[string][]string
	// unchanged 是签名命中的目录：上次发布签名时已清掉其中不存在的文件，命中项不必逐行标记，清理时整个目录放过。
	unchanged directoryInventory
	seen      []string
	writes    scanWriteBatch[parseCacheWrite]
}

// parseCacheWrite 是一条等待写入的解析缓存。
type parseCacheWrite struct {
	relative string
	parseCacheEntry
}

func newParseCache(service *Service, executor scanExecutor, scanID, rootID string, options StartOptions, stats *incrementalStats) *parseCache {
	cache := &parseCache{service: service, executor: executor, scanID: scanID, rootID: rootID, mode: options.Mode, stats: stats, fileIDKeys: options.fileIDKeys}
	cache.writes = scanWriteBatch[parseCacheWrite]{write: asyncBatchWrite(executor, cache.writeEntries), settle: cache.written}
	return cache
}

func (cache *parseCache) warn(operation string) {
	if cache.service.logger != nil {
		cache.service.logger.Warn("解析缓存不可用", "event", "library.scan.parse_cache_failed", "module", "library",
			"scan_run_id", cache.scanID, "library_root_id", cache.rootID, "operation", operation)
	}
}

func (cache *parseCache) enterDirectory(ctx context.Context, directory string) {
	directory = ingest.NormalizedPath(directory)
	if cache.mode == ScanModeFull || (cache.loaded && cache.directory == directory) {
		return
	}
	cache.flushSeen(ctx)
	cache.directory, cache.loaded, cache.overflow = directory, true, false
	cache.entries = make(map[string]parseCacheEntry)
	rows, err := cache.executor.QueryContext(ctx, `SELECT relative_path,source_size,source_modified_at,parser_version,observation
        FROM library_parse_cache WHERE root_id=$1::uuid AND directory=$2 ORDER BY relative_path LIMIT $3`, cache.rootID, directory, parseCacheDirectoryLimit+1)
	if err != nil {
		cache.warn("prefetch")
		return
	}
	defer rows.Close()
	for rows.Next() {
		if len(cache.entries) == parseCacheDirectoryLimit {
			cache.overflow = true
			break
		}
		var relative string
		var entry parseCacheEntry
		if err := rows.Scan(&relative, &entry.size, &entry.modifiedAt, &entry.version, &entry.observation); err != nil {
			cache.entries = make(map[string]parseCacheEntry)
			cache.warn("prefetch")
			return
		}
		cache.entries[relative] = entry
	}
	if err := rows.Err(); err != nil {
		cache.entries = make(map[string]parseCacheEntry)
		cache.warn("prefetch")
	}
}

func (cache *parseCache) lookup(ctx context.Context, relative string) (parseCacheEntry, bool) {
	// CUE 与物理条目先后读同一音频时，前一次的结果可能还没写入。
	for _, write := range slices.Backward(cache.writes.items) {
		if write.relative == relative {
			return write.parseCacheEntry, true
		}
	}
	if cache.loaded && ingest.DirectoryOf(relative) == cache.directory {
		if entry, ok := cache.entries[relative]; ok {
			return entry, true
		}
		if !cache.overflow {
			return parseCacheEntry{}, false
		}
	}
	var entry parseCacheEntry
	err := cache.executor.QueryRowContext(ctx, `SELECT source_size,source_modified_at,parser_version,observation
        FROM library_parse_cache WHERE root_id=$1::uuid AND relative_path=$2`, cache.rootID, relative).
		Scan(&entry.size, &entry.modifiedAt, &entry.version, &entry.observation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		cache.warn("read")
	}
	return entry, err == nil
}

// lookupObservation 只查询缓存；命中计数与 seen 在槽位按序应用时推进。
func (cache *parseCache) lookupObservation(ctx context.Context, audio *scanAudio) bool {
	if cache.mode == ScanModeFull {
		return false
	}
	entry, ok := cache.lookup(ctx, audio.relative)
	if !ok || entry.size != audio.info.Size() || !entry.modifiedAt.Equal(audio.info.ModTime().Truncate(time.Microsecond)) {
		return false
	}
	if entry.version == unknownFormatCacheVersion {
		audio.err = parser.ErrUnknownFormat
		return true
	}
	var observation parser.AudioObservation
	if len(entry.observation) > maxParseCacheBytes || json.Unmarshal(entry.observation, &observation) != nil {
		cache.warn("decode")
		return false
	}
	if observation.Format == "" || parser.CacheVersion(observation.Format, cache.fileIDKeys[observation.Format]...) != entry.version ||
		observation.NumbersOutOfRange() {
		return false
	}
	observation.Artwork = nil
	audio.observation = observation
	return true
}

func (cache *parseCache) applyAudio(ctx context.Context, audio scanAudio) {
	if !audio.prepared {
		return
	}
	if audio.cached {
		cache.stats.parseCacheHits++
		if cache.unchanged[ingest.DirectoryOf(audio.relative)] != nil {
			return
		}
		cache.seen = append(cache.seen, audio.relative)
		if len(cache.seen) == parseCacheDirectoryLimit {
			cache.flushSeen(ctx)
		}
		return
	}
	cache.stats.filesParsed++
	if errors.Is(audio.err, parser.ErrUnknownFormat) && !errors.Is(audio.err, parser.ErrIncompleteFile) {
		cache.write(ctx, audio, unknownFormatCacheVersion, []byte("{}"))
		return
	}
	version := parser.CacheVersion(audio.observation.Format, cache.fileIDKeys[audio.observation.Format]...)
	if audio.err != nil || version == "" {
		return
	}
	audio.observation.Artwork = nil
	payload, err := json.Marshal(audio.observation)
	if err != nil {
		cache.warn("encode")
		return
	}
	if len(payload) <= maxParseCacheBytes {
		cache.write(ctx, audio, version, payload)
	}
}

func (cache *parseCache) write(ctx context.Context, audio scanAudio, version string, payload []byte) {
	entry := parseCacheEntry{size: audio.info.Size(), modifiedAt: audio.info.ModTime().UTC().Truncate(time.Microsecond),
		version: version, observation: payload}
	// 写入失败已由 written 记为告警，不影响扫描。
	_ = cache.writes.add(ctx, parseCacheWrite{audio.relative, entry}, len(payload))
}

func (cache *parseCache) flushWrites(ctx context.Context) {
	_ = cache.writes.flush(ctx)
}

func (cache *parseCache) writeEntries(ctx context.Context, tx *sql.Tx, writes []parseCacheWrite) error {
	// 全量扫描会把 CUE 引用的音频读两次；一条语句不能两次改写同一行，只写最后一次。
	last := make(map[string]int, len(writes))
	for i, write := range writes {
		last[write.relative] = i
	}
	var paths, directories, versions, observations []string
	var sizes []int64
	var modifiedAt []time.Time
	for i, write := range writes {
		if last[write.relative] != i {
			continue
		}
		paths = append(paths, write.relative)
		directories = append(directories, ingest.DirectoryOf(write.relative))
		sizes = append(sizes, write.size)
		modifiedAt = append(modifiedAt, write.modifiedAt)
		versions = append(versions, write.version)
		observations = append(observations, string(write.observation))
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO library_parse_cache
        (root_id,relative_path,directory,source_size,source_modified_at,parser_version,observation,seen_scan_id)
        SELECT $1::uuid,c.path,c.directory,c.size,c.modified_at,c.version,c.observation::jsonb,$2::uuid
        FROM unnest($3::text[],$4::text[],$5::bigint[],$6::timestamptz[],$7::text[],$8::text[])
        AS c(path,directory,size,modified_at,version,observation)
        ON CONFLICT(root_id,relative_path) DO UPDATE SET directory=EXCLUDED.directory,source_size=EXCLUDED.source_size,
        source_modified_at=EXCLUDED.source_modified_at,parser_version=EXCLUDED.parser_version,
        observation=EXCLUDED.observation,seen_scan_id=EXCLUDED.seen_scan_id,updated_at=NOW()`,
		cache.rootID, cache.scanID, paths, directories, sizes, modifiedAt, versions, observations)
	return err
}

func (cache *parseCache) written(write parseCacheWrite, err error) error {
	if err != nil {
		cache.warn("write")
		if localCandidateFailure(err) {
			return nil
		}
		// 连接中断或超时后其余条目同样写不进去，不逐条重试和告警。
		return err
	}
	cache.stats.parseCacheWrites++
	if cache.mode != ScanModeFull && cache.loaded && ingest.DirectoryOf(write.relative) == cache.directory {
		if _, exists := cache.entries[write.relative]; exists || len(cache.entries) < parseCacheDirectoryLimit {
			cache.entries[write.relative] = write.parseCacheEntry
		} else {
			cache.overflow = true
		}
	}
	return nil
}

func (cache *parseCache) flushSeen(ctx context.Context) {
	if len(cache.seen) == 0 {
		return
	}
	if _, err := cache.executor.ExecContext(ctx, `UPDATE library_parse_cache SET seen_scan_id=$1::uuid
        WHERE root_id=$2::uuid AND relative_path=ANY($3::text[])`, cache.scanID, cache.rootID, cache.seen); err != nil {
		cache.warn("seen")
	}
	cache.seen = cache.seen[:0]
}

// cleanup 删掉本轮没有看到的缓存。directories 是局部范围；为 nil 时清理整根，放过 unchanged 中的目录。
func (cache *parseCache) cleanup(ctx context.Context, directories, unchanged []string) {
	scope, dirs := `EXISTS (SELECT FROM unnest($3::text[]) d(directory) WHERE d.directory=c.directory)`, directories
	if directories == nil {
		scope, dirs = `NOT `+scope, unchanged
	}
	if _, err := cache.executor.ExecContext(ctx, `DELETE FROM library_parse_cache c WHERE c.root_id=$1::uuid
        AND c.seen_scan_id IS DISTINCT FROM $2::uuid AND `+scope, cache.rootID, cache.scanID, dirs); err != nil {
		cache.warn("cleanup")
	}
}
