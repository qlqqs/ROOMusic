package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/imagefit"
)

// 超出解码像素预算的封面在缩放时返回原有的 ErrUndecodable（客户端收到通用错误），不写缩放缓存。
func TestScaledCoverRejectsImagesAboveThePixelBudget(t *testing.T) {
	data := oversizedPNG(t, 4097, 4096)
	cache := t.TempDir()
	h := &Handlers{browse: Browse{DataDirectory: cache, ReadArtwork: func(context.Context, string, bool) (string, []byte, error) {
		return "image/png", data, nil
	}}}
	_, err := h.scaledCover(httptest.NewRequest("GET", "/rest/getCoverArt", nil), "cover", "cover-300", 300)
	if !errors.Is(err, imagefit.ErrUndecodable) {
		t.Fatalf("超出预算得到 %v，期望 ErrUndecodable", err)
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 0 {
		t.Fatalf("失败的缩放写入了缓存：%v", entries)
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
