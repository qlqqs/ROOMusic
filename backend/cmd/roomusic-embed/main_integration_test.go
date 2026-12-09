//go:build onnxruntime && cgo

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

func TestClassificationHeadPositiveClasses(t *testing.T) {
	// 正类下标和宽度逐项抄自固定模型的 Essentia 类别 JSON。
	want := []headSpec{
		{"mood_relaxed", 2, 1}, {"mood_happy", 2, 0}, {"mood_sad", 2, 1},
		{"mood_aggressive", 2, 0}, {"mood_party", 2, 1}, {"mood_acoustic", 2, 0},
		{"mood_electronic", 2, 0}, {"danceability", 2, 0}, {"voice_instrumental", 2, 0},
		{"mtg_jamendo_moodtheme", 56, 0}, {"mtg_jamendo_instrument", 40, 0},
	}
	if len(heads) != len(want) {
		t.Fatalf("分类头数量 = %d，期望 %d", len(heads), len(want))
	}
	for i, head := range heads {
		if head != want[i] {
			t.Errorf("第 %d 个分类头 = %+v，期望 %+v", i, head, want[i])
		}
	}
}

func TestRoomusicEmbedCLI(t *testing.T) {
	library := os.Getenv("ROOMUSIC_TEST_ONNXRUNTIME")
	model := os.Getenv("ROOMUSIC_TEST_SONIC_MODEL")
	headsDir := os.Getenv("ROOMUSIC_TEST_SONIC_HEADS")
	if library == "" || model == "" || headsDir == "" {
		t.Skip("需要 ROOMUSIC_TEST_ONNXRUNTIME 、ROOMUSIC_TEST_SONIC_MODEL 和 ROOMUSIC_TEST_SONIC_HEADS")
	}
	library, err := filepath.Abs(library)
	if err != nil {
		t.Fatal(err)
	}
	headsDir, err = filepath.Abs(headsDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(library); err != nil {
		t.Fatalf("读取 ONNX Runtime 动态库：%v", err)
	}
	libDir := filepath.Dir(library)
	includeDir := filepath.Join(filepath.Dir(libDir), "include")
	binaryPath := filepath.Join(t.TempDir(), "roomusic-embed")
	build := exec.CommandContext(t.Context(), "go", "build", "-tags", "onnxruntime", "-o", binaryPath, ".")
	build.Env = append(build.Environ(),
		"CGO_ENABLED=1",
		fmt.Sprintf("CGO_CFLAGS=%q", "-I"+includeDir),
		fmt.Sprintf("CGO_LDFLAGS=%q", "-L"+libDir),
	)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 roomusic-embed：%v\n%s", err, output)
	}

	run := func(t *testing.T, modelPath, headsPath string, pcm []byte) (stdout []byte, stderr string, err error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, binaryPath, "--model", modelPath, "--heads", headsPath)
		cmd.Env = append(cmd.Environ(), "LD_LIBRARY_PATH="+libDir)
		cmd.Stdin = bytes.NewReader(pcm)
		var errOutput bytes.Buffer
		cmd.Stderr = &errOutput
		stdout, err = cmd.Output()
		return stdout, errOutput.String(), err
	}

	pcm := embedFixture(t, "signal.f32")
	t.Run("fixture", func(t *testing.T) {
		output, stderr, err := run(t, model, headsDir, pcm)
		if err != nil || stderr != "" {
			t.Fatalf("分析合成信号：%v，stderr = %q", err, stderr)
		}
		got := decodeOutputEmbedding(t, output)
		want := decodeEmbedding(t, embedFixture(t, "embedding.f32"))
		var dot, gotNormSq, wantNormSq float64
		for i, value := range got {
			x, y := float64(value), float64(want[i])
			dot += x * y
			gotNormSq += x * x
			wantNormSq += y * y
		}
		cosine := dot / math.Sqrt(gotNormSq*wantNormSq)
		t.Logf("%d 字节，%d 个有限值，余弦相似度 %.17g", len(output), len(got), cosine)
		if !(cosine >= 0.999) {
			t.Errorf("余弦相似度 %.17g，期望至少 0.999", cosine)
		}
	})

	t.Run("multiple-batches-and-tail", func(t *testing.T) {
		// 36 秒信号产生 35 片，覆盖两批 16 片和一批 3 片。
		input := bytes.Repeat(pcm, 6)
		output, stderr, err := run(t, model, headsDir, input)
		if err != nil || stderr != "" {
			t.Fatalf("分析多批合成信号：%v，stderr = %q", err, stderr)
		}
		decodeOutputEmbedding(t, output)
		wantData, err := os.ReadFile("testdata/tag-reference.f32")
		if err != nil {
			t.Fatal(err)
		}
		var got, want sonic.Tags
		if _, err := binary.Decode(output[5120:], binary.LittleEndian, &got); err != nil {
			t.Fatal(err)
		}
		if _, err := binary.Decode(wantData, binary.LittleEndian, &want); err != nil {
			t.Fatal(err)
		}
		keys := sonic.TagKeys()
		var maxDiff float64
		for i, value := range got {
			diff := math.Abs(float64(value) - float64(want[i]))
			maxDiff = max(maxDiff, diff)
			if !(value >= 0 && value <= 1 && diff <= 1e-6+1e-5*math.Abs(float64(want[i]))) {
				t.Errorf("%s = %.9g，逐片参考 = %.9g", keys[i], value, want[i])
			}
		}
		t.Logf("505 个分数与独立逐片参考的最大绝对差 = %.9g", maxDiff)
	})

	t.Run("empty-input", func(t *testing.T) {
		// 空输入按不足一片处理，使用全零梅尔片推理。
		output, stderr, err := run(t, model, headsDir, nil)
		if err != nil || stderr != "" {
			t.Fatalf("分析空输入：%v，stderr = %q", err, stderr)
		}
		decodeOutputEmbedding(t, output)
	})

	t.Run("missing-model", func(t *testing.T) {
		const basename = "missing.onnx"
		output, stderr, err := run(t, filepath.Join(t.TempDir(), basename), headsDir, pcm)
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			t.Fatalf("坏模型路径返回 %v，期望退出码 1，stderr = %q", err, stderr)
		}
		if len(output) != 0 {
			t.Errorf("坏模型路径输出了 %d 字节，期望 stdout 为空", len(output))
		}
		if !strings.HasSuffix(stderr, "\n") || strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, basename) {
			t.Errorf("坏模型路径的 stderr = %q，期望一行包含 %s 的错误", stderr, basename)
		}
	})

	t.Run("missing-head", func(t *testing.T) {
		incomplete := t.TempDir()
		const missing = "mtg_jamendo_instrument-discogs-effnet-1.onnx"
		for _, head := range heads[:len(heads)-1] {
			name := filepath.Base(head.path(headsDir))
			if err := os.Symlink(head.path(headsDir), filepath.Join(incomplete, name)); err != nil {
				t.Fatal(err)
			}
		}
		output, stderr, err := run(t, model, incomplete, pcm)
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || len(output) != 0 ||
			strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, missing) {
			t.Fatalf("缺分类头退出 = %v，输出 %d 字节，stderr = %q", err, len(output), stderr)
		}
	})
}

func decodeOutputEmbedding(t *testing.T, output []byte) [1280]float32 {
	t.Helper()
	if len(output) != 7140 {
		t.Fatalf("输出 %d 字节，期望 7140", len(output))
	}
	return decodeEmbedding(t, output[:5120])
}

func decodeEmbedding(t *testing.T, output []byte) [1280]float32 {
	t.Helper()
	if len(output) != 5120 {
		t.Fatalf("向量输出 %d 字节，期望 5120", len(output))
	}
	var result [1280]float32
	if _, err := binary.Decode(output, binary.LittleEndian, &result); err != nil {
		t.Fatal(err)
	}
	for i, value := range result {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			t.Fatalf("向量第 %d 维不是有限值：%g", i, value)
		}
	}
	return result
}

func embedFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "playback", "sonic", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
