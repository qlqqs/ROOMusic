package tagwriteback

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
)

func checkWriteback(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func readAudio(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	checkWriteback(t, err)
	return data
}

func readTags(t *testing.T, name string) tags {
	t.Helper()
	values, err := taglib.ReadTags(name)
	checkWriteback(t, err)
	return values
}

func id3Audio(ext string, version byte) []byte {
	var header []byte
	if version != 0 {
		frame := []byte("TIT2\x00\x00\x00\x05\x00\x00\x00Demo")
		if version == 2 {
			frame = []byte("TT2\x00\x00\x05\x00Demo")
		}
		header = parsertest.ID3v23(frame)
		header[3] = version
	}
	payload := make([]byte, 8192)
	order := binary.LittleEndian
	switch ext {
	case "mp3":
		frame := make([]byte, 417)
		copy(frame, "\xff\xfb\x90\x00")
		return append(header, bytes.Repeat(frame, 8)...)
	case "aiff":
		var chunks [][]byte
		if len(header) != 0 {
			chunks = append(chunks, parsertest.AIFFChunk("ID3 ", header))
		}
		return parsertest.AIFF("", 44100, 16, 2, 2048, payload, chunks...)
	case "wav":
		body := []byte("WAVEfmt \x10\x00\x00\x00\x01\x00\x02\x00\x44\xac\x00\x00\x10\xb1\x02\x00\x04\x00\x10\x00data")
		body = append(order.AppendUint32(body, uint32(len(payload))), payload...)
		if len(header) != 0 {
			body = append(order.AppendUint32(append(body, "ID3 "...), uint32(len(header))), header...)
			if len(header)%2 != 0 {
				body = append(body, 0)
			}
		}
		return append(order.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
	case "dsf":
		data := make([]byte, 92)
		copy(data, "DSD ")
		copy(data[28:], "fmt ")
		copy(data[80:], "data")
		for offset, value := range map[int]uint64{4: 28, 12: uint64(len(data) + len(payload) + len(header)), 32: 52, 64: uint64(len(payload) * 4), 84: uint64(len(payload) + 12)} {
			order.PutUint64(data[offset:], value)
		}
		for offset, value := range map[int]uint32{40: 1, 48: 2, 52: 2, 56: 2822400, 60: 1, 72: 4096} {
			order.PutUint32(data[offset:], value)
		}
		if len(header) != 0 {
			order.PutUint64(data[20:], uint64(len(data)+len(payload)))
		}
		return append(append(data, payload...), header...)
	}
	panic(ext)
}

func inspectAudio(t *testing.T, service *Service, name string, desired tags) *preparedFile {
	t.Helper()
	info, err := os.Stat(name)
	checkWriteback(t, err)
	item := &source{File: File{RelativePath: filepath.Base(name)}, base: filepath.Dir(name), size: info.Size(), modified: info.ModTime().Truncate(time.Microsecond), desired: desired}
	opened, reason := service.inspect(item)
	if opened != nil {
		t.Cleanup(opened.close)
	}
	if reason != "" {
		t.Fatalf("检查失败 %s", reason)
	}
	return &preparedFile{item: item, opened: opened, original: snapshot{Tags: opened.current}, pending: pending{Written: tags{}}}
}

func checkID3(t *testing.T, name string, version byte, want tags) {
	t.Helper()
	raw := readAudio(t, name)
	var got byte
	if offset := bytes.Index(raw, []byte("ID3")); offset >= 0 && offset+4 < len(raw) {
		if string(raw[offset:offset+4]) == "ID3 " {
			offset += 8
		}
		got = raw[offset+3]
	}
	if got != version {
		t.Errorf("ID3 主版本为 %d，期望 %d", got, version)
	}
	if actual := readTags(t, name); !reflect.DeepEqual(actual, want) {
		t.Errorf("标签为 %v，期望 %v", actual, want)
	}
}

func TestWritebackID3Versions(t *testing.T) {
	for _, ext := range []string{"mp3", "wav", "aiff", "dsf"} {
		for _, version := range []byte{0, 2, 3, 4} {
			t.Run(fmt.Sprintf("%s/v%d", ext, version), func(t *testing.T) {
				name := filepath.Join(t.TempDir(), "song."+ext)
				checkWriteback(t, os.WriteFile(name, id3Audio(ext, version), 0600))
				original := tags{}
				if version != 0 {
					original["TITLE"] = []string{"Demo"}
				}
				checkID3(t, name, version, original)
				service := New(nil, t.TempDir())
				prepared := inspectAudio(t, service, name, tags{"TITLE": {"Edited"}, "GENRE": {"Jazz", "Soul"}})
				if ext == "wav" {
					wave, err := waveMetadata(prepared.opened.file, prepared.item.size)
					checkWriteback(t, err)
					prepared.original.Wave, err = service.storeBlob(wave)
					checkWriteback(t, err)
				}
				file, err := os.OpenFile(name, os.O_RDWR, 0)
				checkWriteback(t, err)
				defer file.Close()
				checkWriteback(t, service.modify(prepared, file))
				want := tags{"TITLE": {"Edited"}, "GENRE": {"Jazz; Soul"}}
				if version == 4 {
					want["GENRE"] = []string{"Jazz", "Soul"}
				}
				checkID3(t, name, max(version, 3), want)
				restore := inspectAudio(t, service, name, tags{"TITLE": original["TITLE"], "GENRE": nil})
				restore.pending.Restore = true
				restore.original = prepared.original
				checkWriteback(t, service.modify(restore, file))
				restoredVersion := version
				// WAV 按原字节恢复 v2.2。MP3、AIFF 和 DSF 由 TagLib 重写，它只能写 v2.3 或 v2.4。
				if version == 2 && ext != "wav" {
					restoredVersion = 3
				}
				checkID3(t, name, restoredVersion, original)
			})
		}
	}
}

func TestWritebackMP3TailTags(t *testing.T) {
	for _, tails := range []bool{false, true} {
		t.Run(fmt.Sprintf("已有尾标签=%t", tails), func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "song.mp3")
			raw := id3Audio("mp3", 3)
			if tails {
				raw = append(raw, parsertest.APEv2(2000, true, parsertest.APEv2Item{Key: "Title", Value: []byte("Demo")})...)
				footer := make([]byte, 128)
				copy(footer, "TAGDemo")
				footer[127] = 255
				raw = append(raw, footer...)
			}
			checkWriteback(t, os.WriteFile(name, raw, 0600))
			for _, title := range []string{"Edited", "Demo"} {
				checkWriteback(t, taglib.WriteTags(name, tags{"TITLE": {title}}, 0))
				raw = readAudio(t, name)
				footer := raw[len(raw)-128:]
				ape := bytes.Index(raw, []byte("APETAGEX"))
				if bytes.HasPrefix(footer, []byte("TAG")) != tails || (ape >= 0) != tails {
					t.Fatalf("ID3v1 或 APE 存在性变化，原值 %v", tails)
				}
				if tails && string(bytes.TrimRight(footer[3:33], "\x00 ")) != title {
					t.Errorf("ID3v1 标题未同步为 %q", title)
				}
				if tails {
					body := raw[ape+32 : len(raw)-128-32]
					if len(body) < 8 || !bytes.EqualFold(body[8:], []byte("Title\x00"+title)) || binary.LittleEndian.Uint32(body) != uint32(len(title)) {
						t.Errorf("APE 标题未同步为 %q，实际条目 %q", title, body)
					}
				}
				if !slices.Equal(readTags(t, name)["TITLE"], []string{title}) {
					t.Errorf("标题未同步为 %q", title)
				}
			}
		})
	}
}
