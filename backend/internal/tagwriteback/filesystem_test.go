package tagwriteback

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestWritebackPropertyValues(t *testing.T) {
	for _, test := range []struct {
		keys            map[string]string
		field, key, raw string
		want            []string
	}{
		{releaseKeys, "title", "ALBUM", `"合成专辑"`, []string{"合成专辑"}},
		{releaseKeys, "release_date", "DATE", `"2025-03-01"`, []string{"2025-03-01"}},
		{releaseKeys, "year", "DATE", `2024`, []string{"2024"}},
		{releaseKeys, "artwork", "ARTWORK", `{"ref":"cover"}`, []string{"cover"}},
		{trackKeys, "works", "WORK", `[{"title":"上"},{"title":"下"}]`, []string{"上", "下"}},
		{trackKeys, "artists", "ARTISTS", `["乙","甲"]`, []string{"乙", "甲"}},
		{trackKeys, "disc_number", "DISCNUMBER", `2`, []string{"2"}},
		{trackKeys, "lyrics", "LYRICS", `""`, nil},
		{trackKeys, "isrc", "ISRC", `null`, nil},
		{roleKeys, "composer", "COMPOSER", `"作曲"`, []string{"作曲"}},
	} {
		values, err := propertyValues(test.keys[test.field], []byte(test.raw))
		checkWriteback(t, err)
		if test.keys[test.field] != test.key || !slices.Equal(values, test.want) {
			t.Errorf("%s 映射为 %s=%v，期望 %s=%v", test.field, test.keys[test.field], values, test.key, test.want)
		}
	}
}

func TestWritebackSidecarAndExplicitEmpty(t *testing.T) {
	name := filepath.Join(t.TempDir(), "song.flac")
	checkWriteback(t, os.WriteFile(name, parsertest.FLACWithAudio(t, [16]byte{1}, make([]byte, 4096), "TITLE=Demo", "LYRICS=Embedded", "ISRC=Old"), 0600))
	checkWriteback(t, os.WriteFile(filepath.Join(filepath.Dir(name), "song.lrc"), []byte("[00:01]Sidecar"), 0600))
	service := New(nil, t.TempDir())
	prepared := inspectAudio(t, service, name, tags{"LYRICS": {"Edited"}, "ISRC": nil})
	if !reflect.DeepEqual(prepared.item.Changes, []Change{{Field: "ISRC", Before: []string{"Old"}, After: []string{}}}) {
		t.Fatalf("旁挂歌词或删除差异错误 %+v", prepared.item.Changes)
	}
	file, err := os.OpenFile(name, os.O_RDWR, 0)
	checkWriteback(t, err)
	defer file.Close()
	checkWriteback(t, service.modify(prepared, file))
	if got := readTags(t, name); !reflect.DeepEqual(got, tags{"TITLE": {"Demo"}, "LYRICS": {"Embedded"}}) {
		t.Fatalf("删除后标签错误 %v", got)
	}
}

func TestWritebackPathBoundary(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	checkWriteback(t, os.MkdirAll(filepath.Join(root, "album"), 0700))
	outside := filepath.Join(base, "other.mp3")
	checkWriteback(t, os.WriteFile(outside, id3Audio("mp3", 3), 0600))
	checkWriteback(t, os.Symlink(base, filepath.Join(root, "dir")))
	checkWriteback(t, os.Symlink(outside, filepath.Join(root, "album", "file.mp3")))
	for _, relative := range []string{"../other.mp3", "album/../../other.mp3", outside, "dir/other.mp3", "album/file.mp3"} {
		if opened, err := openSource(root, relative); err == nil {
			opened.close()
			t.Errorf("允许越界或链接 %q", relative)
		}
	}
}

