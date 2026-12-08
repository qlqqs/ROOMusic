package dsttest

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestFFmpegDST(t *testing.T) {
	ffmpeg := os.Getenv("ROOMUSIC_TEST_FFMPEG")
	if ffmpeg == "" {
		t.Skip("未设置 ROOMUSIC_TEST_FFMPEG")
	}
	longFilter := make([]int, 128)
	for i := range longFilter {
		longFilter[i] = (i*7)%17 - 8
	}
	longProbs := make([]int, 64)
	for i := range longProbs {
		longProbs[i] = 87 + (i*5)%40
	}

	for _, tc := range []struct {
		name               string
		channels, multiple int
		options            DFFOptions
	}{
		{"直接表_单抽头", 1, 64, DFFOptions{Frames: []FrameOptions{{
			Filters:       []Table{{Values: []int{-17}}},
			Probabilities: []Table{{Values: []int{1, 128, 98}}},
		}}}},
		{"Rice0_相同映射", 2, 64, DFFOptions{CRC: true, Frames: []FrameOptions{{
			FilterMap: []int{0, 1}, HalfProbability: []bool{true, false},
			Filters:       []Table{{[]int{21, -5, 3, 3}, Rice0, 2}, {[]int{-31, 7, -2}, Rice0, 1}},
			Probabilities: []Table{{[]int{124, 123, 123, 111}, Rice0, 0}, {[]int{119, 126, 116}, Rice0, 3}},
		}}}},
		{"Rice1和2_分开映射_长表", 6, 64, DFFOptions{CRC: true, Index: true, Frames: []FrameOptions{{
			FilterMap: []int{0, 1, 0, 2, 1, 2}, ProbabilityMap: []int{0, 0, 1, 0, 1, 0},
			HalfProbability: []bool{true, false, true, false, true, false},
			Filters:         []Table{{longFilter, Rice2, 3}, {[]int{-19, 5, 8, 1, -3}, Rice1, 2}, {[]int{9, -3}, Direct, 0}},
			Probabilities:   []Table{{longProbs, Rice1, 3}, {[]int{116, 123, 127, 94, 115}, Rice2, 2}},
		}}}},
		{"DSD128_共享元素", 2, 128, DFFOptions{Index: true, Frames: []FrameOptions{{HalfProbability: []bool{false, true}}, {}}}},
		{"DSD256", 1, 256, DFFOptions{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Format{tc.channels, 44100 * tc.multiple}
			data, err := SineDSD(f, 2)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := RawDFF(f, data, Tags{})
			if err != nil {
				t.Fatal(err)
			}
			compressed, err := DSTDFF(f, data, tc.options)
			if err != nil {
				t.Fatal(err)
			}
			want := readFFmpeg(t, ffmpeg, "raw.dff", raw, "-f", "f32le")
			got := readFFmpeg(t, ffmpeg, "dst.dff", compressed, "-f", "f32le")
			if len(want) != len(data)*4 || len(got) != len(want) {
				t.Fatalf("PCM 长度：DST %d，DSD %d，期望 %d", len(got), len(want), len(data)*4)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("PCM 第 %d 字节不同：DST %02x，DSD %02x", i, got[i], want[i])
				}
			}
		})
	}
}

// FFmpeg 7.1.1 的 dstdec.c 连续复制原样负载，随即以四倍步长取样转 PCM。
// 直接从解复用器取出帧，独立核对原样标志和每个声道的每个 DSD 字节。
func TestFFmpegUncompressedPackets(t *testing.T) {
	ffmpeg := os.Getenv("ROOMUSIC_TEST_FFMPEG")
	if ffmpeg == "" {
		t.Skip("未设置 ROOMUSIC_TEST_FFMPEG")
	}
	f := Format{2, 44100 * 64}
	data, err := SineDSD(f, 2)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := DSTDFF(f, data, DFFOptions{Frames: []FrameOptions{{Uncompressed: true}}, CRC: true, Index: true})
	if err != nil {
		t.Fatal(err)
	}
	got := readFFmpeg(t, ffmpeg, "dst.dff", dst, "-c:a", "copy", "-f", "data")
	stride := f.FrameBytes() * f.Channels
	if len(got) != len(data)+2 {
		t.Fatalf("两个原样包共 %d 字节", len(got))
	}
	for i := range 2 {
		pkt := got[i*(stride+1) : (i+1)*(stride+1)]
		if pkt[0] != 0 || !bytes.Equal(pkt[1:], data[i*stride:(i+1)*stride]) {
			t.Fatalf("第 %d 帧的标志或 DSD 负载不符", i)
		}
	}
}

func readFFmpeg(t *testing.T, ffmpeg, name string, file []byte, outputArgs ...string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, file, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	args := []string{"-nostdin", "-v", "error", "-xerror", "-i", path, "-map", "0:a:0"}
	args = append(args, outputArgs...)
	cmd := exec.CommandContext(ctx, ffmpeg, append(args, "-")...)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s 解码失败：%v，%s", name, err, &diagnostics)
	}
	return out
}
