package dsdio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/playback/dsdio"
	"github.com/qlqq/roomusic/backend/internal/playback/dsdio/dst"
	"github.com/qlqq/roomusic/backend/internal/playback/dsdio/dst/dsttest"
)

func dstFile(t *testing.T, f dsttest.Format, count int, options dsttest.DFFOptions) ([]byte, []byte) {
	t.Helper()
	raw, err := dsttest.SineDSD(f, count)
	if err != nil {
		t.Fatal(err)
	}
	file, err := dsttest.DSTDFF(f, raw, options)
	if err != nil {
		t.Fatal(err)
	}
	return file, raw
}

func fieldAt(t *testing.T, file []byte, marker string) int {
	t.Helper()
	i := bytes.Index(file, []byte(marker))
	if i < 0 {
		t.Fatalf("夹具中缺少 %q", marker)
	}
	return i
}

func readChannels(t *testing.T, r *dsdio.Reader, channels, n int) [][]byte {
	t.Helper()
	out := make([][]byte, channels)
	for ch := range out {
		out[ch] = make([]byte, n)
	}
	if got, err := r.Read(out); err != nil || got != n {
		t.Fatalf("读取 %d 帧得到 %d，%v", n, got, err)
	}
	return out
}

func TestDSTProbeAndRead(t *testing.T) {
	f := dsttest.Format{Channels: 6, SampleRate: 44100 * 64}
	const frames = 3
	file, dsd := dstFile(t, f, frames, dsttest.DFFOptions{Index: true, CRC: true})
	raw, err := dsttest.RawDFF(f, dsd, dsttest.Tags{})
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{file, raw} {
		i := fieldAt(t, data, "MLFTMRGTC   LFE LS  RS  ")
		copy(data[i:], "LFE RS  MLFTC   LS  MRGT")
	}
	reader, l := readerTestOpen(t, file)
	start := fieldAt(t, file, "FRTE")
	index := fieldAt(t, file, "DSTI")
	if l.Encoding != dsdio.EncodingDST || l.DSTFrames != frames || l.Samples != uint64(frames*f.FrameBytes()*8) ||
		l.DataStart != int64(start) || l.DataEnd != int64(index) || l.DSTIndex != (dsdio.Chunk{ID: "DSTI", Start: int64(index + 12), End: int64(len(file))}) ||
		l.Mask != 0x3f || l.BitOrder != dsdio.MSBFirst || l.Channels != f.Channels || l.Rate != f.SampleRate {
		t.Fatalf("DST 布局错误：%+v", l)
	}
	plain, _ := readerTestOpen(t, raw)
	got := readChannels(t, reader, 6, int(l.ByteFrames()))
	want := readChannels(t, plain, 6, int(l.ByteFrames()))
	for ch, stored := range []int{2, 5, 3, 0, 4, 1} {
		if !bytes.Equal(got[ch], want[ch]) {
			t.Fatalf("重排后声道 %d 与普通 DFF 不同", ch)
		}
		for i, b := range got[ch] {
			if b != dsd[i*6+stored] {
				t.Fatalf("声道 %d 位置 %d 的顺序错误", ch, i)
			}
		}
	}
	n := f.FrameBytes()
	for _, pos := range []int{2*n + 13, n - 7, 0} {
		if err := reader.SeekByteFrame(int64(pos)); err != nil {
			t.Fatal(err)
		}
		got := readChannels(t, reader, 6, 31)
		for ch := range got {
			if !bytes.Equal(got[ch], want[ch][pos:pos+31]) {
				t.Fatalf("定位到 %d 后声道 %d 不符", pos, ch)
			}
		}
	}
	if err := reader.SeekByteFrame(l.ByteFrames()); err != nil {
		t.Fatal(err)
	}
	if n, err := reader.Read(got); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("定位到末尾得到 %d，%v", n, err)
	}
}

// 在有效索引上允许直接跳过中间帧。只要走顺序遍历就必需读取该帧的块头。
type unreadableFrameHeader struct {
	*bytes.Reader
	pos int64
}

func (s unreadableFrameHeader) ReadAt(p []byte, off int64) (int, error) {
	if off <= s.pos && s.pos < off+int64(len(p)) {
		return 0, errors.New("读取了应由索引跳过的中间帧")
	}
	return s.Reader.ReadAt(p, off)
}

