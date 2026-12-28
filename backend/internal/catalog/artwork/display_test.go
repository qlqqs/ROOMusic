package artwork

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestDisplayKeepsTheOriginalWhenAThumbnailWouldLookDifferent(t *testing.T) {
	photo := encodeJPEG(t, gradient(300, 200, false))
	opaque, translucent := color.NRGBA{R: 200, G: 80, B: 40, A: 255}, color.NRGBA{R: 200, G: 80, B: 40, A: 90}
	extended := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x10\x00\x00\x00"), 43, 1, 0, 199, 0, 0)
	for _, tc := range []struct {
		name, key, mime string
		data            []byte
		original        bool
	}{
		{"GIF", "ab.gif", "image/gif", encodeGIF(t, gradient(300, 200, false)), true},
		{"带透明的无损 WebP", "ab.webp", "image/webp", solidWebP(300, 200, translucent), true},
		{"带透明标志的扩展 WebP", "ab.webp", "image/webp", extended, true},
		{"不透明的 WebP", "ab.webp", "image/webp", solidWebP(300, 200, opaque), false},
		{"方向 6 的 JPEG（小端）", "ab.jpeg", "image/jpeg", withOrientation(photo, binary.LittleEndian, 6, false), true},
		{"方向 3 的 JPEG（大端）", "ab.jpeg", "image/jpeg", withOrientation(photo, binary.BigEndian, 3, false), true},
		{"JFIF 段之后的方向 8", "ab.jpeg", "image/jpeg", withOrientation(photo, binary.BigEndian, 8, true), true},
		{"方向 1 的 JPEG", "ab.jpeg", "image/jpeg", withOrientation(photo, binary.LittleEndian, 1, true), false},
		{"没有 EXIF 的 JPEG", "ab.jpeg", "image/jpeg", photo, false},
		{"透明 PNG", "ab.png", "image/png", encodePNG(t, gradient(300, 200, true)), false},
		{"超出解码预算的 PNG", "ab.png", "image/png", oversizedPNG(t, 4097, 4096), true},
		{"损坏的 JPEG", "ab.jpeg", "image/jpeg", []byte("\xff\xd8\xff\xdbbroken"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			resource := store.putOriginal(t, tc.key, tc.mime, tc.data)
			mime, data, err := store.Display(t.Context(), resource, 64)
			if err != nil {
				t.Fatal(err)
			}
			if tc.original {
				if mime != tc.mime || !bytes.Equal(data, tc.data) {
					t.Fatalf("得到 %s %d 字节，期望原图 %s %d 字节", mime, len(data), tc.mime, len(tc.data))
				}
				if fileExists(t, store.thumbnails) {
					t.Error("返回原图时仍生成了缩略图")
				}
				return
			}
			scaled, format, err := image.Decode(bytes.NewReader(data))
			if err != nil || mime != "image/"+format || scaled.Bounds().Dx() != 64 || scaled.Bounds().Dy() != 42 {
				t.Fatalf("期望 64×42 的缩略图，得到 %s %s（%v）", mime, format, err)
			}
			_, thumbnail, err := store.Thumbnail(t.Context(), resource, 64)
			if err != nil || !bytes.Equal(data, thumbnail) {
				t.Errorf("网页与 Subsonic 的缩略图不同：%v", err)
			}
		})
	}
}

func TestDisplayReportsAMissingOriginal(t *testing.T) {
	store := newTestStore(t)
	for _, mime := range []string{"image/gif", "image/jpeg", "image/png", "image/webp"} {
		if _, _, err := store.Display(t.Context(), Resource{ID: "missing", MIMEType: mime}, 64); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s 原图不存在时得到 %v", mime, err)
		}
	}
}

// bytesRead 返回进程到目前为止经 read 系统调用读到的字节数。
func bytesRead(t *testing.T) int64 {
	t.Helper()
	data, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Skipf("系统没有按进程统计的读取字节数：%v", err)
	}
	line, _, _ := strings.Cut(strings.TrimPrefix(string(data), "rchar: "), "\n")
	count, err := strconv.ParseInt(line, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return count
}

// 是否给原图每次 200 都要判断，只能读文件开头，不能把几 MB 的原图读一遍。
func TestDisplayDecidesFromTheFileHeader(t *testing.T) {
	const padding = 2 << 20
	photo := encodeJPEG(t, gradient(300, 200, false))
	for _, tc := range []struct {
		key, mime string
		data      []byte
		original  bool
	}{
		{"ab.jpeg", "image/jpeg", withOrientation(photo, binary.LittleEndian, 6, false), true},
		{"cd.jpeg", "image/jpeg", photo, false},
		{"ef.webp", "image/webp", solidWebP(300, 200, color.NRGBA{R: 200, A: 90}), true},
		{"0a.webp", "image/webp", solidWebP(300, 200, color.NRGBA{R: 200, A: 255}), false},
	} {
		store := newTestStore(t)
		resource := store.putOriginal(t, tc.key, tc.mime, append(tc.data, make([]byte, padding)...))
		before := bytesRead(t)
		original, err := store.needsOriginal(resource)
		read := bytesRead(t) - before
		if err != nil || original != tc.original {
			t.Errorf("%s：needsOriginal = %v（%v），期望 %v", tc.key, original, err, tc.original)
		}
		// 余量留给统计文件自身和运行时唤醒的几百字节。
		if read < 1 || read > displayHeaderSize+2<<10 {
			t.Errorf("%s：判断读了 %d 字节，期望不超过开头的 %d 字节", tc.key, read, displayHeaderSize)
		}
	}
}
