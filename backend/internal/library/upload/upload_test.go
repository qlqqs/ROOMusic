package upload

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestUploadManifestPaths(t *testing.T) {
	base := t.TempDir()
	album := "A"
	seg := strings.Repeat("a", 255)
	maxPath := "A/" + strings.Repeat(seg+"/", 3) + strings.Repeat("b", 249) + ".flac"
	for _, tc := range []struct {
		name, path string
		valid      bool
	}{
		{"nested", "A/CD1/01.flac", true},
		{"maximum-length", maxPath, true},
		{"absolute", "/A/01.flac", false},
		{"different-group", "B/01.flac", false},
		{"parent", "A/CD1/../01.flac", false},
		{"dot", "A/./01.flac", false},
		{"empty-segment", "A//01.flac", false},
		{"hidden-directory", "A/.hidden/01.flac", false},
		{"hidden-file", "A/.01.flac", false},
		{"backslash", `A/CD1\01.flac`, false},
		{"control", "A/CD\t1/01.flac", false},
		{"nul", "A/CD\x001/01.flac", false},
		{"invalid-utf8", "A/CD\xff/01.flac", false},
		{"long-segment", "A/" + seg + "a/01.flac", false},
		{"long-path", strings.Replace(maxPath, ".flac", "b.flac", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := manifest(base, Manifest{Folders: []FolderInput{{Name: &album, Files: []FileInput{{RelativePath: tc.path, Size: 1}}}}})
			if tc.valid && err != nil || !tc.valid && !errors.Is(err, errInvalid) {
				t.Fatalf("manifest valid = %t, got %v", tc.valid, err)
			}
		})
	}
}

func TestUploadManifestGroups(t *testing.T) {
	base := t.TempDir()
	album, fileAsGroup := "A", "single.flac"
	track := FileInput{RelativePath: "A/01.flac", Size: 7}
	loose := FileInput{RelativePath: "single.flac", Size: 1}
	for _, tc := range []struct {
		name   string
		groups []FolderInput
	}{
		{"loose-path-nested", []FolderInput{{Files: []FileInput{track}}}},
		{"named-path-flat", []FolderInput{{Name: &album, Files: []FileInput{loose}}}},
		{"duplicate-loose-group", []FolderInput{{Files: []FileInput{loose}}, {Files: []FileInput{{RelativePath: "other.flac"}}}}},
		{"duplicate-named-group", []FolderInput{{Name: &album, Files: []FileInput{track}}, {Name: &album, Files: []FileInput{{RelativePath: "A/02.flac"}}}}},
		{"duplicate-path", []FolderInput{{Name: &album, Files: []FileInput{track, track}}}},
		{"file-as-parent", []FolderInput{{Name: &album, Files: []FileInput{{RelativePath: "A/01.flac/02.flac"}, track}}}},
		{"loose-file-as-named-group", []FolderInput{{Files: []FileInput{loose}}, {Name: &fileAsGroup, Files: []FileInput{{RelativePath: "single.flac/01.flac"}}}}},
		{"negative-size", []FolderInput{{Files: []FileInput{{RelativePath: "negative.flac", Size: -1}}}}},
		{"size-overflow", []FolderInput{{Files: []FileInput{loose, {RelativePath: "large.flac", Size: math.MaxInt64}}}}},
		{"empty-group", []FolderInput{{Name: &album}}},
		{"empty-manifest", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := manifest(base, Manifest{Folders: tc.groups}); !errors.Is(err, errInvalid) {
				t.Fatalf("期望清单校验失败，得到 %v", err)
			}
		})
	}
	var input Manifest
	if err := json.Unmarshal([]byte(`{"folders":[{"name":"A","files":[{"relative_path":"A/01.flac","size":7}]},{"name":null,"files":[{"relative_path":"single.flac","size":1},{"relative_path":"notes.pdf","size":0}]}]}`), &input); err != nil {
		t.Fatal(err)
	}
	groups, total, err := manifest(base, input)
	if err != nil || len(groups) != 2 || groups[0].Name == nil || *groups[0].Name != album || groups[1].Name != nil ||
		groups[1].TrackCount != 1 || groups[1].TotalBytes != 1 || total != 8 {
		t.Fatalf("命名组、零散组或合计不符：%+v，总大小 %d，错误 %v", groups, total, err)
	}
	for _, body := range []string{
		`{"files":[{"relative_path":"single.flac","size":1}]}`,
		`{"name":null,"files":[{"relative_path":"single.flac"}]}`,
	} {
		if err := json.Unmarshal([]byte(body), new(FolderInput)); !errors.Is(err, errInvalid) {
			t.Errorf("缺少必填字段应拒绝 %s，得到 %v", body, err)
		}
	}
}