func TestDSTIndexSeekAndFallback(t *testing.T) {
	f := dsttest.Format{Channels: 1, SampleRate: 44100 * 64}
	file, raw := dstFile(t, f, 3, dsttest.DFFOptions{Index: true, CRC: true})
	idx := fieldAt(t, file, "DSTI")
	entry := func(data []byte, i int) []byte { return data[idx+12+i*12 : idx+24+i*12] }
	// 用相邻的合法 DSTC 替换索引目标，保留真实 DSTF 供遍历回退。
	crcEntry := func(data []byte, i int) {
		e := entry(data, i)
		end := binary.BigEndian.Uint64(e) + uint64(binary.BigEndian.Uint32(e[8:]))
		crc := end + end%2
		if string(data[crc:crc+4]) != "DSTC" {
			t.Fatal("缺少相邻的 DSTC")
		}
		binary.BigEndian.PutUint64(e, crc+12)
		binary.BigEndian.PutUint32(e[8:], 4)
	}
	for _, name := range []string{"有效", "缺少索引", "项数不符", "偏移错位", "首帧块头", "末帧块头", "中间帧块头"} {
		t.Run(name, func(t *testing.T) {
			data := bytes.Clone(file)
			switch name {
			case "缺少索引":
				data = data[:idx]
			case "项数不符":
				data = data[:len(data)-12]
				binary.BigEndian.PutUint64(data[idx+4:], 24)
			case "偏移错位":
				e := entry(data, 1)
				binary.BigEndian.PutUint64(e, binary.BigEndian.Uint64(e)+1)
			case "首帧块头":
				crcEntry(data, 0)
			case "中间帧块头":
				crcEntry(data, 1)
			case "末帧块头":
				crcEntry(data, 2)
			}
			binary.BigEndian.PutUint64(data[4:], uint64(len(data)-12))
			reader, l := readerTestOpen(t, data)
			if name == "有效" {
				s := unreadableFrameHeader{bytes.NewReader(data), int64(binary.BigEndian.Uint64(entry(data, 1))) - 12}
				r, err := dsdio.NewReader(s, l)
				if err != nil {
					t.Fatal(err)
				}
				p := 2 * f.FrameBytes()
				if err := r.SeekByteFrame(int64(p)); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(readChannels(t, r, 1, 47)[0], raw[p:p+47]) {
					t.Fatal("使用索引跳转结果不符")
				}
			}
			for _, i := range []int{1, 2, 0} {
				p := i * f.FrameBytes()
				if err := reader.SeekByteFrame(int64(p)); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(readChannels(t, reader, 1, f.FrameBytes())[0], raw[p:p+f.FrameBytes()]) {
					t.Fatalf("帧 %d 不符", i)
				}
			}
		})
	}
}

func TestDSTContainerErrors(t *testing.T) {
	f := dsttest.Format{Channels: 1, SampleRate: 44100 * 64}
	file, _ := dstFile(t, f, 3, dsttest.DFFOptions{Frames: []dsttest.FrameOptions{{Uncompressed: true}}})
	frte := fieldAt(t, file, "FRTE")
	cmpr := fieldAt(t, file, "CMPR") + 12
	for _, tc := range []struct {
		name string
		edit func([]byte)
	}{
		{"帧率", func(d []byte) { binary.BigEndian.PutUint16(d[frte+16:], 74) }},
		{"DST块配DSD编码", func(d []byte) { copy(d[cmpr:], "DSD ") }},
		{"DSD块配DST编码", func(d []byte) { copy(d[frte-12:], "DSD ") }},
		{"未知压缩", func(d []byte) { copy(d[cmpr:], "TEST") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Clone(file)
			tc.edit(data)
			_, err := dsdio.Probe(bytes.NewReader(data), int64(len(data)))
			var unsupported *dsdio.UnsupportedEncodingError
			if err == nil || errors.As(err, &unsupported) != (tc.name == "未知压缩") {
				t.Fatalf("错误类型不符：%v", err)
			}
			if unsupported != nil && unsupported.Encoding != "TEST" {
				t.Fatalf("未知编码 %q", unsupported.Encoding)
			}
		})
	}
	t.Run("实际帧数不足", func(t *testing.T) {
		data := bytes.Clone(file)
		binary.BigEndian.PutUint32(data[frte+12:], 4)
		r, _ := readerTestOpen(t, data)
		out := [][]byte{make([]byte, 4*f.FrameBytes())}
		if n, err := r.Read(out); n != 3*f.FrameBytes() || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("读取 %d，%v", n, err)
		}
	})
	t.Run("帧负载超过上限", func(t *testing.T) {
		data := bytes.Clone(file)
		h := fieldAt(t, data, "DSTF")
		binary.BigEndian.PutUint64(data[h+4:], uint64(2*(f.FrameBytes()+1)+1))
		r, _ := readerTestOpen(t, data)
		if n, err := r.Read([][]byte{{0}}); n != 0 || !errors.Is(err, dst.ErrCorrupt) {
			t.Fatalf("读取 %d，%v", n, err)
		}
	})
}
