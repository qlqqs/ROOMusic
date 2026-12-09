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
)

func TestRoomusicEmbedCLI(t *testing.T) {
	library := os.Getenv("ROOMUSIC_TEST_ONNXRUNTIME")
	model := os.Getenv("ROOMUSIC_TEST_SONIC_MODEL")
	if library == "" || model == "" {
		t.Skip("需要 ROOMUSIC_TEST_ONNXRUNTIME 和 ROOMUSIC_TEST_SONIC_MODEL")
	}
	library, err := filepath.Abs(library)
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

	run := func(t *testing.T, modelPath string, pcm []byte) (stdout []byte, stderr string, err error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, binaryPath, "--model", modelPath)
		cmd.Env = append(cmd.Environ(), "LD_LIBRARY_PATH="+libDir)
		cmd.Stdin = bytes.NewReader(pcm)
		var errOutput bytes.Buffer
		cmd.Stderr = &errOutput
		stdout, err = cmd.Output()
		return stdout, errOutput.String(), err
	}

	pcm := embedFixture(t, "signal.f32")
	t.Run("fixture", func(t *testing.T) {
		output, stderr, err := run(t, model, pcm)
		if err != nil || stderr != "" {
			t.Fatalf("分析合成信号：%v，stderr = %q", err, stderr)
		}
		got := decodeEmbedding(t, output)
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

	t.Run("empty-input", func(t *testing.T) {
		// 空输入按不足一片处理，使用全零梅尔片推理。
		output, stderr, err := run(t, model, nil)
		if err != nil || stderr != "" {
			t.Fatalf("分析空输入：%v，stderr = %q", err, stderr)
		}
		decodeEmbedding(t, output)
	})

	t.Run("missing-model", func(t *testing.T) {
		const basename = "missing.onnx"
		output, stderr, err := run(t, filepath.Join(t.TempDir(), basename), pcm)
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
