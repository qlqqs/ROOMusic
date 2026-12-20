package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
	"io"

	"github.com/qlqq/roomusic/backend/internal/platform/imagefit"
)

// LibraryImage 的尺寸、格式与哈希来自原图，MIME 与 Data 是供本次请求使用的小图。
type LibraryImage struct {
	RootID   string `json:"root_id"`
	Path     string `json:"path"`
	Source   string `json:"source"`
	Format   string `json:"format"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	SHA256   string `json:"sha256"`
	Attached bool   `json:"attached"`
	Note     string `json:"note,omitempty"`
	MIME     string `json:"-"`
	Data     []byte `json:"-"`
}

func readLibraryImage(ctx context.Context, rootID, path, source string, r io.ReadSeeker, limit int, thumbnail bool) (*LibraryImage, error) {
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return nil, ErrInvalidLibraryFile
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var input io.Reader = r
	hash := sha256.New()
	if !thumbnail {
		input = io.TeeReader(r, hash)
	}
	var mime string
	var data []byte
	err = imagefit.Decode(ctx, input, cfg, func(src image.Image) (err error) {
		mime, data, err = imagefit.Encode(src, limit, true)
		return err
	})
	if errors.Is(err, imagefit.ErrUndecodable) {
		return nil, ErrInvalidLibraryFile
	}
	if err != nil {
		return nil, err
	}
	out := &LibraryImage{RootID: rootID, Path: path, Source: source, Format: format, Width: cfg.Width, Height: cfg.Height, MIME: mime, Data: data}
	if !thumbnail {
		if _, err := io.Copy(hash, r); err != nil {
			return nil, err
		}
		out.SHA256 = hex.EncodeToString(hash.Sum(nil)[:16])
	}
	return out, nil
}

// LibraryThumbnail 使用与文件工具相同的安全句柄及解析器查找原图。
func (s *Service) LibraryThumbnail(ctx context.Context, rootID, path string) (*LibraryImage, error) {
	file, err := s.readLibraryFile(ctx, rootID, path, 256, true)
	if err != nil {
		return nil, err
	}
	if file.Image == nil {
		return nil, ErrLibraryPathNotFound
	}
	return file.Image, nil
}

// ReadArtworkAttachment 从已校验的普通文件句柄读取原图，限制读取量也覆盖打开后文件变大的情况。
func ReadArtworkAttachment(ctx context.Context, tx *sql.Tx, rootID, path string) ([]byte, error) {
	file, size, err := openBrowseFile(ctx, tx, rootID, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const limit = 16 << 20
	if size > limit {
		return nil, ErrLibraryFileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(data) > limit {
		return nil, ErrLibraryFileTooLarge
	}
	return data, err
}
