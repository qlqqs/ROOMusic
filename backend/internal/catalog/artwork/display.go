package artwork

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/qlqq/roomusic/backend/internal/platform/imagefit"
)

// displayHeaderSize 足够覆盖 WebP 的特性位和 JPEG 开头的 EXIF 方向。
const displayHeaderSize = 4 << 10

// Display 返回网页上按 size 档显示的图片。缩略图不带动画和 EXIF 方向，除 PNG 外也不带透明；
// 靠这些才能正确显示的图，以及解码不了的图，仍返回原图，看起来与原图一致。
func (s *Store) Display(ctx context.Context, resource Resource, size int) (string, []byte, error) {
	original, err := s.needsOriginal(resource)
	if err != nil {
		return "", nil, err
	}
	if !original {
		mime, data, err := s.Thumbnail(ctx, resource, size)
		if !errors.Is(err, imagefit.ErrUndecodable) {
			return mime, data, err
		}
	}
	data, err := s.Read(resource)
	return resource.MIMEType, data, err
}

func (s *Store) needsOriginal(resource Resource) (bool, error) {
	switch resource.MIMEType {
	case "image/gif":
		return true, nil
	case "image/jpeg", "image/webp":
	default:
		return false, nil
	}
	file, err := os.Open(filepath.Join(s.directory, resource.ID))
	if err != nil {
		return false, err
	}
	defer file.Close()
	head, err := io.ReadAll(io.LimitReader(file, displayHeaderSize))
	if err != nil {
		return false, err
	}
	if resource.MIMEType == "image/webp" {
		return webpHasAlpha(head), nil
	}
	return jpegOrientation(head) > 1, nil
}

func webpHasAlpha(head []byte) bool {
	if len(head) < 25 {
		return false
	}
	switch string(head[12:16]) {
	case "VP8X":
		return head[20]&0x10 != 0
	case "VP8L":
		return head[24]&0x10 != 0
	}
	return false
}

// jpegOrientation 返回 EXIF 方向（1 是正向，2–8 要翻转或旋转），没有记录时为 1。
func jpegOrientation(head []byte) uint16 {
	for offset := 2; offset+4 <= len(head) && head[offset] == 0xff && head[offset+1] != 0xda; {
		length := int(binary.BigEndian.Uint16(head[offset+2:]))
		if length < 2 {
			break
		}
		segment := head[offset+4 : max(offset+4, min(len(head), offset+2+length))]
		if head[offset+1] == 0xe1 && len(segment) >= 14 && string(segment[:6]) == "Exif\x00\x00" {
			return tiffOrientation(segment[6:])
		}
		offset += 2 + length
	}
	return 1
}

func tiffOrientation(data []byte) uint16 {
	var order binary.ByteOrder = binary.LittleEndian
	if data[0] == 'M' {
		order = binary.BigEndian
	}
	directory := int(order.Uint32(data[4:]))
	if directory+2 > len(data) {
		return 1
	}
	entry := directory + 2
	for range order.Uint16(data[directory:]) {
		if entry+12 > len(data) {
			break
		}
		if order.Uint16(data[entry:]) == 0x0112 {
			return order.Uint16(data[entry+8:])
		}
		entry += 12
	}
	return 1
}
