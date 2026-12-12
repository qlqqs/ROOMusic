package tagwriteback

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

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
)

type database interface {
	catalog.Queryer
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type Service struct {
	db            database
	pool          *sql.DB
	dataDirectory string
	fileIDKeys    func() map[string][]string
}

func New(db *sql.DB, dataDirectory string) *Service {
	return &Service{db: db, pool: db, dataDirectory: dataDirectory}
}

func (service *Service) WithFileIDKeys(keys func() map[string][]string) *Service {
	service.fileIDKeys = keys
	return service
}

type Change struct {
	Field  string   `json:"field"`
	Before []string `json:"before"`
	After  []string `json:"after"`
}

type File struct {
	ReleaseID    string      `json:"release_id"`
	TrackID      string      `json:"track_id"`
	RootID       string      `json:"root_id"`
	RelativePath string      `json:"relative_path"`
	Changes      []Change    `json:"changes"`
	AlbumChanges []Change    `json:"album_changes"`
	TrackChanges []Change    `json:"track_changes"`
	Kept         []KeptField `json:"kept"`
	TrackNumber  int         `json:"track_number"`
	DiscNumber   int         `json:"disc_number"`
	RootName     string      `json:"root_name"`
	Reason       string      `json:"reason,omitempty"`
}

type KeptField struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type Summary struct {
	Releases       int            `json:"releases"`
	Files          int            `json:"files"`
	ChangedFiles   int            `json:"changed_files"`
	UnchangedFiles int            `json:"unchanged_files"`
	Fields         map[string]int `json:"fields"`
	Skipped        map[string]int `json:"skipped"`
}

type Preview struct {
	ReleaseID string  `json:"release_id"`
	Reason    string  `json:"reason,omitempty"`
	Files     []File  `json:"files"`
	Summary   Summary `json:"summary"`
}

func tally(files []File) Summary {
	result := Summary{Files: len(files), Fields: map[string]int{}, Skipped: map[string]int{}}
	releases := map[string]bool{}
	for _, file := range files {
		releases[file.ReleaseID] = true
		if file.Reason != "" {
			result.Skipped[file.Reason]++
			continue
		}
		if len(file.Changes) > 0 {
			result.ChangedFiles++
		} else {
			result.UnchangedFiles++
		}
		for _, change := range file.Changes {
			result.Fields[change.Field]++
		}
	}
	result.Releases = len(releases)
	return result
}

type source struct {
	File
	base, status, fingerprint, state string
	enabled, present, cue            bool
	size                             int64
	modified                         time.Time
	desired                          tags
	trackTags                        tags
}

func sources(ctx context.Context, db catalog.Queryer, releaseID, rootID string, cursor, limit int) ([]source, error) {
	query := `WITH targets AS (SELECT m.release_id,t.id,t.position,m.position AS disc,t.source_root_id,coalesce(t.cue_parent_relative_path,t.relative_path) AS path,
	 t.source_status='present' AS present,t.source_size,t.source_modified_at,t.content_fingerprint,
	 bool_or(t.source_kind='cue_virtual' OR t.cue_parent_relative_path IS NOT NULL) OVER (PARTITION BY m.release_id) AS cue
	 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=$1),
	 files AS (SELECT DISTINCT ON (release_id,source_root_id,path) * FROM targets ORDER BY release_id,source_root_id,path,present DESC,id)
	 SELECT f.release_id::text,f.id::text,r.id::text,f.path,r.path,r.status,r.tag_writeback_enabled,f.present,f.cue,
	 coalesce(f.source_size,-1),coalesce(f.source_modified_at,'epoch'),coalesce(f.content_fingerprint,''),coalesce(w.state,''),f.position,f.disc
	 FROM files f JOIN library_roots r ON r.id=f.source_root_id
	 LEFT JOIN tag_writeback_files w ON w.root_id=r.id AND w.relative_path=f.path
	 WHERE ($4::uuid IS NULL OR r.id=$4)
	 ORDER BY f.release_id,r.id,f.path COLLATE "C" OFFSET $2 LIMIT NULLIF($3,0)`
	var root any
	if rootID != "" {
		root = rootID
	}
	rows, err := db.QueryContext(ctx, query, releaseID, cursor, limit, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []source
	for rows.Next() {
		var item source
		if err := rows.Scan(&item.ReleaseID, &item.TrackID, &item.RootID, &item.RelativePath, &item.base, &item.status, &item.enabled, &item.present, &item.cue, &item.size, &item.modified, &item.fingerprint, &item.state, &item.TrackNumber, &item.DiscNumber); err != nil {
			return nil, err
		}
		item.Changes = []Change{}
		item.RootName = filepath.Base(item.base)
		result = append(result, item)
	}
	return result, rows.Err()
}

func plans(ctx context.Context, db catalog.Queryer, releaseID, rootID string, cursor, limit int, writable map[string]bool, restore bool) ([]source, error) {
	items, err := sources(ctx, db, releaseID, rootID, cursor, limit)
	if err != nil {
		return nil, err
	}
	var values map[string]tags
	for index := range items {
		item := &items[index]
		switch {
		case item.cue:
			item.Reason = "cue_release"
		case item.status != "active" || !item.enabled:
			item.Reason = "root_not_authorized"
		case item.state == "superseded":
			item.Reason = "superseded"
		case item.state == "writing":
			item.Reason = "write_pending"
		case !item.present:
			item.Reason = "file_missing"
		case restore && item.state != "done":
			item.Reason = "not_written"
		}
		if item.Reason != "" {
			continue
		}
		if _, known := writable[item.RootID]; !known {
			writable[item.RootID], _, _ = library.ProbeTarget(item.base)
		}
		if !writable[item.RootID] {
			item.Reason = "root_unwritable"
			continue
		}
		if restore {
			continue
		}
		if values == nil {
			values, err = effectiveTags(ctx, db, releaseID)
			if err != nil {
				return nil, err
			}
		}
		item.desired = maps.Clone(values[""])
		item.trackTags = values[item.TrackID]
		maps.Copy(item.desired, item.trackTags)
	}
	return items, nil
}

func (service *Service) PreviewRelease(ctx context.Context, releaseID string) (Preview, error) {
	result := Preview{ReleaseID: releaseID, Files: []File{}}
	items, err := plans(ctx, service.db, releaseID, "", 0, 0, map[string]bool{}, false)
	if err != nil {
		return result, err
	}
	if len(items) == 0 {
		return result, sql.ErrNoRows
	}
	kept, err := service.unverified(ctx, releaseID)
	if err != nil {
		return result, err
	}
	for _, item := range items {
		item.AlbumChanges, item.TrackChanges, item.Kept = []Change{}, []Change{}, []KeptField{}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if item.Reason == "" {
			opened, reason := service.inspect(&item)
			if opened != nil {
				opened.close()
			}
			item.Reason = reason
			item.Kept = append(item.Kept, kept[""]...)
			item.Kept = append(item.Kept, kept[item.TrackID]...)
			for _, change := range item.Changes {
				if _, ok := item.trackTags[change.Field]; ok {
					item.TrackChanges = append(item.TrackChanges, change)
				} else {
					item.AlbumChanges = append(item.AlbumChanges, change)
				}
			}
		}
		result.Files = append(result.Files, item.File)
	}
	result.Summary = tally(result.Files)
	if len(result.Summary.Skipped) == 1 && result.Files[0].Reason != "" && result.Summary.Skipped[result.Files[0].Reason] == len(items) {
		result.Reason = result.Files[0].Reason
	}
	return result, nil
}

func (service *Service) Summarize(ctx context.Context, ids []string) (Summary, error) {
	return service.summarize(ctx, ids, "")
}

func (service *Service) summarize(ctx context.Context, ids []string, rootID string) (Summary, error) {
	result := tally(nil)
	query := catalog.WritebackEstimatesSQL
	args := []any{ids, releaseKeys, trackKeys, roleKeys}
	if rootID != "" {
		query = catalog.WritebackRootEstimatesSQL
		args = append(args, rootID)
	}
	rows, err := service.db.QueryContext(ctx, query, args...)
	if err != nil {
		return Summary{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, field string
		var count, files int
		if err := rows.Scan(&kind, &field, &count, &files); err != nil {
			return Summary{}, err
		}
		switch kind {
		case "totals":
			result.Releases, result.Files = count, files
		case "changed":
			result.ChangedFiles = count
		case "skip":
			result.Skipped[field] = count
		case "field":
			result.Fields[field] = count
		}
	}
	result.UnchangedFiles = result.Files - result.ChangedFiles
	for _, count := range result.Skipped {
		result.UnchangedFiles -= count
	}
	return result, rows.Err()
}

func (service *Service) HasWritten(ctx context.Context, releaseID string) (bool, error) {
	var exists bool
	err := service.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM media m JOIN tracks t ON t.medium_id=m.id
	 JOIN tag_writeback_files w ON w.root_id=t.source_root_id AND w.relative_path=t.relative_path
	 WHERE m.release_id=$1 AND w.state='done')`, releaseID).Scan(&exists)
	return exists, err
}

func (service *Service) RestoreReleaseIDs(ctx context.Context, runID string) ([]string, error) {
	rows, err := service.db.QueryContext(ctx, `SELECT DISTINCT m.release_id::text FROM tag_writeback_files w
	 JOIN tracks t ON t.source_root_id=w.root_id AND t.relative_path=w.relative_path JOIN media m ON m.id=t.medium_id
	 WHERE w.run_ids @> ARRAY[$1::uuid] ORDER BY 1`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type openedFile struct {
	dir, file *os.File
	info      fs.FileInfo
	current   tags
	front     picture
	newCover  []byte
	format    string
}

func (opened *openedFile) close() { opened.file.Close(); opened.dir.Close() }

func (service *Service) inspect(item *source) (*openedFile, string) {
	opened, err := openSource(item.base, item.RelativePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "file_missing"
		}
		return nil, "root_unwritable"
	}
	if !sameSnapshot(opened.info, item.size, item.modified) {
		return opened, "source_changed"
	}
	path := descriptorPath(opened.file)
	opened.current, err = taglib.ReadTags(path)
	if err != nil {
		return opened, "unsupported_format"
	}
	properties, err := taglib.ReadProperties(path)
	if err != nil {
		return opened, "unsupported_format"
	}
	opened.format = properties.Format
	opened.front, err = readFront(path, properties)
	if err != nil {
		return opened, "unsupported_format"
	}
	if opened.front.Digest != "" {
		opened.current["ARTWORK"] = []string{opened.front.Digest}
	}
	if item.desired == nil {
		return opened, ""
	}
	if _, ok := item.desired["LYRICS"]; ok {
		found, err := hasLyricsFile(opened.dir, filepath.Base(item.RelativePath))
		if err != nil {
			return opened, "root_unwritable"
		}
		if found {
			item.Kept = append(item.Kept, KeptField{Field: "LYRICS", Reason: "sidecar_lyrics"})
			delete(item.desired, "LYRICS")
		}
	}
	if ref := item.desired["ARTWORK"]; len(ref) > 0 {
		opened.newCover, err = artwork.NewStore(service.dataDirectory).Read(artwork.Resource{ID: ref[0]})
		if err != nil {
			return opened, "artwork_unavailable"
		}
		item.desired["ARTWORK"] = []string{digest(opened.newCover)}
	}
	legacy, err := singleValueID3(opened.file, opened.format, opened.info.Size())
	if err != nil {
		return opened, "unsupported_format"
	}
	for key, values := range item.desired {
		if legacy && len(values) > 1 {
			item.desired[key] = []string{strings.Join(values, "; ")}
		}
	}
	item.Changes = differences(opened.current, item.desired)
	return opened, ""
}

func differences(current, desired tags) []Change {
	changes := []Change{}
	for _, field := range slices.Sorted(maps.Keys(desired)) {
		if !slices.Equal(current[field], desired[field]) {
			changes = append(changes, Change{field, append([]string{}, current[field]...), append([]string{}, desired[field]...)})
		}
	}
	return changes
}

func (service *Service) parse(file *os.File, name string) (parser.AudioObservation, error) {
	var keys map[string][]string
	if service.fileIDKeys != nil {
		keys = service.fileIDKeys()
	}
	return parser.ParseOpenedAudioFileWithFileIDs(file, name, keys)
}
