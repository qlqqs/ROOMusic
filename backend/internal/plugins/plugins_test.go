package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pluginruntime "github.com/qlqq/roomusic/backend/internal/plugins/runtime"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
)

func pluginTestEngine(t *testing.T) (*pluginruntime.Engine, string) {
	t.Helper()
	dir, err := filepath.Abs("../../../temp")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err = os.MkdirTemp(dir, "plugin-contract-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	engine, err := openEngine(filepath.Join(dir, ".cache"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := engine.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return engine, dir
}

func buildPluginFixture(t *testing.T, dir, file string) []byte {
	t.Helper()
	return runtimetest.Build(t, dir, "../../plugins/examples/lyrics-demo", file)
}

func bundleFixture(t *testing.T, raw, wasm []byte, method uint16, extra bool) []byte {
	t.Helper()
	var b bytes.Buffer
	archive := zip.NewWriter(&b)
	add := func(name string, body []byte) {
		t.Helper()
		w, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	add("manifest.json", raw)
	add("plugin.wasm", wasm)
	if extra {
		add("notes.txt", []byte("synthetic"))
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPluginPackagePreviewValidation(t *testing.T) {
	engine, dir := pluginTestEngine(t)
	good := buildPluginFixture(t, dir, "testdata/valid_describe.go")
	noDescribe := buildPluginFixture(t, dir, "testdata/no_describe.go")
	mismatch := buildPluginFixture(t, dir, "testdata/mismatched_describe.go")
	store := &Store{dir: dir, engine: engine, previews: make(map[string]pending)}
	if err := os.Mkdir(filepath.Join(dir, ".preview"), 0700); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile("../../plugins/examples/lyrics-demo/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		data   func(*testing.T) []byte
		reason string
	}{
		{"invalid_zip", func(*testing.T) []byte { return []byte("invalid zip") }, "ZIP 压缩包须包含 manifest.json 和 plugin.wasm"},
		{"invalid_json", func(t *testing.T) []byte { return bundleFixture(t, []byte("{"), good, zip.Deflate, false) }, "清单标识、作者、版本或名称无效"},
		{"invalid_id", func(t *testing.T) []byte {
			return bundleFixture(t, bytes.Replace(manifest, []byte("lyrics-demo"), []byte("../Demo"), 1), good, zip.Deflate, false)
		}, "清单标识、作者、版本或名称无效"},
		{"missing_describe", func(t *testing.T) []byte { return bundleFixture(t, manifest, noDescribe, zip.Deflate, false) }, "插件缺少功能声明"},
		{"inconsistent_exports", func(t *testing.T) []byte { return bundleFixture(t, manifest, mismatch, zip.Deflate, false) }, `"track_search"，但未提供相应实现`},
		{"extra_file", func(t *testing.T) []byte { return bundleFixture(t, manifest, good, zip.Deflate, true) }, "ZIP 压缩包须包含 manifest.json 和 plugin.wasm"},
		{"oversized_package", func(t *testing.T) []byte {
			return bundleFixture(t, manifest, make([]byte, MaxPackage), zip.Store, false)
		}, "插件包大小超过 32 MiB 上限"},
		{"oversized_uncompressed", func(t *testing.T) []byte {
			return bundleFixture(t, manifest, make([]byte, MaxPackage+1), zip.Deflate, false)
		}, "ZIP 压缩包中的文件重复、超过大小限制或类型无效"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.Preview(t.Context(), tc.data(t))
			if !errors.Is(err, ErrInvalid) || got.Token != "" {
				t.Fatalf("预检应拒绝无效包，令牌存在 %t，错误 %v", got.Token != "", err)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("错误缺少拒绝原因 %q，实际 %v", tc.reason, err)
			}
		})
	}
	got, err := store.Preview(t.Context(), bundleFixture(t, manifest, good, zip.Deflate, false))
	if err != nil || got.Token == "" || got.Manifest.ID != "lyrics-demo" || len(got.Capabilities) != 1 || got.Capabilities[0] != "lyrics" {
		t.Fatalf("有效包未通过预检，能力 %v，错误 %v", got.Capabilities, err)
	}
}

func TestPluginTrackSearchPreviewErrors(t *testing.T) {
	engine, dir := pluginTestEngine(t)
	store := &Store{dir: dir, engine: engine}
	manifest, err := os.ReadFile("../../plugins/examples/track-flat-demo/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	const fixture = `package main
import "github.com/extism/go-pdk"
//go:wasmexport describe
func describe() uint32 { pdk.OutputString(%q); return 0 }
//go:wasmexport track_search
func search(%s) uint32 { return 1 }
func main() {}
`
	for _, tc := range []struct {
		name, declaration, parameter, reason string
	}{
		{"unknown", `{"capabilities":["release_details"]}`, "", `声明的功能 "release_details" 不受支持`},
		{"duplicate", `{"capabilities":["track_search","track_search"]}`, "", `重复声明功能 "track_search"`},
		{"wrong_signature", `{"capabilities":["track_search"]}`, "limit uint32", "track_search 的函数签名无效，应无参数并返回 32 位整数"},
		{"missing_album_search", `{"capabilities":["track_search","album_search"]}`, "", `"album_search"，但未提供相应实现`},
		{"missing_album_tracks", `{"capabilities":["track_search","album_tracks"]}`, "", `"album_tracks"，但未提供相应实现`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".go")
			if err := os.WriteFile(path, []byte(fmt.Sprintf(fixture, tc.declaration, tc.parameter)), 0600); err != nil {
				t.Fatal(err)
			}
			wasm := buildPluginFixture(t, dir, path)
			got, err := store.Preview(t.Context(), bundleFixture(t, manifest, wasm, zip.Deflate, false))
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.reason) || got.Token != "" {
				t.Errorf("预检应拒绝并说明 %q，错误 %v", tc.reason, err)
			}
		})
	}
}

func fixtureJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
