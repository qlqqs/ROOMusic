package artwork

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// newTestStore 返回数据目录在临时目录里的存储。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	store := NewStore(t.TempDir())
	if err := os.MkdirAll(store.directory, 0o750); err != nil {
		t.Fatal(err)
	}
	return store
}

func (s *Store) putOriginal(t *testing.T, key, mime string, data []byte) Resource {
	t.Helper()
	writeTestFile(t, filepath.Join(s.directory, key), data)
	return Resource{ID: key, MIMEType: mime}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o640); err != nil {
		t.Fatal(err)
	}
}

func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

// gradient 是有内容变化的合成图，缩放算法或步骤不同时字节也会不同；transparent 时左半边透明。
func gradient(width, height int, transparent bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			alpha := uint8(255)
			if transparent && x < width/2 {
				alpha = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 255 / width), G: uint8(y * 255 / height), B: uint8((x + y) % 256), A: alpha})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeGIF(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// solidWebP 是单色的无损 WebP：标准库没有 WebP 编码器，单色图的五组编码各只有一个符号，像素不占位。
func solidWebP(width, height int, fill color.NRGBA) []byte {
	var stream []byte
	var used int
	write := func(value uint32, bits int) {
		for i := range bits {
			if used%8 == 0 {
				stream = append(stream, 0)
			}
			stream[used/8] |= byte(value>>i&1) << (used % 8)
			used++
		}
	}
	write(0x2f, 8)
	write(uint32(width-1), 14)
	write(uint32(height-1), 14)
	if fill.A < 255 {
		write(1, 1)
	} else {
		write(0, 1)
	}
	write(0, 3) // 版本
	write(0, 3) // 没有变换、颜色缓存与分块编码
	for _, symbol := range []uint8{fill.G, fill.R, fill.B, fill.A, 0} {
		write(1, 1) // 简单编码
		write(0, 1) // 一个符号
		write(1, 1) // 符号占 8 位
		write(uint32(symbol), 8)
	}
	if len(stream)%2 == 1 {
		stream = append(stream, 0)
	}
	data := []byte("RIFF\x00\x00\x00\x00WEBPVP8L\x00\x00\x00\x00")
	binary.LittleEndian.PutUint32(data[4:], uint32(12+len(stream)))
	binary.LittleEndian.PutUint32(data[16:], uint32(len(stream)))
	return append(data, stream...)
}

// withOrientation 在 JPEG 开头插入只含方向一项的 EXIF 段，jfif 为真时前面另有一个 JFIF 段。
func withOrientation(data []byte, order binary.AppendByteOrder, orientation uint16, jfif bool) []byte {
	mark := "II"
	if order.String() == binary.BigEndian.String() {
		mark = "MM"
	}
	tiff := order.AppendUint32(order.AppendUint16([]byte(mark), 42), 8)
	tiff = order.AppendUint16(tiff, 1)
	tiff = order.AppendUint32(order.AppendUint16(order.AppendUint16(tiff, 0x0112), 3), 1)
	tiff = order.AppendUint16(order.AppendUint16(tiff, orientation), 0)
	tiff = order.AppendUint32(tiff, 0)
	result := []byte{0xff, 0xd8}
	if jfif {
		result = append(result, "\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"...)
	}
	result = append(result, 0xff, 0xe1)
	result = binary.BigEndian.AppendUint16(result, uint16(2+6+len(tiff)))
	result = append(append(result, "Exif\x00\x00"...), tiff...)
	return append(result, data[2:]...)
}

// oversizedPNG 返回 IHDR 声明为 width×height 的 PNG，只有文件头可信，像素数据不足以完整解码。
func oversizedPNG(t *testing.T, width, height uint32) []byte {
	t.Helper()
	data := encodePNG(t, image.NewGray(image.Rect(0, 0, 1, 1)))
	binary.BigEndian.PutUint32(data[16:], width)
	binary.BigEndian.PutUint32(data[20:], height)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}
