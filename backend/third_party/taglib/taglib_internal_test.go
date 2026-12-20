package taglib

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tetratelabs/wazero/sys"
)

// TestNewRuntimeKeepsCompiledCodeInMemory 确认编译结果不再落到共享临时目录。
func TestNewRuntimeKeepsCompiledCodeInMemory(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)

	rt, err := newRuntime()
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Runtime.Close(t.Context()) })

	entries, err := os.ReadDir(temp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("runtime wrote %d entries into TMPDIR, first %q", len(entries), entries[0].Name())
	}
}

// TestModuleMountsOnlyTargetFile 确认实例只能打开调用路径这一个文件，同目录的其他文件和其他句柄都打不开。
func TestModuleMountsOnlyTargetFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := copyTestdata(t, "eg.flac", filepath.Join(dir, "a.flac"))
	sibling := copyTestdata(t, "eg.flac", filepath.Join(dir, "b.flac"))
	siblingBefore := readFile(t, sibling)

	t.Run("read-only by path", func(t *testing.T) {
		mod := mustModule(t, newModuleRO, target)
		if tags := callTags(t, mod, target); tags == nil {
			t.Fatal("target file not readable")
		}
		if tags := callTags(t, mod, sibling); tags != nil {
			t.Fatalf("sibling file readable through module: %v", tags)
		}
		if callWriteTitle(t, mod, target) {
			t.Fatal("read-only module wrote target file")
		}
	})

	t.Run("read-write by path", func(t *testing.T) {
		mod := mustModule(t, newModule, target)
		if callWriteTitle(t, mod, sibling) {
			t.Fatal("module wrote sibling file")
		}
		if !bytes.Equal(readFile(t, sibling), siblingBefore) {
			t.Fatal("sibling file changed")
		}
		if !callWriteTitle(t, mod, target) {
			t.Fatal("module could not write target file")
		}
	})

	t.Run("descriptor paths", func(t *testing.T) {
		targetFile, err := os.Open(target)
		if err != nil {
			t.Fatal(err)
		}
		defer targetFile.Close()
		siblingFile, err := os.Open(sibling)
		if err != nil {
			t.Fatal(err)
		}
		defer siblingFile.Close()
		targetPath := fmt.Sprintf("/proc/self/fd/%d", targetFile.Fd())
		siblingPath := fmt.Sprintf("/proc/self/fd/%d", siblingFile.Fd())

		mod := mustModule(t, newModuleRO, targetPath)
		if tags := callTags(t, mod, targetPath); tags == nil {
			t.Fatal("target descriptor not readable")
		}
		if tags := callTags(t, mod, siblingPath); tags != nil {
			t.Fatalf("other descriptor readable through module: %v", tags)
		}
	})
}

// TestModuleCallTimeoutClosesInstance 确认每次调用带超时，超时后实例被关闭并返回截止错误。
func TestModuleCallTimeoutClosesInstance(t *testing.T) {
	t.Parallel()
	path := copyTestdata(t, "eg.flac", filepath.Join(t.TempDir(), "eg.flac"))
	mod, err := newModuleRO(path)
	if err != nil {
		t.Fatal(err)
	}
	if mod.timeout != readTimeout {
		t.Fatalf("read module timeout = %v, want %v", mod.timeout, readTimeout)
	}
	// 截止时间已过：wazero 在进入函数前就关闭实例，结果不依赖调度时机。
	// 用不需要先在实例里分配参数的 malloc 调用，参数编码本身不经过超时的调用。
	mod.timeout = 0
	var ptr wasmUint32
	err = mod.call("malloc", &ptr, wasmUint32(16))
	var exit *sys.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != sys.ExitCodeDeadlineExceeded {
		t.Fatalf("call error = %v, want deadline exit", err)
	}
	if !mod.mod.IsClosed() {
		t.Fatal("module not closed after timeout")
	}
	mod.close()

	write, err := newModule(path)
	if err != nil {
		t.Fatal(err)
	}
	defer write.close()
	if write.timeout != writeTimeout {
		t.Fatalf("write module timeout = %v, want %v", write.timeout, writeTimeout)
	}
}

// TestModuleMemoryLimit 确认实例内存不能长到上限之外：申请上限大小的内存直接失败，而不是向宿主要 512 MiB。
func TestModuleMemoryLimit(t *testing.T) {
	t.Parallel()
	path := copyTestdata(t, "eg.flac", filepath.Join(t.TempDir(), "eg.flac"))
	mod := mustModule(t, newModuleRO, path)
	var ptr wasmUint32
	if err := mod.call("malloc", &ptr, wasmUint32(maxMemoryPages*65536)); err == nil && ptr != 0 {
		t.Fatalf("malloc beyond memory limit returned %d", ptr)
	}
}

// TestLargeEmbeddedCovers 确认内存上限下，带大封面的文件仍能写图、写标签并原样读回。
// MP3 用 64 MiB 的 APIC：上限 256 MiB 时这个大小写标签就会失败。FLAC 的 PICTURE 块最大 16 MiB。
func TestLargeEmbeddedCovers(t *testing.T) {
	for _, tc := range []struct {
		source string
		size   int
	}{
		{"eg.mp3", 64 << 20},
		{"eg.flac", 16<<20 - 1024},
	} {
		t.Run(tc.source, func(t *testing.T) {
			path := copyTestdata(t, tc.source, filepath.Join(t.TempDir(), tc.source))
			image := append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{7}, tc.size-4)...)
			if err := WriteImageOptions(path, image, 0, "Front Cover", "", "image/jpeg"); err != nil {
				t.Fatalf("write image: %v", err)
			}
			if err := WriteTags(path, map[string][]string{"TITLE": {"大封面"}}, 0); err != nil {
				t.Fatalf("write tags: %v", err)
			}
			tags, err := ReadTags(path)
			if err != nil {
				t.Fatalf("read tags: %v", err)
			}
			if got := tags["TITLE"]; len(got) != 1 || got[0] != "大封面" {
				t.Fatalf("TITLE = %q", got)
			}
			properties, err := ReadProperties(path)
			if err != nil || len(properties.Images) == 0 || properties.Images[0].Type != "Front Cover" {
				t.Fatalf("properties = %+v, %v", properties, err)
			}
			got, err := ReadImage(path)
			if err != nil {
				t.Fatalf("read image: %v", err)
			}
			if !bytes.Equal(got, image) {
				t.Fatalf("image round trip: got %d bytes, want %d", len(got), len(image))
			}
		})
	}
}

func copyTestdata(t *testing.T, name, dest string) string {
	t.Helper()
	data := readFile(t, filepath.Join("testdata", name))
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dest
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustModule(t *testing.T, open func(string) (module, error), path string) *module {
	t.Helper()
	mod, err := open(path)
	if err != nil {
		t.Fatalf("new module: %v", err)
	}
	t.Cleanup(mod.close)
	return &mod
}

func callTags(t *testing.T, mod *module, path string) wasmStrings {
	t.Helper()
	var raw wasmStrings
	if err := mod.call("taglib_file_tags", &raw, wasmString(wasmPath(path))); err != nil {
		t.Fatalf("call taglib_file_tags: %v", err)
	}
	return raw
}

func callWriteTitle(t *testing.T, mod *module, path string) bool {
	t.Helper()
	var out wasmBool
	if err := mod.call("taglib_file_write_tags", &out, wasmString(wasmPath(path)), wasmStrings{"TITLE\tchanged"}, wasmUint8(0)); err != nil {
		t.Fatalf("call taglib_file_write_tags: %v", err)
	}
	return bool(out)
}
