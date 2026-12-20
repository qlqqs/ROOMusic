package tagwriteback

import (
	"context"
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
	Tags       tags
	Front      picture
	Wave       string
	APE, ID3v1 []byte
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
	Metadata       string
}

type preparedFile struct {
	item        *source
	opened      *openedFile
	original    snapshot
	cover       string
	pending     pending
	started     bool
	published   bool
	size, ns    int64
	observation map[string]any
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

func (service *Service) originalObservation(prepared *preparedFile, raw []byte) (map[string]any, error) {
	item, opened := prepared.item, prepared.opened
	var err error
	var observation parser.AudioObservation
	if raw == nil {
		observation, err = service.parse(opened.file, item)
	} else {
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

func (service *Service) snapshotFile(ctx context.Context, prepared *preparedFile, prior priorFile) error {
	item, opened := prepared.item, prepared.opened
	job := &prepared.pending
	job.Temp = tempPrefix + uuid.New()
	job.OldSize, job.OldNS = opened.info.Size(), opened.info.ModTime().UnixNano()
	if item.fingerprint == "" {
		fingerprint, err := parser.ContentFingerprintOf(ctx, filepath.Ext(item.RelativePath), opened.file, item.size)
		if err != nil {
			return err
		}
		if fingerprint == "" {
			return fs.ErrInvalid
		}
		item.fingerprint = fingerprint
	}
	if item.state == "done" {
		metadata, err := metadataDigest(opened.file, opened.format, item.size)
		if err != nil {
			return err
		}
		if prior.fingerprint != item.fingerprint || metadata != prior.metadata {
			return errSuperseded
		}
		prepared.cover = prior.cover
		if err = json.Unmarshal(prior.original, &prepared.original); err != nil {
			return err
		}
		if err = json.Unmarshal(prior.written, &job.Written); err != nil {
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
		return nil
	}
	observation, err := service.originalObservation(prepared, prior.observation)
	if err != nil {
		return err
	}
	prepared.original = snapshot{Tags: opened.current, Front: opened.front}
	prepared.observation = observation
	if opened.format == "mpeg" {
		if err = prepared.original.captureTails(opened.file, item.size); err != nil {
			return err
		}
	}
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
	return nil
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
	if prepared.pending.Restore && opened.format == "mpeg" {
		if err := prepared.original.restoreTails(file); err != nil {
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
	file, err := library.OpenRegularAt(opened.dir, job.Temp, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL)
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
	info, err := file.Stat()
	if err != nil {
		return err
	}
	observation, err := service.parse(file, item)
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
	if opened.format == "flac" || opened.format == "ape" {
		before, err := parser.WritebackFrameDigest(ctx, opened.format, opened.file, item.size)
		if err != nil {
			return err
		}
		after, err := parser.WritebackFrameDigest(ctx, opened.format, file, info.Size())
		if err != nil {
			return err
		}
		if before == "" || before != after {
			return fs.ErrInvalid
		}
	}
	job.Metadata, err = metadataDigest(file, opened.format, info.Size())
	if err != nil {
		return err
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
	return nil
}

func (prepared *preparedFile) replace() error {
	item, opened, job := prepared.item, prepared.opened, &prepared.pending
	current, err := openSource(item.base, item.RelativePath)
	if err != nil {
		return err
	}
	defer current.close()
	if hardLinked(current.info) {
		return errHardLinked
	}
	if !os.SameFile(current.info, opened.info) || !job.matchesOriginal(current.info) {
		return errSourceChanged
	}
	marker, err := job.markerName()
	if err != nil {
		return err
	}
	temp, err := job.openCopy(current.dir, job.Temp)
	if err != nil {
		return err
	}
	defer temp.Close()
	dir := int(current.dir.Fd())
	if err = unix.Renameat2(dir, job.Temp, dir, marker, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	prepared.started = true
	if err = current.dir.Sync(); err != nil {
		return err
	}
	err = prepared.writeBack(current.dir, current.info, temp, marker, false)
	if errors.Is(err, errSourceChanged) || errors.Is(err, errHardLinked) {
		// 重新打开时目标已变化，尚未写入，不能让对账把副本写到新目标。
		if removeErr := removeMarker(current.dir, marker); removeErr != nil {
			return errors.Join(err, removeErr)
		}
		prepared.started = false
	}
	return err
}

func (prepared *preparedFile) writeBack(dir *os.File, expected fs.FileInfo, copyFile *os.File, marker string, recovering bool) error {
	dest, err := library.OpenRegularAt(dir, filepath.Base(prepared.item.RelativePath), unix.O_RDWR)
	if err != nil {
		return err
	}
	defer dest.Close()
	info, err := dest.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, expected) || info.Size() != expected.Size() || !info.ModTime().Equal(expected.ModTime()) {
		return errSourceChanged
	}
	// 中断后新增的硬链接也指向可能只写了一部分的原件，恢复时需补完。
	if !recovering && hardLinked(info) {
		return errHardLinked
	}
	if err = writeBlocks(dest, copyFile, prepared.pending.NewSize); err != nil {
		return err
	}
	info, err = dest.Stat()
	if err != nil {
		return err
	}
	prepared.markPublished(info)
	return removeMarker(dir, marker)
}

func (prepared *preparedFile) markPublished(info fs.FileInfo) {
	prepared.size, prepared.ns = info.Size(), info.ModTime().UnixNano()
	prepared.published = true
}

func (job pending) matchesOriginal(info fs.FileInfo) bool {
	return info.Size() == job.OldSize && info.ModTime().UnixNano() == job.OldNS
}

func (job pending) matches(info fs.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return uint64(stat.Dev) == job.Device && stat.Ino == job.Inode && info.Size() == job.NewSize && info.ModTime().UnixNano() == job.NewNS
}
