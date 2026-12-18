package tagwriteback

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

func TestWritebackRejectsDamagedFrames(t *testing.T) {
	frames := bytes.Repeat([]byte{0x25, 0x37, 0x49}, 4096)
	md5 := [16]byte{1, 2, 3}
	for ext, original := range map[string][]byte{
		"flac": parsertest.FLACWithAudio(t, md5, frames, "TITLE=Demo"),
		"ape":  parsertest.APE(md5, frames),
	} {
		t.Run(ext, func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "song."+ext)
			checkWriteback(t, os.WriteFile(name, original, 0600))
			service := New(nil, t.TempDir())
			prepared := inspectAudio(t, service, name, tags{"TITLE": {"Edited"}})
			checkWriteback(t, service.snapshotFile(t.Context(), prepared, priorFile{}))
			temp := filepath.Join(filepath.Dir(name), prepared.pending.Temp)
			service.WithFileIDKeys(func() map[string][]string {
				data := readAudio(t, temp)
				start := bytes.Index(data, frames)
				if start < 0 || !slices.Equal(readTags(t, temp)["TITLE"], []string{"Edited"}) {
					t.Fatal("未找到已改标签的完整副本")
				}
				offset := start + len(frames)/2
				file, err := os.OpenFile(temp, os.O_WRONLY, 0)
				checkWriteback(t, err)
				_, err = file.WriteAt([]byte{data[offset] ^ 1}, int64(offset))
				checkWriteback(t, errors.Join(err, file.Close()))
				return nil
			})
			if err := service.prepareCopy(t.Context(), prepared); !errors.Is(err, fs.ErrInvalid) {
				t.Fatalf("损坏音频帧的副本未被拒绝：%v", err)
			}
			if bytes.Contains(readAudio(t, temp), frames) || audioFingerprint(t, temp) != prepared.item.fingerprint {
				t.Fatal("损坏副本应只改变帧内容，不改变扫描指纹")
			}
			if prepared.pending.Inode != 0 || !bytes.Equal(original, readAudio(t, name)) {
				t.Fatal("损坏副本获得了发布身份或原文件已改变")
			}
		})
	}
}

func TestWritebackDistinctMP3Tags(t *testing.T) {
	name := filepath.Join(t.TempDir(), "song.mp3")
	ape := parsertest.APEv2(2000, true, parsertest.APEv2Item{Key: "TITLE", Value: []byte("Ape title")},
		parsertest.APEv2Item{Key: "Unique", Value: []byte("Only in APE")})
	footer := make([]byte, 128)
	copy(footer, "TAGLegacy")
	copy(footer[33:], "Legacy artist")
	footer[127] = 255
	tails := append(ape, footer...)
	checkWriteback(t, os.WriteFile(name, append(id3Audio("mp3", 3), tails...), 0600))
	service := New(nil, t.TempDir())
	prepared := inspectAudio(t, service, name, tags{"TITLE": {"Edited"}})
	checkWriteback(t, service.snapshotFile(t.Context(), prepared, priorFile{}))
	checkWriteback(t, service.prepareCopy(t.Context(), prepared))
	checkWriteback(t, prepared.replace())
	raw := readAudio(t, name)
	start := bytes.Index(raw, []byte("APETAGEX"))
	if start < 0 || !slices.Equal(readTags(t, name)["TITLE"], []string{"Edited"}) {
		t.Fatal("未更新主标题或丢失 APE")
	}
	body, legacy := raw[start:len(raw)-128], raw[len(raw)-128:]
	if !bytes.Contains(body, []byte("TITLE\x00Edited")) || !bytes.Contains(body, []byte("Unique\x00Only in APE")) ||
		!bytes.HasPrefix(legacy, []byte("TAGEdited\x00")) || !bytes.Equal(legacy[33:], footer[33:]) {
		t.Fatalf("尾标签未按键更新：%q %q", body, legacy)
	}
	restore := inspectAudio(t, service, name, tags{"TITLE": {"Demo"}})
	restore.original, restore.pending.Restore = prepared.original, true
	restore.pending.Temp = prepared.pending.Temp
	restore.pending.OldSize, restore.pending.OldNS = restore.opened.info.Size(), restore.opened.info.ModTime().UnixNano()
	restore.item.fingerprint = prepared.item.fingerprint
	checkWriteback(t, service.prepareCopy(t.Context(), restore))
	checkWriteback(t, restore.replace())
	if !slices.Equal(readTags(t, name)["TITLE"], []string{"Demo"}) || !bytes.HasSuffix(readAudio(t, name), tails) {
		t.Fatal("主标题或两份独立尾标签未恢复原值")
	}
}
