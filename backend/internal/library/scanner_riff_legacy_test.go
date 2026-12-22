package library

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// riffLegacyWAV 组装只有 GBK LIST/INFO 的最小 WAV：fmt、data、LIST/INFO。
func riffLegacyWAV(t *testing.T, track int, title, album, artist string) []byte {
	t.Helper()
	chunk := func(id string, payload []byte) []byte {
		data := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(payload)))
		data = append(data, payload...)
		if len(payload)%2 == 1 {
			data = append(data, 0)
		}
		return data
	}
	gbk := func(value string) []byte {
		encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(value))
		if err != nil {
			t.Fatalf("GBK 编码 %q：%v", value, err)
		}
		return append(encoded, 0)
	}
	format := make([]byte, 16)
	binary.LittleEndian.PutUint16(format[0:2], 1)
	binary.LittleEndian.PutUint16(format[2:4], 2)
	binary.LittleEndian.PutUint32(format[4:8], 44100)
	binary.LittleEndian.PutUint32(format[8:12], 176400)
	binary.LittleEndian.PutUint16(format[12:14], 4)
	binary.LittleEndian.PutUint16(format[14:16], 16)
	info := bytes.Join([][]byte{
		[]byte("INFO"),
		chunk("INAM", gbk(title)),
		chunk("IPRD", gbk(album)),
		chunk("IART", gbk(artist)),
		chunk("IAAR", gbk(artist)),
		chunk("ITRK", []byte(fmt.Sprintf("%d\x00", track))),
	}, nil)
	body := bytes.Join([][]byte{
		[]byte("WAVE"),
		chunk("fmt ", format),
		chunk("data", []byte{byte(track), 2, 3, 4}),
		chunk("LIST", info),
	}, nil)
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
}

func TestScannerRIFFLegacyInfoDecodesPerRelease(t *testing.T) {
	root := t.TempDir()
	const album, artist = "一天到晚游泳的魚", "張雨生"
	titles := []string{"我的未來不是夢", "大海", "一天到晚游泳的魚"}
	var observations []ingest.SourceObservation
	for i, title := range titles {
		relative := fmt.Sprintf("Album/%02d.wav", i+1)
		observation := parseMergeLosslessObservation(t, root, relative, riffLegacyWAV(t, i+1, title, album, artist))
		for _, field := range []string{"title", "album", "artist"} {
			if observation.FieldSources[field] != "garbled" || observation.InferredFields[field] {
				t.Fatalf("%s 的 %s 应作为疑似旧编码交给发行判定：来源 %v，推断 %v", relative, field, observation.FieldSources, observation.InferredFields)
			}
		}
		observations = append(observations, observation)
	}
	candidates := ingest.OrganizeObservations(observations)
	if len(candidates) != 1 || len(candidates[0].Mediums[1]) != len(titles) {
		t.Fatalf("同一目录的 WAV 应归为一个发行：%+v", candidates)
	}
	candidate := candidates[0]
	if candidate.Title != album || candidate.Artist != artist {
		t.Fatalf("发行标题与艺人应按 GBK 解码：标题=%q 艺人=%q", candidate.Title, candidate.Artist)
	}
	for _, track := range candidate.Mediums[1] {
		observation := track.Observation
		want := titles[track.Position-1]
		if observation.Title != want || observation.Album != album || observation.Artist != artist {
			t.Fatalf("第 %d 轨应解为 GBK：标题=%q 专辑=%q 艺人=%q", track.Position, observation.Title, observation.Album, observation.Artist)
		}
		for _, field := range []string{"title", "album", "artist"} {
			if observation.FieldSources[field] != "legacy_encoding" {
				t.Fatalf("第 %d 轨 %s 的来源 = %q，期望 legacy_encoding", track.Position, field, observation.FieldSources[field])
			}
		}
		if observation.ScanTags != nil && observation.ScanTags.LegacyEncodings != nil {
			t.Fatalf("唯一编码时不应留下候选编码：%v", *observation.ScanTags.LegacyEncodings)
		}
		decodedArtist := false
		for _, evidence := range observation.ArtistTagEvidence {
			if evidence.Role == "track_artist" {
				decodedArtist = evidence.TagKey == "IART" && evidence.RawValue == artist
			}
		}
		if !decodedArtist {
			t.Fatalf("第 %d 轨的艺人证据应换成 GBK 解码值：%+v", track.Position, observation.ArtistTagEvidence)
		}
	}
}
