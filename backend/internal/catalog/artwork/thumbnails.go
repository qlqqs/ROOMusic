package artwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/platform/imagefit"
)

// thumbnailSizes 是缩略图的档位（最长边像素），网页接口与 Subsonic 共用。
var thumbnailSizes = [...]int{64, 128, 256, 512, 1024}

var thumbnailFormats = [...]struct{ ext, mime string }{{".jpg", "image/jpeg"}, {".png", "image/png"}}

const thumbnailTempPrefix = ".cover-"

// ThumbnailSize 把请求的边长归到不小于它的最近一档，超过最大档时取最大档。
func ThumbnailSize(size int) int {
	for _, bucket := range thumbnailSizes {
		if size <= bucket {
			return bucket
		}
	}
	return thumbnailSizes[len(thumbnailSizes)-1]
}

// ThumbnailTag 标识一个资源的一档缩略图，用作缓存文件名和 HTTP 强校验值。
func ThumbnailTag(resourceID string, size int) string {
	return resourceID + "-" + strconv.Itoa(size)
}

// thumbnailPath 按键的前两位分目录，几十万张封面不会挤在一个目录里。
func (s *Store) thumbnailPath(key string, size int, ext string) string {
	return filepath.Join(s.thumbnails, key[:2], ThumbnailTag(key, size)+ext)
}

type thumbnail struct {
	mime string
	data []byte
}

// Thumbnail 返回最长边不超过 size（ThumbnailSize 的一档）的图片，先读磁盘缓存，没有再由原图生成；原图不大于这一档时返回原图。
// 原图是带透明的 PNG 时输出 PNG，其余输出 JPEG。原图超出解码预算或无法解码时返回 imagefit.ErrUndecodable。
func (s *Store) Thumbnail(ctx context.Context, resource Resource, size int) (string, []byte, error) {
	for {
		value, err, _ := s.flights.Do(ThumbnailTag(resource.ID, size), func() (any, error) {
			return s.loadThumbnail(ctx, resource, size)
		})
		if err == nil {
			result := value.(thumbnail)
			return result.mime, result.data, nil
		}
		// 并发请求共用发起者的一次生成；发起者中途断开时，还在等的请求重新来过。
		if ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			continue
		}
		return "", nil, err
	}
}

func (s *Store) loadThumbnail(ctx context.Context, resource Resource, size int) (thumbnail, error) {
	for _, format := range thumbnailFormats {
		data, err := os.ReadFile(s.thumbnailPath(resource.ID, size, format.ext))
		if err == nil {
			return thumbnail{format.mime, data}, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return thumbnail{}, err
		}
	}
	data, err := s.Read(resource)
	if err != nil {
		return thumbnail{}, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return thumbnail{}, fmt.Errorf("%w: %w", imagefit.ErrUndecodable, err)
	}
	if max(cfg.Width, cfg.Height) <= size {
		return thumbnail{resource.MIMEType, data}, nil
	}
	var scaled thumbnail
	err = imagefit.Decode(ctx, bytes.NewReader(data), cfg, func(src image.Image) (err error) {
		scaled.mime, scaled.data, err = imagefit.Encode(src, size, resource.MIMEType == "image/png")
		return err
	})
	if err != nil {
		return thumbnail{}, err
	}
	return scaled, s.saveThumbnail(resource.ID, size, scaled)
}

func (s *Store) saveThumbnail(key string, size int, scaled thumbnail) error {
	ext := ".jpg"
	if scaled.mime == "image/png" {
		ext = ".png"
	}
	path := s.thumbnailPath(key, size, ext)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), thumbnailTempPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(scaled.data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (s *Store) removeThumbnails(key string) error {
	for _, size := range thumbnailSizes {
		for _, format := range thumbnailFormats {
			if err := os.Remove(s.thumbnailPath(key, size, format.ext)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
