package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
	"golang.org/x/sys/unix"
)

const WritebackCovers = "tag-writeback-covers"

type writebackBaseline struct {
	originalSize, originalNS, size, ns int64
	modified                           time.Time
	cover                              string
	done, restored                     bool
}

func (base writebackBaseline) matches(info fs.FileInfo) bool {
	return !base.modified.IsZero() && base.size == info.Size() && base.ns == info.ModTime().UnixNano()
}

type writebackDirectory struct {
	files map[string]writebackBaseline
	paths []string
}

// baseline 返回文件基线的副本；目录未加载时返回不匹配任何文件的零值。
func (directory *writebackDirectory) baseline(relative string) writebackBaseline {
	if directory == nil {
		return writebackBaseline{}
	}
	return directory.files[relative]
}

type writebackCache struct {
	rootID      string
	directories map[string]*writebackDirectory
	order       []string
	count       int
	largeDir    string
	large       *writebackDirectory
}

func (cache *writebackCache) load(ctx context.Context, db scanExecutor, directory string) (*writebackDirectory, error) {
	if cache.large != nil && cache.largeDir == directory {
		return cache.large, nil
	}
	if loaded := cache.directories[directory]; loaded != nil {
		return loaded, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT b.relative_path,b.original_size,b.original_ns,b.physical_size,b.physical_ns,b.physical_modified_at,
	 coalesce(f.original_cover,''),f.root_id IS NOT NULL,b.restored_fields IS NOT NULL FROM tag_writeback_baselines b
	 LEFT JOIN tag_writeback_files f ON f.root_id=b.root_id AND f.directory=b.directory AND f.relative_path=b.relative_path
	 AND f.state IN ('done','writing') AND f.written_observation IS NOT NULL
	 WHERE b.root_id=$1 AND b.directory=$2`, cache.rootID, directory)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	loaded := &writebackDirectory{files: make(map[string]writebackBaseline)}
	for rows.Next() {
		var name string
		var base writebackBaseline
		if err := rows.Scan(&name, &base.originalSize, &base.originalNS, &base.size, &base.ns, &base.modified, &base.cover, &base.done, &base.restored); err != nil {
			return nil, err
		}
		loaded.files[name] = base
		if base.done || base.restored {
			loaded.paths = append(loaded.paths, name)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(loaded.paths)
	const maxCachedFiles = 4096
	if len(loaded.files) > maxCachedFiles {
		cache.largeDir, cache.large = directory, loaded
		return loaded, nil
	}
	for len(cache.order) > 0 && (len(cache.order) >= 16 || cache.count+len(loaded.files) > maxCachedFiles) {
		oldest := cache.order[0]
		cache.order = cache.order[1:]
		cache.count -= len(cache.directories[oldest].files)
		delete(cache.directories, oldest)
	}
	cache.order = append(cache.order, directory)
	cache.count += len(loaded.files)
	cache.directories[directory] = loaded
	return loaded, nil
}

func (feedback *scanFeedback) cleanupMissingWritebacks(ctx context.Context, tx *sql.Tx) error {
	for _, rootID := range feedback.writebackRoots {
		_, err := tx.ExecContext(ctx, `WITH removed AS (
		 DELETE FROM tag_writeback_baselines b WHERE b.root_id=$1 AND ($2::text[] IS NULL OR b.directory=ANY($2))
		 AND NOT EXISTS (SELECT FROM tracks t WHERE t.source_status='present' AND t.source_root_id=b.root_id
		 AND md5(t.relative_path)=md5(b.relative_path) AND t.relative_path=b.relative_path)
		 RETURNING root_id,relative_path)
		 UPDATE tag_writeback_files f SET state='superseded',updated_at=now() FROM removed r
		 WHERE f.root_id=r.root_id AND f.relative_path=r.relative_path AND f.state='done'`, rootID, feedback.coverage[rootID])
		if err != nil {
			return err
		}
	}
	return nil
}

func ReadWritebackCover(dataDirectory, digest string) ([]byte, error) {
	if _, err := hex.DecodeString(digest); err != nil || len(digest) != sha256.Size*2 {
		return nil, fs.ErrInvalid
	}
	root, err := os.OpenRoot(dataDirectory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := root.ReadFile(WritebackCovers + "/" + digest)
	if err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, fs.ErrInvalid
	}
	return data, err
}

func WritebackObservation(observation parser.AudioObservation) (map[string]any, error) {
	cover := observation.Artwork
	observation.Artwork = nil
	data, err := json.Marshal(observation)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err = json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if len(cover) > 0 {
		fields["Artwork"] = fmt.Sprintf("%x", sha256.Sum256(cover))
	}
	return fields, nil
}

type observationPair struct{ before, after, tags []byte }

// 只替换前封面；无前封面时返回末尾的插入位置。
func FrontCoverIndex(properties taglib.Properties) int {
	for index, desc := range properties.Images {
		if desc.Type == "Front Cover" || index == 0 && (properties.Format == "mp4" || desc.Type == "") {
			return index
		}
	}
	return len(properties.Images)
}

func (pipeline *scanPipeline) writebackObservations(name string, paths []string) (observationPair, error) {
	if pair, ok := pipeline.writebackPage[name]; ok {
		return pair, nil
	}
	index, _ := slices.BinarySearch(paths, name)
	start := index / 64 * 64
	rows, err := pipeline.executor.QueryContext(pipeline.ctx, `SELECT relative_path,original_observation,written_observation,written_tags FROM tag_writeback_files
	 WHERE root_id=$1 AND relative_path=ANY($2::text[]) AND state IN ('done','writing') AND written_observation IS NOT NULL
	 UNION ALL SELECT relative_path,restored_fields,NULL,NULL FROM tag_writeback_baselines
	 WHERE root_id=$1 AND relative_path=ANY($2::text[]) AND restored_fields IS NOT NULL`, pipeline.root.ID, paths[start:min(start+64, len(paths))])
	if err != nil {
		return observationPair{}, err
	}
	defer rows.Close()
	pipeline.writebackPage = map[string]observationPair{}
	for rows.Next() {
		var path string
		var pair observationPair
		if err := rows.Scan(&path, &pair.before, &pair.after, &pair.tags); err != nil {
			return pair, err
		}
		pipeline.writebackPage[path] = pair
	}
	return pipeline.writebackPage[name], rows.Err()
}

func (pipeline *scanPipeline) recognizeWriteback(audio *scanAudio) error {
	base, ok := audio.writebacks.files[audio.relative]
	if !ok {
		return nil
	}
	if !base.done && base.matches(audio.info) {
		if !base.restored {
			return nil
		}
		pair, err := pipeline.writebackObservations(audio.relative, audio.writebacks.paths)
		if err != nil || pair.before == nil {
			return err
		}
		return json.Unmarshal(pair.before, &audio.observation)
	}
	if base.done {
		pair, err := pipeline.writebackObservations(audio.relative, audio.writebacks.paths)
		if err != nil || pair.after == nil {
			return err
		}
		matched := base.matches(audio.info)
		if !matched {
			matched, err = pipeline.root.matchesWrittenTags(audio, pair.tags)
			if err != nil {
				audio.err = fmt.Errorf("%w: %w", parser.ErrIncompleteFile, err)
				return nil
			}
		}
		if matched {
			matched, err = restoreObservation(&audio.observation, pair.before, pair.after)
		}
		if err != nil {
			return err
		}
		if matched {
			return nil
		}
	}
	delete(audio.writebacks.files, audio.relative)
	delete(pipeline.writebackPage, audio.relative)
	pipeline.writebackChanges = append(pipeline.writebackChanges, audio.relative)
	if len(pipeline.writebackChanges) >= 64 {
		return pipeline.flushWritebackChanges()
	}
	return nil
}

func (pipeline *scanPipeline) flushWritebackChanges() error {
	if len(pipeline.writebackChanges) == 0 {
		return nil
	}
	_, err := pipeline.executor.ExecContext(pipeline.ctx, `WITH changed AS (
	 UPDATE tag_writeback_files SET state='superseded',updated_at=now() WHERE root_id=$1 AND relative_path=ANY($2::text[]) AND state IN ('done','writing'))
	 DELETE FROM tag_writeback_baselines WHERE root_id=$1 AND relative_path=ANY($2::text[])`, pipeline.root.ID, pipeline.writebackChanges)
	pipeline.writebackChanges = pipeline.writebackChanges[:0]
	return err
}

// 外部程序改过物理文件时，额外核对解析器未投影或会折叠的属性。
func (root registeredRoot) matchesWrittenTags(audio *scanAudio, data []byte) (bool, error) {
	var written map[string][]string
	if err := json.Unmarshal(data, &written); err != nil {
		return false, err
	}
	dir, err := OpenMusicDirectory(root.Path, filepath.Dir(audio.relative))
	if err != nil {
		return false, err
	}
	defer dir.Close()
	file, err := OpenRegularAt(dir, filepath.Base(audio.relative), unix.O_RDONLY)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !os.SameFile(info, audio.info) || info.Size() != audio.info.Size() || !info.ModTime().Equal(audio.info.ModTime()) {
		return false, fs.ErrInvalid
	}
	path := fmt.Sprintf("/proc/self/fd/%d", file.Fd())
	actual, err := taglib.ReadTags(path)
	if err != nil {
		return false, err
	}
	if _, ok := written["ARTWORK"]; ok {
		properties, err := taglib.ReadProperties(path)
		if err != nil {
			return false, err
		}
		if index := FrontCoverIndex(properties); index < len(properties.Images) {
			image, err := taglib.ReadImageOptions(path, index)
			if err != nil {
				return false, err
			}
			if len(image) == 0 {
				return false, fs.ErrInvalid
			}
			actual["ARTWORK"] = []string{fmt.Sprintf("%x", sha256.Sum256(image))}
		}
	}
	if err = checkReadTime(audio.path, info); err != nil {
		return false, err
	}
	for key, value := range written {
		if !slices.Equal(actual[key], value) {
			return false, nil
		}
	}
	return true, nil
}

func restoreObservation(observation *parser.AudioObservation, before, after []byte) (bool, error) {
	var original, written map[string]any
	if err := json.Unmarshal(before, &original); err != nil {
		return false, err
	}
	if err := json.Unmarshal(after, &written); err != nil {
		return false, err
	}
	current, err := WritebackObservation(*observation)
	if err != nil {
		return false, err
	}
	for key := range original {
		if _, exists := written[key]; !exists {
			written[key] = nil
		}
	}
	for key, value := range written {
		if reflect.DeepEqual(value, original[key]) {
			continue
		}
		if !reflect.DeepEqual(value, current[key]) {
			return false, nil
		}
		current[key] = original[key]
	}
	delete(current, "Artwork")
	data, err := json.Marshal(current)
	if err != nil {
		return false, err
	}
	var restored parser.AudioObservation
	if err = json.Unmarshal(data, &restored); err != nil {
		return false, err
	}
	*observation = restored
	return true, nil
}
