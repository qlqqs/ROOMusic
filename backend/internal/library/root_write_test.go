package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenMusicDirectoryTraversesExecuteOnlyAncestors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 可以绕过目录权限位，需以普通用户验证只允许穿越的目录")
	}
	parent := filepath.Join(realTestPath(t, t.TempDir()), "volume")
	target := filepath.Join(parent, "music")
	intermediate := filepath.Join(target, "artist")
	album := filepath.Join(intermediate, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "track.flac"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{parent, intermediate} {
		if err := os.Chmod(path, 0o111); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(path, 0o755); err != nil {
				t.Errorf("恢复合成目录权限：%v", err)
			}
		})
	}

	for _, test := range []struct {
		name     string
		relative string
		entry    string
	}{
		{name: "absolute", entry: "artist"},
		{name: "relative", relative: "artist/album", entry: "track.flac"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir, err := OpenMusicDirectory(target, test.relative)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			entries, err := dir.Readdirnames(-1)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0] != test.entry {
				t.Errorf("目录项 = %q，期望只有 %q", entries, test.entry)
			}
		})
	}
	t.Run("ProbeTarget", func(t *testing.T) {
		if writable, _, _ := ProbeTarget(target); !writable {
			t.Error("ProbeTarget 应判定只允许穿越的上层目录下的目标目录可写")
		}
	})
}

func TestOpenMusicDirectoryRejectsIntermediateSymlink(t *testing.T) {
	base := realTestPath(t, t.TempDir())
	artist := filepath.Join(base, "artist")
	if err := os.MkdirAll(filepath.Join(artist, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(artist, link); err != nil {
		t.Fatal(err)
	}
	if dir, err := OpenMusicDirectory(filepath.Join(link, "album"), ""); err == nil {
		dir.Close()
		t.Fatal("OpenMusicDirectory 应拒绝经过中间目录符号链接的路径")
	}
}
