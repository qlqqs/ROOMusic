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

func run(args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("roomusic-embed", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	model := flags.String("model", "", "ONNX model path")
	version := flags.Bool("version", false, "print runtime version and model SHA-256")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *model == "" || flags.NArg() != 0 {
		return errors.New("usage: roomusic-embed --model <path> [--version]")
	}
	if *version {
		file, err := os.Open(*model)
		if err != nil {
			return err
		}
		defer file.Close()
		hash := sha256.New()
		if _, err := io.Copy(hash, file); err != nil {
			return err
		}
		_, err = fmt.Fprintf(output, "ONNX Runtime %s model sha256 %x\n", C.GoString(C.runtime_version()), hash.Sum(nil))
		return err
	}

	session := C.EmbedSession{api: C.runtime_api()}
	if session.api == nil {
		return errors.New("unsupported ONNX Runtime API version")
	}
	defer C.close_session(&session)
	path := C.CString(*model)
	defer C.free(unsafe.Pointer(path))
	check := func(status *C.OrtStatus) error {
		if status == nil {
			return nil
		}
		defer C.release_status(&session, status)
		return errors.New(C.GoString(C.status_message(&session, status)))
	}
	if err := check(C.open_session(&session, path)); err != nil {
		return err
	}

	var mean sonic.EmbeddingMean
	var vector sonic.Embedding
	err := sonic.Patches(input, func(patch *sonic.Patch) error {
		status := C.infer(&session, (*C.float)(&patch[0][0]), sonic.PatchFrames, sonic.Bands, (*C.float)(&vector[0]), sonic.EmbeddingDim)
		if err := check(status); err != nil {
			return err
		}
		mean.Add(&vector)
		return nil
	})
	if err != nil {
		return err
	}
	return binary.Write(output, binary.LittleEndian, mean.Mean())
}
