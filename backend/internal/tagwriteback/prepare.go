package tagwriteback

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
	"golang.org/x/sys/unix"
)

type snapshot struct {
	Tags  tags
	Front picture
	Wave  string
}

type pending struct {
	Temp           string
	Restore        bool
	RunID          string
	OldSize, OldNS int64
	NewSize, NewNS int64
	Device, Inode  uint64
	Written        tags
	ChangedFields  []string
	Observation    map[string]any
}

type preparedFile struct {
	item      *source
	opened    *openedFile
	original  snapshot
	cover     string
	pending   pending
	published bool
}

func (prepared *preparedFile) close() {
	if prepared.opened == nil {
		return
	}
	prepared.opened.close()
}

func (prepared *preparedFile) unlink() error {
	err := unix.Unlinkat(int(prepared.opened.dir.Fd()), prepared.pending.Temp, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (service *Service) originalObservation(ctx context.Context, prepared *preparedFile) (map[string]any, error) {
	item, opened := prepared.item, prepared.opened
	var raw []byte
	err := service.db.QueryRowContext(ctx, `SELECT observation FROM library_parse_cache WHERE root_id=$1 AND relative_path=$2
	 AND source_size=$3 AND source_modified_at=$4`, item.RootID, item.RelativePath, item.size, item.modified).Scan(&raw)
	var observation parser.AudioObservation
	if errors.Is(err, sql.ErrNoRows) {
		observation, err = service.parse(opened.file, item.RelativePath)
	} else if err == nil {
		err = json.Unmarshal(raw, &observation)
	}
	if err != nil {
		return nil, err
	}
	if len(observation.Artwork) == 0 && observation.ArtworkMIME != "" {
		observation.Artwork = opened.front.data
		if len(observation.Artwork) == 0 {
			observation.Artwork, err = taglib.ReadImage(descriptorPath(opened.file))
			if err != nil {
				return nil, err
			}
		}
	}
	if len(observation.Artwork) > 0 {
		prepared.cover, err = service.storeBlob(observation.Artwork)
		if err != nil {
			return nil, err
		}
	}
	return library.WritebackObservation(observation)
}

func (service *Service) register(ctx context.Context, prepared *preparedFile) error {
	item, opened := prepared.item, prepared.opened
	job := &prepared.pending
	job.Temp = ".roomusic-tagwrite-" + uuid.New()
	job.OldSize, job.OldNS = opened.info.Size(), opened.info.ModTime().UnixNano()
	if item.fingerprint == "" {
		fingerprint, err := parser.ContentFingerprintOf(ctx, filepath.Ext(item.RelativePath), opened.file, item.size)
		if err != nil || fingerprint == "" {
			return fs.ErrInvalid
		}
		item.fingerprint = fingerprint
	}
	if item.state == "done" {
		var raw, previous []byte
		err := service.db.QueryRowContext(ctx, `SELECT original_tags,written_tags,coalesce(original_cover,'') FROM tag_writeback_files
		 WHERE root_id=$1 AND relative_path=$2 AND state='done' AND content_fingerprint=$3`, item.RootID, item.RelativePath, item.fingerprint).Scan(&raw, &previous, &prepared.cover)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &prepared.original); err != nil {
			return err
		}
		if err = json.Unmarshal(previous, &job.Written); err != nil {
			return err
		}
		if len(differences(opened.current, job.Written)) != 0 {
			return errSuperseded
		}
		if job.Restore {
			item.desired = tags{}
			for key := range job.Written {
				item.desired[key] = prepared.original.Tags[key]
			}
			item.Changes = differences(opened.current, item.desired)
			if _, ok := item.desired["ARTWORK"]; ok && prepared.original.Front.Digest != "" {
				opened.newCover, err = library.ReadWritebackCover(service.dataDirectory, prepared.original.Front.Digest)
				if err != nil {
					return err
				}
			}
		}
		for _, change := range item.Changes {
			job.Written[change.Field] = change.After
		}
		result, err := service.db.ExecContext(ctx, `UPDATE tag_writeback_files SET state='writing',pending=$3,updated_at=now()
		 WHERE root_id=$1 AND relative_path=$2 AND state='done'`, item.RootID, item.RelativePath, job)
		if err != nil {
			return err
		}
		return requireOne(result)
	}
	observation, err := service.originalObservation(ctx, prepared)
	if err != nil {
		return err
	}
	prepared.original = snapshot{Tags: opened.current, Front: opened.front}
	if prepared.cover != opened.front.Digest && len(opened.front.data) > 0 {
		if _, err = service.storeBlob(opened.front.data); err != nil {
			return err
		}
	}
	if opened.format == "wav" {
		chunks, err := waveMetadata(opened.file, item.size)
		if err != nil {
			return err
		}
		prepared.original.Wave, err = service.storeBlob(chunks)
		if err != nil {
			return err
		}
	}
	job.Written = tags{}
	for _, change := range item.Changes {
		job.Written[change.Field] = change.After
	}
	result, err := service.db.ExecContext(ctx, `INSERT INTO tag_writeback_files(root_id,relative_path,track_ids,state,original_tags,original_cover,original_observation,content_fingerprint,pending)
	 VALUES($1,$2,ARRAY[$3::uuid],'writing',$4,nullif($5,''),$6,$7,$8)
	 ON CONFLICT(root_id,relative_path) DO UPDATE SET state='writing',pending=excluded.pending,updated_at=now(),
	 original_tags=excluded.original_tags,original_cover=excluded.original_cover,original_observation=excluded.original_observation,
	 track_ids=excluded.track_ids,content_fingerprint=excluded.content_fingerprint WHERE tag_writeback_files.state='failed'`,
		item.RootID, item.RelativePath, item.TrackID, prepared.original, prepared.cover, observation, item.fingerprint, job)
	if err != nil {
		return err
	}
	return requireOne(result)
}

func requireOne(result sql.Result) error {
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrBusy
	}
	return err
}

