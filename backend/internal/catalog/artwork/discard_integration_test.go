package artwork_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 仍有引用时原图、各档缩略图与“确认存在”的记录都保留；没有引用后一起删除，别的封面不受影响。
func TestPostgreSQLArtworkDiscardRemovesEveryThumbnail(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "artwork_discard_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	directory := t.TempDir()
	store := artwork.NewStore(directory)
	group := uuid.New()
	exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	// 两张封面，各绑定一个发行。
	bind := func(shade uint8) (string, string) {
		t.Helper()
		img := image.NewGray(image.Rect(0, 0, 1100, 40))
		for i := range img.Pix {
			img.Pix[i] = shade + uint8(i%7)
		}
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		stored, err := store.Prepare(data.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		release := uuid.New()
		exec(`INSERT INTO releases(id,group_id,title,artist) VALUES($1,$2,'合成专辑','合成艺人')`, release, group)
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		binding, err := store.Bind(ctx, tx, release, stored, "embedded")
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := store.CleanupBinding(ctx, db, stored, binding, true); err != nil {
			t.Fatal(err)
		}
		return stored.Key, release
	}
	key, release := bind(10)
	other, _ := bind(90)

	files := func(key string) []string {
		paths := []string{filepath.Join(directory, "artwork", key)}
		for _, size := range []int{64, 128, 256, 512, 1024} {
			paths = append(paths, filepath.Join(directory, "cache", "subsonic-art", key[:2], fmt.Sprintf("%s-%d.jpg", key, size)))
		}
		return paths
	}
	for _, id := range []string{key, other} {
		resource, err := store.Lookup(ctx, db, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{64, 128, 256, 512, 1024} {
			if _, _, err := store.Thumbnail(ctx, resource, size); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 透明封面的缩略图是 PNG，同样要删。
	translucent := filepath.Join(directory, "cache", "subsonic-art", key[:2], key+"-256.png")
	if err := os.WriteFile(translucent, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	require := func(paths []string, present bool) {
		t.Helper()
		for _, path := range paths {
			if _, err := os.Stat(path); (err == nil) != present {
				t.Errorf("%s 存在=%v，期望 %v", path, err == nil, present)
			}
		}
	}
	known := func(id string, want bool) {
		t.Helper()
		if _, ok := store.Known(id); ok != want {
			t.Errorf("Known(%s) = %v，期望 %v", id, ok, want)
		}
	}
	mine := append(files(key), translucent)
	require(mine, true)

	if err := store.Discard(ctx, db, key); err != nil {
		t.Fatal(err)
	}
	require(mine, true)
	known(key, true)

	exec(`DELETE FROM release_artworks WHERE release_id=$1`, release)
	if err := store.Discard(ctx, db, key); err != nil {
		t.Fatal(err)
	}
	require(mine, false)
	known(key, false)
	require(files(other), true)
	known(other, true)
}
