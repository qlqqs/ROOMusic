package tagwriteback

import (
	"encoding/binary"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func dffAudio() []byte {
	chunk := func(id string, body []byte) []byte {
		data := binary.BigEndian.AppendUint64([]byte(id), uint64(len(body)))
		data = append(data, body...)
		if len(body)%2 != 0 {
			data = append(data, 0)
		}
		return data
	}
	props := append([]byte("SND "), chunk("FS  ", binary.BigEndian.AppendUint32(nil, 2822400))...)
	props = append(props, chunk("CHNL", []byte("\x00\x02SLFTSRGT"))...)
	props = append(props, chunk("CMPR", []byte("DSD \x00"))...)
	body := append([]byte("DSD "), chunk("FVER", []byte{1, 5, 0, 0})...)
	body = append(body, chunk("PROP", props)...)
	return chunk("FRM8", append(body, chunk("DSD ", make([]byte, 8192))...))
}

func audioFingerprint(t *testing.T, name string) string {
	t.Helper()
	file, err := os.Open(name)
	checkWriteback(t, err)
	defer file.Close()
	info, err := file.Stat()
	checkWriteback(t, err)
	sum, err := parser.ContentFingerprintOf(t.Context(), filepath.Ext(name), file, info.Size())
	checkWriteback(t, err)
	if sum == "" {
		t.Fatal("内容指纹为空")
	}
	return sum
}

func TestPostgreSQLTagWritebackFormats(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	formats := []string{"mp3", "flac", "m4a", "alac.m4a", "ogg", "opus", "wav", "aiff", "ape", "wv", "dsf", "dff"}
	for index, ext := range formats {
		dir := filepath.Join(fixture.dir, fmt.Sprintf("album-%02d", index))
		checkWriteback(t, os.Mkdir(dir, 0700))
		name := filepath.Join(dir, "01."+ext)
		switch ext {
		case "ape":
			checkWriteback(t, os.WriteFile(name, parsertest.APE([16]byte{}, make([]byte, 8192)), 0600))
		case "dsf":
			checkWriteback(t, os.WriteFile(name, id3Audio("dsf", 0), 0600))
		case "dff":
			checkWriteback(t, os.WriteFile(name, dffAudio(), 0600))
		case "alac.m4a":
			writeTone(t, name, index+1, "-c:a", "alac")
		case "m4a":
			writeTone(t, name, index+1, "-c:a", "aac")
		case "mp3":
			writeTone(t, name, index+1, "-id3v2_version", "3")
		default:
			writeTone(t, name, index+1)
		}
	}
	fixture.scan(t, library.ScanModeFull)
	fixture.exec(t, `UPDATE catalog_field_layers SET shown=false WHERE track_id IS NULL AND field='title';
	 INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
	 SELECT id,'title','manual','',1,'"Corrected"',true,true FROM releases`)
	for index, ext := range formats {
		t.Run(ext, func(t *testing.T) {
			relative := fmt.Sprintf("album-%02d/01.%s", index, ext)
			name := filepath.Join(fixture.dir, relative)
			id := fixture.scalar(t, `SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.relative_path=$1`, relative)
			before := readTags(t, name)
			sum := audioFingerprint(t, name)
			batch := BatchRequest{RunID: uuid.New(), ReleaseIDs: []string{id}, Limit: 20}
			result, err := fixture.service.WriteBatch(ctx, batch)
			checkWriteback(t, err)
			want := maps.Clone(before)
			want["ALBUM"] = []string{"Corrected"}
			if got := readTags(t, name); result.Summary.ChangedFiles != 1 || !reflect.DeepEqual(got, want) || audioFingerprint(t, name) != sum {
				t.Fatalf("写入结果 %+v，读回 %v，期望 %v", result, got, want)
			}
			batch.RestoreRunID, batch.RunID = batch.RunID, uuid.New()
			result, err = fixture.service.RestoreBatch(ctx, batch)
			checkWriteback(t, err)
			if got := readTags(t, name); result.Summary.ChangedFiles != 1 || !reflect.DeepEqual(got, before) || audioFingerprint(t, name) != sum {
				t.Fatalf("恢复结果 %+v，读回 %v，期望 %v", result, got, before)
			}
		})
	}
}
