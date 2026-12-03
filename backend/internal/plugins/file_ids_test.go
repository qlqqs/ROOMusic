package plugins

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
)

func TestParseManifestFileIDs(t *testing.T) {
	valid := FileID{Key: "plID", Formats: []string{"m4a"}, Scope: "album"}
	for _, tc := range []struct {
		name string
		ids  []FileID
	}{
		{"九条声明", slices.Repeat([]FileID{valid}, 9)},
		{"键超过64字节", []FileID{{strings.Repeat("界", 22), valid.Formats, valid.Scope}}},
		{"曲目范围", []FileID{{valid.Key, valid.Formats, "track"}}},
		{"未知格式", []FileID{{valid.Key, []string{"m4a", "unknown"}, valid.Scope}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := fileIDTestManifest()
			manifest.FileIDs = tc.ids
			if _, err := parseManifest(fixtureJSON(t, manifest)); !errors.Is(err, ErrInvalidManifest) {
				t.Fatalf("期望 invalid_manifest，实际 %v", err)
			}
		})
	}
}

func TestPluginFileIDsPreviewRequiresBothExports(t *testing.T) {
	engine, dir := pluginTestEngine(t)
	store := &Store{dir: dir, engine: engine}
	manifest := fixtureJSON(t, fileIDTestManifest())
	for _, missing := range []string{"file_id_lookup", "album_tracks"} {
		t.Run(missing, func(t *testing.T) {
			wasm := fileIDTestWasm(t, dir, missing)
			got, err := store.Preview(t.Context(), bundleFixture(t, manifest, wasm, zip.Deflate, false))
			if !errors.Is(err, ErrInvalidManifest) || got.Token != "" {
				t.Fatalf("缺少 %s 应返回 invalid_manifest，令牌存在 %t，错误 %v", missing, got.Token != "", err)
			}
		})
	}
}

func TestPostgreSQLPluginFileIDStoreNotifications(t *testing.T) {
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "plugin_file_ids_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, dir := pluginTestEngine(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := Open(t.Context(), db, dir, "", logger, nil, func([]*Source) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	var notifications []map[string][]string
	store.OnFileIDKeysChanged(func() {
		notifications = append(notifications, store.FileIDKeys())
	})
	wasm := fileIDTestWasm(t, dir, "")
	manifest := fileIDTestManifest()
	install := func() {
		t.Helper()
		raw := bundleFixture(t, fixtureJSON(t, manifest), wasm, zip.Deflate, false)
		preview, err := store.Preview(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Install(t.Context(), preview.Token); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(id string) {
		t.Helper()
		if err := store.Delete(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	install()
	first := manifest.ID
	manifest.Version = "1.0.1"
	install()
	manifest.ID = "second-file-id"
	install()
	remove(first)
	remove(manifest.ID)

	want := []map[string][]string{{".m4a": {"plID"}}, {}}
	if !slices.EqualFunc(notifications, want, func(a, b map[string][]string) bool {
		return maps.EqualFunc(a, b, slices.Equal[[]string])
	}) {
		t.Fatalf("键集合变更通知 = %v，期望 %v", notifications, want)
	}
}

func fileIDTestManifest() Manifest {
	return Manifest{
		ID: "file-id-fixture", Name: "编号测试来源", Author: "测试", Version: "1.0.0", ABI: ABIVersion,
		FileIDs: []FileID{{Key: "plID", Formats: []string{"m4a"}, Scope: "album"}},
	}
}

func fileIDTestWasm(t *testing.T, dir, missing string) []byte {
	t.Helper()
	code := `package main
import "github.com/extism/go-pdk"
//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(` + "`" + `{"capabilities":["file_id_lookup","album_tracks"]}` + "`" + `)
	return 0
}
func main() {}
`
	for _, capability := range []string{"file_id_lookup", "album_tracks"} {
		if capability != missing {
			code += fmt.Sprintf("//go:wasmexport %s\nfunc %s() uint32 { return 1 }\n", capability, capability)
		}
	}
	path := filepath.Join(dir, "file-id-"+missing+".go")
	if err := os.WriteFile(path, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	return runtimetest.Build(t, dir, "../../plugins/examples/itunes", path)
}