func TestWritebackPrepareSafety(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "song.flac")
	original := parsertest.FLACWithAudio(t, [16]byte{1}, make([]byte, 4096), "TITLE=Demo")
	checkWriteback(t, os.WriteFile(name, original, 0600))
	service := New(nil, t.TempDir())
	prepared := inspectAudio(t, service, name, tags{"TITLE": {"Edited"}})
	prepared.item.fingerprint = "wrong"
	prepared.pending.Temp = ".roomusic-tagwrite-" + uuid.New()
	if err := service.prepareCopy(t.Context(), prepared); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("指纹检查 %v", err)
	}
	temp := filepath.Join(root, prepared.pending.Temp)
	if !bytes.Equal(readAudio(t, name), original) || !slices.Equal(readTags(t, temp)["TITLE"], []string{"Edited"}) {
		t.Fatal("指纹核对前写入了原文件，或没有完成副本")
	}
	info, err := os.Stat(temp)
	checkWriteback(t, err)
	stat := info.Sys().(*syscall.Stat_t)
	prepared.pending.Device, prepared.pending.Inode = uint64(stat.Dev), stat.Ino
	prepared.pending.NewSize, prepared.pending.NewNS = info.Size(), info.ModTime().UnixNano()
	prepared.pending.OldSize, prepared.pending.OldNS = prepared.opened.info.Size(), prepared.opened.info.ModTime().UnixNano()
	changed := append(original, 1)
	checkWriteback(t, os.WriteFile(name, changed, 0600))
	if err := prepared.replace(); !errors.Is(err, errSourceChanged) || !bytes.Equal(readAudio(t, name), changed) {
		t.Fatalf("未放弃已变化的文件 %v", err)
	}
	checkWriteback(t, prepared.unlink())
	if _, err := os.Stat(temp); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("临时文件清理失败 %v", err)
	}
}

// TestWritebackSidecarLyricsFollowsScanRule 确认写回判断同名外置歌词的规则与扫描一致（见 library 的 sidecar_lyrics_test）：
// 扫描认作外置歌词时保留、不写内嵌歌词；扫描不采用时照常写入。
func TestWritebackSidecarLyricsFollowsScanRule(t *testing.T) {
	for _, test := range []struct {
		name, audio string
		sidecars    []string
		kept        bool
	}{
		{"精确名", "Song.flac", []string{"Song.lrc"}, true},
		{"扩展名大小写", "Song.flac", []string{"Song.LRC"}, true},
		{"主名大小写", "Song.flac", []string{"song.lrc"}, true},
		{"NFC 对 NFD", "Café.flac", []string{"Cafe\u0301.LRC"}, true},
		{"NFD 对 NFC", "Cafe\u0301.flac", []string{"CAFÉ.lrc"}, true},
		{"精确名优先于多个变体", "Song.flac", []string{"Song.lrc", "song.lrc", "SONG.LRC"}, true},
		{"多个变体无精确名", "Song.flac", []string{"song.lrc", "SONG.LRC"}, false},
		{"只去掉最后扩展名", "a.b.flac", []string{"a.b.lrc"}, true},
		{"不含音频扩展名", "Song.flac", []string{"Song.flac.lrc"}, false},
		{"不是 lrc", "Song.flac", []string{"Song.txt"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			name := filepath.Join(dir, test.audio)
			checkWriteback(t, os.WriteFile(name, parsertest.FLACWithAudio(t, [16]byte{1}, make([]byte, 4096), "TITLE=Demo", "LYRICS=Embedded"), 0600))
			for _, sidecar := range test.sidecars {
				checkWriteback(t, os.WriteFile(filepath.Join(dir, sidecar), []byte("[00:01]Sidecar"), 0600))
			}
			prepared := inspectAudio(t, New(nil, t.TempDir()), name, tags{"LYRICS": {"Edited"}})
			kept := slices.Contains(prepared.item.Kept, KeptField{Field: "LYRICS", Reason: "sidecar_lyrics"})
			_, desired := prepared.item.desired["LYRICS"]
			if kept != test.kept || desired == test.kept {
				t.Fatalf("外置歌词判断 kept=%v desired=%v，期望 kept=%v", kept, desired, test.kept)
			}
		})
	}
}
