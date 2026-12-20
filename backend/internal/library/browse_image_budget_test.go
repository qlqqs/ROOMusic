package library

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

// 超出解码像素预算的图片仍按浏览文件的原有错误返回。
func TestReadLibraryImageRejectsImagesAboveThePixelBudget(t *testing.T) {
	for _, thumbnail := range []bool{false, true} {
		_, err := readLibraryImage(t.Context(), "root", "folder.png", "folder", bytes.NewReader(oversizedPNG(t, 4097, 4096)), 256, thumbnail)
		if !errors.Is(err, ErrInvalidLibraryFile) {
			t.Fatalf("缩略图 %v：超出预算得到 %v，期望 ErrInvalidLibraryFile", thumbnail, err)
		}
	}
}

// oversizedPNG 返回 IHDR 声明为 width×height 的 PNG，只有文件头可信，像素数据不足以完整解码。
func oversizedPNG(t *testing.T, width, height uint32) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	binary.BigEndian.PutUint32(data[16:], width)
	binary.BigEndian.PutUint32(data[20:], height)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}
