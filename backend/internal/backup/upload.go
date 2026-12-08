package backup

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// MaxChunkSize 与音乐上传的单块上限一致，允许沿用反向代理设置。
const MaxChunkSize = 32 << 20
const uploadTimeout = 30 * time.Minute

type Upload struct {
	ID        string `json:"id"`
	ChunkSize int    `json:"chunk_size"`
}

type uploadSession struct {
	id           string
	file         *os.File
	size, offset int64
	expires      time.Time
	timer        *time.Timer
	writing      bool
}

func (s *Service) StartUpload(size int64) (Upload, error) {
	if size <= 0 {
		return Upload{}, failure("upload", "invalid_input")
	}
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	s.expireUpload()
	if s.upload != nil {
		return Upload{}, failure("upload", "backup_upload_busy")
	}
	if s.settings.CreateDirectory && os.MkdirAll(s.settings.Directory, 0700) != nil {
		return Upload{}, ErrNotWritable
	}
	var stat unix.Statfs_t
	if unix.Statfs(s.settings.Directory, &stat) != nil {
		return Upload{}, ErrNotWritable
	}
	// 向上取整为块数，避免声明大小或磁盘容量乘加时溢出。
	if uint64((size-1)/int64(stat.Bsize)+1) > stat.Bavail {
		return Upload{}, failure("upload", "insufficient_storage")
	}
	id := rand.Text()
	path := filepath.Join(s.settings.Directory, ".roomusic-upload-"+id+".partial.dump")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return Upload{}, uploadWriteError(err)
	}
	s.upload = &uploadSession{id: id, file: f, size: size}
	s.refreshUpload()
	return Upload{ID: id, ChunkSize: MaxChunkSize}, nil
}

func uploadWriteError(err error) error {
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
		return failure("upload", "insufficient_storage")
	}
	return ErrNotWritable
}

func (s *Service) refreshUpload() {
	u := s.upload
	if u.timer != nil {
		u.timer.Stop()
	}
	u.expires = s.now().Add(uploadTimeout)
	u.timer = time.AfterFunc(uploadTimeout, func() {
		s.uploadMu.Lock()
		defer s.uploadMu.Unlock()
		if s.upload == u {
			s.expireUpload()
		}
	})
}
func (s *Service) expireUpload() {
	if s.upload != nil && !s.now().Before(s.upload.expires) {
		s.removeUpload()
	}
}
func (s *Service) removeUpload() {
	u := s.upload
	u.timer.Stop()
	u.file.Close()
	os.Remove(u.file.Name())
	s.upload = nil
}
func (s *Service) findUpload(id string) (*uploadSession, error) {
	s.expireUpload()
	if s.upload == nil || s.upload.id != id {
		return nil, failure("upload", "backup_upload_not_found")
	}
	return s.upload, nil
}

func (s *Service) WriteUploadChunk(id string, offset int64, body io.Reader) error {
	s.uploadMu.Lock()
	u, err := s.findUpload(id)
	if err != nil {
		s.uploadMu.Unlock()
		return err
	}
	if u.offset != offset || u.writing {
		s.uploadMu.Unlock()
		return failure("upload", "offset_mismatch")
	}
	u.writing = true
	s.uploadMu.Unlock()
	// 在锁外接收完整分块，断线后客户端可以从原偏移重试，取消和过期也能立即释放文件。
	data, readErr := io.ReadAll(io.LimitReader(body, MaxChunkSize+1))
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	u.writing = false
	if _, err = s.findUpload(id); err != nil {
		return err
	}
	if len(data) > MaxChunkSize {
		return failure("upload", "chunk_too_large")
	}
	if readErr != nil {
		return readErr
	}
	if len(data) == 0 || int64(len(data)) > u.size-u.offset {
		return failure("upload", "invalid_input")
	}
	if _, err = u.file.WriteAt(data, u.offset); err != nil {
		s.removeUpload()
		return uploadWriteError(err)
	}
	u.offset += int64(len(data))
	s.refreshUpload()
	return nil
}

func (s *Service) CompleteUpload(ctx context.Context, id string) (File, error) {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	u, err := s.findUpload(id)
	if err != nil {
		return File{}, err
	}
	if u.writing || u.offset != u.size {
		return File{}, failure("upload", "upload_incomplete")
	}
	defer s.removeUpload()
	r := RestoreSession{service: s, file: u.file}
	if err = r.inspect(ctx, "", true); err != nil {
		return File{}, err
	}
	now := s.now()
	if err = os.Chtimes(u.file.Name(), now, now); err != nil {
		return File{}, uploadWriteError(err)
	}
	file, err := s.publish(ctx, u.file, SourceUploaded, 0)
	if err != nil {
		return File{}, err
	}
	s.retain(file.Name)
	return file, nil
}

func (s *Service) CancelUpload(id string) error {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	if _, err := s.findUpload(id); err != nil {
		return err
	}
	s.removeUpload()
	return nil
}