func TestUploadManifestRejectsSymlinks(t *testing.T) {
	base, outside := t.TempDir(), t.TempDir()
	group := "Album"
	album := filepath.Join(base, group)
	if err := os.Mkdir(album, 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "01.flac")
	writeUploadFixture(t, target, []byte("outside"))
	for _, tc := range []struct{ name, target, link, relative string }{
		{"directory", outside, filepath.Join(album, "CD1"), "Album/CD1/01.flac"},
		{"file", target, filepath.Join(album, "01.flac"), "Album/01.flac"},
		{"dangling", filepath.Join(outside, "missing"), filepath.Join(album, "02.flac"), "Album/02.flac"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Symlink(tc.target, tc.link); err != nil {
				t.Fatal(err)
			}
			_, _, err := manifest(base, Manifest{Folders: []FolderInput{{Name: &group, Files: []FileInput{{RelativePath: tc.relative, Size: 1}}}}})
			if !errors.Is(err, errInvalid) {
				t.Fatalf("expected invalid_input for symlink, got %v", err)
			}
		})
	}
}

func TestUploadManifestExtensions(t *testing.T) {
	base := t.TempDir()
	for _, tc := range []struct {
		extensions string
		tracks     int
		allowed    bool
	}{
		{"flac mp3 ogg opus wav m4a ape wv aif aiff dsf dff aac mka wma tak FLAC", 1, true},
		{"pdf jpg jpeg png gif bmp tif tiff webp lrc cue log JPG", 0, true},
		{"zip exe txt flac.exe", 0, false},
	} {
		for _, ext := range strings.Fields(tc.extensions) {
			t.Run(ext, func(t *testing.T) {
				folders, total, err := manifest(base, Manifest{Folders: []FolderInput{{Files: []FileInput{{RelativePath: "file." + ext, Size: 7}}}}})
				if !tc.allowed {
					if !errors.Is(err, errInvalid) {
						t.Fatalf("unsupported extension: %v", err)
					}
					return
				}
				if err != nil || len(folders) != 1 || folders[0].TrackCount != tc.tracks || folders[0].TotalBytes != 7 || total != 7 {
					t.Fatalf("unexpected manifest: folders=%+v, total=%d, err=%v", folders, total, err)
				}
			})
		}
	}
}

func TestUploadStagingResumePublishAndDiscard(t *testing.T) {
	for _, tc := range []struct {
		name, existing, completeState, publishState, want string
		claimedAtPublish                                  bool
	}{
		{"new", "", "staged", "published", "upload", false},
		{"same", "upload", "same", "", "upload", false},
		{"skipped", "origin", "skipped", "", "origin", false},
		{"same-at-publish", "upload", "staged", "same", "upload", true},
		{"skipped-at-publish", "origin", "staged", "skipped", "origin", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			f := storedFile{File: File{ID: "file", RelativePath: "Album/CD1/01.flac", Size: 6}, folder: "folder"}
			dest := filepath.Join(base, f.RelativePath)
			claim := func() fs.FileInfo {
				if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
					t.Fatal(err)
				}
				writeUploadFixture(t, dest, []byte(tc.existing))
				info, err := os.Stat(dest)
				if err != nil {
					t.Fatal(err)
				}
				return info
			}
			var original fs.FileInfo
			if tc.existing != "" && !tc.claimedAtPublish {
				original = claim()
			}
			if err := appendChunk(base, "batch", &f, []byte("up")); err != nil {
				t.Fatal(err)
			}
			if f.Received != 2 || f.State != "pending" {
				t.Fatalf("first chunk: %+v", f.File)
			}
			stage := filepath.Join(base, ".roomusic-staging", "batch", "folder", "file")
			assertUploadFile(t, stage, "up")
			// 模拟数据库未提交的多余字节，恢复时从已持久化的偏移和摘要状态继续。
			writeUploadFixture(t, stage, []byte("upuncommitted"))
			if err := appendChunk(base, "batch", &f, []byte("load")); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte("upload"))
			if f.Received != 6 || f.State != tc.completeState || !bytes.Equal(f.digest, digest[:]) {
				t.Fatalf("resumed file: %+v, digest=%x", f.File, f.digest)
			}
			if tc.claimedAtPublish {
				original = claim()
			}
			if tc.publishState == "" {
				if err := discardFile(base, "batch", f); err != nil {
					t.Fatal(err)
				}
			} else {
				if state, err := publishFile(base, "batch", f); err != nil || state != tc.publishState {
					t.Fatalf("publish: state=%q, err=%v", state, err)
				}
			}
			if original != nil {
				current, err := os.Stat(dest)
				if err != nil || !os.SameFile(original, current) {
					t.Fatalf("已有目标被替换：%v", err)
				}
			} else {
				assertUploadMode(t, dest, 0644)
				assertUploadMode(t, filepath.Dir(dest), 0755)
				assertUploadMode(t, filepath.Join(base, "Album"), 0755)
			}
			assertUploadFile(t, dest, tc.want)
			if !tc.claimedAtPublish {
				assertUploadAbsent(t, stage)
			}
			if err := removeStaging(base, "batch", ""); err != nil {
				t.Fatal(err)
			}
			assertUploadAbsent(t, filepath.Join(base, staging))
		})
	}
}