func (service *Service) modify(prepared *preparedFile, file *os.File) error {
	opened, item := prepared.opened, prepared.item
	if prepared.pending.Restore && opened.format == "wav" {
		var data []byte
		if prepared.original.Wave != "" {
			var err error
			data, err = library.ReadWritebackCover(service.dataDirectory, prepared.original.Wave)
			if err != nil {
				return err
			}
		}
		return restoreWave(file, item.size, data)
	}
	path := descriptorPath(file)
	changes := tags{}
	for _, change := range item.Changes {
		changes[change.Field] = change.After
	}
	_, cover := changes["ARTWORK"]
	delete(changes, "ARTWORK")
	if len(changes) > 0 {
		if err := taglib.WriteTags(path, changes, 0); err != nil {
			return err
		}
	}
	if cover {
		desc := taglib.ImageDesc{Type: "Front Cover"}
		if prepared.pending.Restore {
			desc = prepared.original.Front.Desc
		}
		if err := taglib.WriteImageOptions(path, opened.newCover, opened.front.Index, desc.Type, desc.Description, desc.MIMEType); err != nil {
			return err
		}
	}
	actual, err := taglib.ReadTags(path)
	if err != nil {
		return err
	}
	if cover {
		props, err := taglib.ReadProperties(path)
		if err != nil {
			return err
		}
		front, err := readFront(path, props)
		if err != nil {
			return err
		}
		if front.Digest != "" {
			actual["ARTWORK"] = []string{front.Digest}
		}
	}
	for _, change := range item.Changes {
		if !slices.Equal(change.After, actual[change.Field]) {
			return taglib.ErrSavingFile
		}
		prepared.pending.Written[change.Field] = actual[change.Field]
	}
	return nil
}

func (service *Service) prepareCopy(ctx context.Context, prepared *preparedFile) error {
	item, opened, job := prepared.item, prepared.opened, &prepared.pending
	file, err := regularAt(opened.dir, job.Temp, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}
	defer file.Close()
	if err = copyAudio(ctx, file, opened.file, item.size); err != nil {
		return err
	}
	if err = service.modify(prepared, file); err != nil {
		return err
	}
	if err = preserveMode(file, opened.info); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	observation, err := service.parse(file, item.RelativePath)
	if err != nil {
		return err
	}
	fingerprint := observation.ContentFingerprint
	if fingerprint == "" {
		fingerprint, err = parser.ContentFingerprintOf(ctx, filepath.Ext(item.RelativePath), file, info.Size())
		if err != nil {
			return err
		}
	}
	if fingerprint == "" || fingerprint != item.fingerprint {
		return fs.ErrInvalid
	}
	job.Observation, err = library.WritebackObservation(observation)
	if err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = opened.dir.Sync(); err != nil {
		return err
	}
	job.NewSize, job.NewNS = info.Size(), info.ModTime().UnixNano()
	stat := info.Sys().(*syscall.Stat_t)
	job.Device, job.Inode = uint64(stat.Dev), stat.Ino
	for _, change := range item.Changes {
		job.ChangedFields = append(job.ChangedFields, change.Field)
	}
	result, err := service.db.ExecContext(ctx, `UPDATE tag_writeback_files SET pending=$3,updated_at=now()
	 WHERE root_id=$1 AND relative_path=$2 AND state='writing' AND pending->>'Temp'=$4`, item.RootID, item.RelativePath, job, job.Temp)
	if err != nil {
		return err
	}
	return requireOne(result)
}

func (prepared *preparedFile) replace() error {
	item, opened, job := prepared.item, prepared.opened, &prepared.pending
	current, err := openSource(item.base, item.RelativePath)
	if err != nil {
		return err
	}
	defer current.close()
	if !os.SameFile(current.info, opened.info) || current.info.Size() != job.OldSize || current.info.ModTime().UnixNano() != job.OldNS {
		return errSourceChanged
	}
	temp, err := regularAt(current.dir, job.Temp, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer temp.Close()
	info, err := temp.Stat()
	if err != nil {
		return err
	}
	if !job.matches(info) {
		return errSourceChanged
	}
	dir := int(current.dir.Fd())
	if err = unix.Renameat(dir, job.Temp, dir, filepath.Base(item.RelativePath)); err != nil {
		return err
	}
	prepared.published = true
	return nil
}

func (job pending) matches(info fs.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return uint64(stat.Dev) == job.Device && stat.Ino == job.Inode && info.Size() == job.NewSize && info.ModTime().UnixNano() == job.NewNS
}
