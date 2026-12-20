package curation

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/operations"
)

// 超出解码像素预算的封面仍按整理接口原有的 invalid_input 返回。
func TestDecodeCoverRejectsImagesAboveThePixelBudget(t *testing.T) {
	_, err := decodeCover(t.Context(), oversizedPNG(t, 4097, 4096), nil)
	var failure *operations.Failure
	if !errors.As(err, &failure) || failure.Class != operations.ClassInvalid || failure.Code != "invalid_input" {
		t.Fatalf("超出预算得到 %v，期望 invalid_input", err)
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