func TestUploadPublishOwnerNewDirectories(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("需要以 root 运行才能为测试根目录设置其他用户的属主和属组")
	}
	const uid, gid = 1234, 2345
	base := t.TempDir()
	if err := os.Chown(base, uid, gid); err != nil {
		t.Fatal(err)
	}

	dest := publishUploadFixture(t, base, "专辑/CD1/01.flac")
	assertUploadOwner(t, filepath.Join(base, "专辑"), uid, gid)
	assertUploadOwner(t, filepath.Dir(dest), uid, gid)
	assertUploadOwner(t, dest, uid, gid)
}

func TestUploadPublishOwnerExistingDirectory(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("需要以 root 运行才能为测试目标目录设置其他用户的属主和属组")
	}
	const uid, gid = 3456, 4567
	base := t.TempDir()
	album := filepath.Join(base, "专辑")
	if err := os.Mkdir(album, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(album, uid, gid); err != nil {
		t.Fatal(err)
	}

	dest := publishUploadFixture(t, base, "专辑/01.flac")
	assertUploadOwner(t, album, uid, gid)
	assertUploadOwner(t, dest, uid, gid)
}

func TestUploadPublishOwnerNonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("需要以非 root 身份运行以验证普通用户的上传属主")
	}
	uid, gid := os.Geteuid(), os.Getegid()
	base := t.TempDir()
	dest := publishUploadFixture(t, base, "专辑/CD1/01.flac")
	assertUploadOwner(t, filepath.Join(base, "专辑"), uid, gid)
	assertUploadOwner(t, filepath.Dir(dest), uid, gid)
	assertUploadOwner(t, dest, uid, gid)
}

func TestUploadPublishRejectsNewSymlink(t *testing.T) {
	base, outside := t.TempDir(), t.TempDir()
	f := storedFile{File: File{ID: "file", RelativePath: "Album/01.flac", Size: 1}, folder: "folder"}
	if err := appendChunk(base, "batch", &f, []byte("a")); err != nil || f.State != "staged" {
		t.Fatalf("期望文件已暂存，得到 %+v，错误 %v", f.File, err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "Album")); err != nil {
		t.Fatal(err)
	}
	if _, err := publishFile(base, "batch", f); !errors.Is(err, errInvalid) {
		t.Fatalf("发布应拒绝暂存后出现的符号链接，得到 %v", err)
	}
	assertUploadAbsent(t, filepath.Join(outside, "01.flac"))
}

func TestUploadRemoveStaging(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"cancelled", "keep"} {
		f := storedFile{File: File{ID: "file", RelativePath: "Album/01.flac", Size: 2}, folder: name}
		if err := appendChunk(base, "batch", &f, []byte("a")); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeStaging(base, "batch", "cancelled"); err != nil {
		t.Fatal(err)
	}
	batch := filepath.Join(base, ".roomusic-staging", "batch")
	assertUploadAbsent(t, filepath.Join(batch, "cancelled"))
	assertUploadFile(t, filepath.Join(batch, "keep", "file"), "a")
	if err := removeStaging(base, "batch", ""); err != nil {
		t.Fatal(err)
	}
	assertUploadAbsent(t, filepath.Join(base, staging))
}

func assertUploadAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("路径应不存在 %q：%v", name, err)
	}
}

func writeUploadFixture(t *testing.T, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(name, content, 0644); err != nil {
		t.Fatal(err)
	}
}

func publishUploadFixture(t *testing.T, base, relative string) string {
	t.Helper()
	const batch, folder, fileID, content = "batch", "folder", "file", "upload"
	stage := filepath.Join(staging, batch, folder)
	dir, err := openDir(base, stage, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	writeUploadFixture(t, filepath.Join(base, stage, fileID), []byte(content))
	digest := sha256.Sum256([]byte(content))
	f := storedFile{
		File:   File{ID: fileID, RelativePath: relative, Size: int64(len(content))},
		folder: folder,
		digest: digest[:],
	}
	if state, err := publishFile(base, batch, f); err != nil || state != "published" {
		t.Fatalf("发布状态为 %q，预期 published，错误 %v", state, err)
	}
	dest := filepath.Join(base, relative)
	assertUploadFile(t, dest, content)
	return dest
}

func assertUploadOwner(t *testing.T, name string, uid, gid int) {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Stat(name, &stat); err != nil {
		t.Fatal(err)
	}
	if int(stat.Uid) != uid || int(stat.Gid) != gid {
		t.Errorf("%s 的属主为 %d:%d，预期 %d:%d", name, stat.Uid, stat.Gid, uid, gid)
	}
}

func assertUploadFile(t *testing.T, name, want string) {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil || string(content) != want {
		t.Fatalf("%s: content=%q, err=%v, want %q", name, content, err, want)
	}
}

func assertUploadMode(t *testing.T, name string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s: mode=%#o, want %#o", name, got, want)
	}
}
