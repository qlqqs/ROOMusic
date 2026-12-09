//go:build onnxruntime && cgo

// 独立命令使用 ONNX Runtime SDK 构建；后端的常规构建无需安装该 SDK。
package main

/*
#cgo LDFLAGS: -lonnxruntime
#include "runtime.h"
*/
import "C"

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, strings.Join(strings.Fields(err.Error()), " "))
		os.Exit(1)
	}
}

type headSpec struct {
	name     string
	classes  int
	positive int // 多标签头从第 0 类起取全部概率。
}

var heads = [...]headSpec{
	{"mood_relaxed", 2, 1}, {"mood_happy", 2, 0}, {"mood_sad", 2, 1},
	{"mood_aggressive", 2, 0}, {"mood_party", 2, 1}, {"mood_acoustic", 2, 0},
	{"mood_electronic", 2, 0}, {"danceability", 2, 0}, {"voice_instrumental", 2, 0},
	{"mtg_jamendo_moodtheme", 56, 0}, {"mtg_jamendo_instrument", 40, 0},
}

func (h headSpec) path(dir string) string {
	return filepath.Join(dir, h.name+"-discogs-effnet-1.onnx")
}

func printHash(output io.Writer, label, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "%s sha256 %x\n", label, hash.Sum(nil))
	return err
}

func run(args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("roomusic-embed", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	model := flags.String("model", "", "EffNet model path")
	dir := flags.String("heads", "", "classification heads directory")
	version := flags.Bool("version", false, "print runtime version and model checksums")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *model == "" || *dir == "" || flags.NArg() != 0 {
		return errors.New("usage: roomusic-embed --model <path> --heads <directory> [--version]")
	}
	if *version {
		if err := printHash(output, "ONNX Runtime "+C.GoString(C.runtime_version())+" model", *model); err != nil {
			return err
		}
		for _, head := range heads {
			if err := printHash(output, head.name, head.path(*dir)); err != nil {
				return err
			}
		}
		return nil
	}
	r := C.Runtime{api: C.runtime_api()}
	if r.api == nil {
		return errors.New("unsupported ONNX Runtime API version")
	}
	defer C.close_runtime(&r)
	check := func(status *C.OrtStatus) error {
		if status == nil {
			return nil
		}
		defer C.release_status(&r, status)
		return errors.New(C.GoString(C.status_message(&r, status)))
	}
	if err := check(C.open_runtime(&r)); err != nil {
		return err
	}
	open := func(path string) (*C.OrtSession, error) {
		cpath := C.CString(path)
		defer C.free(unsafe.Pointer(cpath))
		var session *C.OrtSession
		err := check(C.open_model(&r, cpath, &session))
		return session, err
	}
	effnet, err := open(*model)
	if err != nil {
		return err
	}
	defer C.close_model(&r, effnet)
	var sessions [len(heads)]*C.OrtSession
	for i, h := range heads {
		sessions[i], err = open(h.path(*dir))
		if err != nil {
			return err
		}
		defer C.close_model(&r, sessions[i])
	}

	// EffNet 沿用逐片分析；分类头分批消费片段向量，内存用量与曲长无关。
	const batchSize = 16
	var batch [batchSize]sonic.Embedding
	var genres [sonic.GenreCount]float32
	var tagSum [sonic.TagCount]float64
	var mean sonic.EmbeddingMean
	var used, total int
	flush := func() error {
		offset := sonic.GenreCount
		for i, h := range heads {
			scores := make([]float32, used*h.classes)
			status := C.infer_head(&r, sessions[i], (*C.float)(&batch[0][0]), C.int64_t(used), sonic.EmbeddingDim, (*C.float)(&scores[0]), C.int64_t(h.classes))
			if err := check(status); err != nil {
				return fmt.Errorf("%s: %w", h.name, err)
			}
			width := h.classes
			if width == 2 {
				width = 1
			}
			for row := range used {
				for col := range width {
					tagSum[offset+col] += float64(scores[row*h.classes+h.positive+col])
				}
			}
			offset += width
		}
		used = 0
		return nil
	}
	err = sonic.Patches(input, func(patch *sonic.Patch) error {
		vector := &batch[used]
		status := C.infer_effnet(&r, effnet, (*C.float)(&patch[0][0]), sonic.PatchFrames, sonic.Bands, (*C.float)(&vector[0]), sonic.EmbeddingDim, (*C.float)(&genres[0]), sonic.GenreCount)
		if err := check(status); err != nil {
			return err
		}
		mean.Add(vector)
		for i, v := range genres {
			tagSum[i] += float64(v)
		}
		total++
		used++
		if used == batchSize {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if used > 0 {
		if err := flush(); err != nil {
			return err
		}
	}
	var tags sonic.Tags
	for i, sum := range tagSum {
		tags[i] = float32(sum / float64(total))
	}
	if err := binary.Write(output, binary.LittleEndian, mean.Mean()); err != nil {
		return err
	}
	return binary.Write(output, binary.LittleEndian, &tags)
}
