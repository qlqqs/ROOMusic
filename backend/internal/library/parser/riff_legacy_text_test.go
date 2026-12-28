package parser

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// 用户样本里的 GBK 原字节：“一天到晚游泳的魚”与“張雨生”。
var (
	riffGBKTitle  = []byte{0xd2, 0xbb, 0xcc, 0xec, 0xb5, 0xbd, 0xcd, 0xed, 0xd3, 0xce, 0xd3, 0xbe, 0xb5, 0xc4, 0xf4, 0x7e}
	riffGBKArtist = []byte{0x8f, 0x88, 0xd3, 0xea, 0xc9, 0xfa}
)

func riffGBK(t *testing.T, value string) []byte {
	t.Helper()
	encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(value))
	if err != nil {
		t.Fatalf("GBK 编码 %q：%v", value, err)
	}
	return encoded
}

// riffLatin1 是无编码文本按 Latin-1 逐字节读出的写法。
func riffLatin1(raw []byte) string {
	runes := make([]rune, len(raw))
	for i, b := range raw {
		runes[i] = rune(b)
	}
	return string(runes)
}

// riffUTF16Frame 组装 ID3v2.3 的 UTF-16（编码字节 1，带 BOM）文本帧。
func riffUTF16Frame(id, value string) []byte {
	payload := []byte{1, 0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(value)) {
		payload = binary.LittleEndian.AppendUint16(payload, unit)
	}
	return id3Frame(3, id, [2]byte{}, append(payload, 0, 0))
}

// riffInfo 组装 LIST/INFO 块，字段值以 NUL 结尾。
func riffInfo(fields ...[2][]byte) []byte {
	info := []byte("INFO")
	for _, field := range fields {
		info = append(info, testWAVChunk(string(field[0]), append(bytes.Clone(field[1]), 0))...)
	}
	return testWAVChunk("LIST", info)
}

func riffField(key string, value []byte) [2][]byte {
	return [2][]byte{[]byte(key), value}
}

// riffUserID3 复现用户样本的 `id3 ` 块：ID3v2.3，UTF-16 标题、艺人、专辑艺人、专辑与曲号。
func riffUserID3() []byte {
	tag := id3Tag(3, 0,
		riffUTF16Frame("TIT2", "一天到晚游泳的魚"),
		riffUTF16Frame("TPE1", "張雨生"),
		riffUTF16Frame("TPE2", "張雨生"),
		riffUTF16Frame("TALB", "一天到晚游泳的魚"),
		riffUTF16Frame("TRCK", "4"),
	)
	return testWAVChunk("id3 ", tag)
}

// riffUserInfo 复现用户样本的 GBK INFO：INAM、IPRD、IART、IAAR。
func riffUserInfo() []byte {
	return riffInfo(
		riffField("INAM", riffGBKTitle),
		riffField("IPRD", riffGBKTitle),
		riffField("IART", riffGBKArtist),
		riffField("IAAR", riffGBKArtist),
	)
}

func parseRIFFLegacyFixture(t *testing.T, name string, data []byte) AudioObservation {
	t.Helper()
	got, err := ParseAudioFile(writeFingerprintFixture(t, name, data))
	if err != nil {
		t.Fatalf("解析合成样本不应失败：%v", err)
	}
	return got
}

func requireLegacyArtistRaw(t *testing.T, got AudioObservation, field, tagKey string, raw []byte) {
	t.Helper()
	if got.ScanTags == nil {
		t.Fatalf("%s 缺少旧编码署名：ScanTags 为空", field)
	}
	want := []metadata.LegacyArtistPart{{Raw: raw, TagKey: tagKey}}
	if parts := got.ScanTags.LegacyArtistParts[field]; !reflect.DeepEqual(parts, want) {
		t.Fatalf("%s 的旧编码署名 = %+v，期望 %+v", field, parts, want)
	}
}

func TestRIFFLegacyWAVUserSampleID3WinsOverGBKInfo(t *testing.T) {
	// 用户样本的块顺序：fmt、data、id3、LIST/INFO。
	body := append([]byte("WAVE"), testWAVChunk("fmt ", testWAVFormat())...)
	body = append(body, testWAVChunk("data", make([]byte, 16))...)
	body = append(body, riffUserID3()...)
	body = append(body, riffUserInfo()...)
	data := append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)

	got := parseRIFFLegacyFixture(t, "04. 一天到晚游泳的魚.wav", data)
	if got.Title != "一天到晚游泳的魚" || got.Artist != "張雨生" || got.AlbumArtist != "張雨生" ||
		got.Album != "一天到晚游泳的魚" || got.TrackNumber != 4 {
		t.Fatalf("应取 ID3 值：标题=%q 艺人=%q 专辑艺人=%q 专辑=%q 曲号=%d",
			got.Title, got.Artist, got.AlbumArtist, got.Album, got.TrackNumber)
	}
	if len(got.LegacyText) != 0 {
		t.Fatalf("ID3 已给出正确值，不应残留旧编码原字节：%v", got.LegacyText)
	}
	if got.ScanTags != nil && len(got.ScanTags.LegacyArtistParts) != 0 {
		t.Fatalf("ID3 已给出艺人，INFO 的 GBK 艺人不应进入旧编码署名：%+v", got.ScanTags.LegacyArtistParts)
	}
	for _, evidence := range got.ArtistTagEvidence {
		if evidence.Role == "track_artist" && evidence.RawValue != "張雨生" {
			t.Fatalf("同角色的 INFO 艺人不应补入证据：%+v", got.ArtistTagEvidence)
		}
	}
}

func TestRIFFLegacyWAVOnlyGBKInfoKeepsRawBytes(t *testing.T) {
	genre := riffGBK(t, "华语流行")
	lyricist := riffGBK(t, "陈乐融")
	data := artworkWAV(riffInfo(
		riffField("INAM", riffGBKTitle),
		riffField("IPRD", riffGBKTitle),
		riffField("IART", riffGBKArtist),
		riffField("IAAR", riffGBKArtist),
		riffField("IGNR", genre),
		riffField("IWRI", lyricist),
		riffField("ITRK", []byte("4")),
	))
	got := parseRIFFLegacyFixture(t, "track.wav", data)
	if !bytes.Equal(got.LegacyText["title"], riffGBKTitle) || !bytes.Equal(got.LegacyText["album"], riffGBKTitle) {
		t.Fatalf("标题、专辑应记 GBK 原字节：%x / %x", got.LegacyText["title"], got.LegacyText["album"])
	}
	if !bytes.Equal(got.LegacyText["artist"], riffGBKArtist) {
		t.Fatalf("全由 Latin 署名组成的艺人应记原字节：%x", got.LegacyText["artist"])
	}
	requireLegacyArtistRaw(t, got, "artist", "IART", riffGBKArtist)
	if got.TrackNumber != 4 {
		t.Fatalf("ASCII 曲号应照常读取：%d", got.TrackNumber)
	}
	// 流派、作词等其余字段与 ID3 编码字节 0 一致，按 Latin-1 读出。
	if !slices.Equal(got.Genres, []string{riffLatin1(genre)}) {
		t.Fatalf("流派应按 Latin-1 读出：%q", got.Genres)
	}
	if !slices.ContainsFunc(got.Credits, func(c metadata.Credit) bool {
		return c.Role == "lyricist" && c.Name == riffLatin1(lyricist)
	}) {
		t.Fatalf("作词应按 Latin-1 读出：%+v", got.Credits)
	}
	for _, value := range []string{got.Title, got.Album, got.Artist} {
		if !utf8.ValidString(value) {
			t.Fatalf("展示值不是合法 UTF-8：%q", value)
		}
	}
	for _, evidence := range got.ArtistTagEvidence {
		if !utf8.ValidString(evidence.RawValue) {
			t.Fatalf("署名证据不是合法 UTF-8：%+v", evidence)
		}
	}
}

func TestRIFFLegacyWAVInfoArtistMarkFollowsMergedEvidence(t *testing.T) {
	// ID3 只有标题和作曲：INFO 的 GBK 艺人补在作曲证据之后，Latin 标记仍要落在艺人那一条。
	tag := id3Tag(3, 0, riffUTF16Frame("TIT2", "一天到晚游泳的魚"), riffUTF16Frame("TCOM", "張雨生"))
	id3Chunk := testWAVChunk("id3 ", tag)
	infoChunk := riffInfo(riffField("IART", riffGBKArtist))
	var baseline *AudioObservation
	for _, testCase := range []struct {
		name   string
		chunks [][]byte
	}{
		{"INFO在ID3之前", [][]byte{infoChunk, id3Chunk}},
		{"INFO在ID3之后", [][]byte{id3Chunk, infoChunk}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := parseRIFFLegacyFixture(t, "track.wav", artworkWAV(testCase.chunks...))
			if got.Title != "一天到晚游泳的魚" || len(got.LegacyText["title"]) != 0 {
				t.Fatalf("标题应取 ID3 值且不记旧编码：%q %x", got.Title, got.LegacyText["title"])
			}
			requireLegacyArtistRaw(t, got, "artist", "IART", riffGBKArtist)
			if baseline != nil && !reflect.DeepEqual(got, *baseline) {
				t.Fatal("INFO 与 ID3 的块顺序不同，观察结果不同")
			}
			baseline = &got
		})
	}
}

// ID3 的作曲已占满 100 项：INFO 的艺人挤掉作曲后，Latin 标记仍跟着按 Latin-1 读出的那一条。
func TestRIFFLegacyWAVInfoArtistMarkSurvivesEviction(t *testing.T) {
	composers := strings.TrimSuffix(strings.Repeat("Composer\x00", 100), "\x00")
	tag := id3Tag(4, 0, id3Frame(4, "TCOM", [2]byte{}, append([]byte{3}, composers...)))
	got := parseRIFFLegacyFixture(t, "track.wav", artworkWAV(testWAVChunk("id3 ", tag), riffInfo(
		riffField("IART", []byte("周杰倫")), riffField("IART", riffGBKArtist))))
	if len(got.ArtistTagEvidence) != metadata.MaxArtistTagEvidenceItems || got.ArtistTagEvidence[97].Role != "composer" {
		t.Fatalf("应由两条艺人挤掉末尾两条作曲，实际 %d 条，第 98 条 %+v", len(got.ArtistTagEvidence), got.ArtistTagEvidence[97])
	}
	want := map[string][]metadata.LegacyArtistPart{"artist": {{Text: "周杰倫"}, {Raw: riffGBKArtist, TagKey: "IART", Occurrence: 1}}}
	if got.ScanTags == nil || !reflect.DeepEqual(got.ScanTags.LegacyArtistParts, want) {
		t.Fatalf("旧编码署名 = %+v，期望 %+v", got.ScanTags, want)
	}
}

func TestRIFFLegacyWAVChunkOrderDoesNotMatter(t *testing.T) {
	id3Chunk, infoChunk := riffUserID3(), riffUserInfo()
	var baseline *AudioObservation
	for _, testCase := range []struct {
		name   string
		chunks [][]byte
	}{
		{"INFO在ID3之前", [][]byte{infoChunk, id3Chunk}},
		{"INFO在ID3之后", [][]byte{id3Chunk, infoChunk}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := parseRIFFLegacyFixture(t, "track.wav", artworkWAV(testCase.chunks...))
			if got.Title != "一天到晚游泳的魚" || got.Artist != "張雨生" || got.Album != "一天到晚游泳的魚" || len(got.LegacyText) != 0 {
				t.Fatalf("ID3 应优先：标题=%q 艺人=%q 专辑=%q 旧编码=%v", got.Title, got.Artist, got.Album, got.LegacyText)
			}
			// INFO 在前时先记下原字节，读到 ID3 后删除，留下空映射；与 nil 等价，比较前归一。
			got.LegacyText = nil
			if baseline != nil && !reflect.DeepEqual(got, *baseline) {
				t.Fatal("INFO 与 ID3 的块顺序不同，观察结果不同")
			}
			baseline = &got
		})
	}
}

func TestRIFFLegacyWAVUTF8InfoUnchanged(t *testing.T) {
	t.Run("UTF-8原样读取", func(t *testing.T) {
		data := artworkWAV(riffInfo(
			riffField("INAM", []byte("一天到晚游泳的魚")),
			riffField("IPRD", []byte("Café 專輯")),
			riffField("IART", []byte("張雨生")),
			riffField("IGNR", []byte("流行")),
		))
		got := parseRIFFLegacyFixture(t, "track.wav", data)
		if got.Title != "一天到晚游泳的魚" || got.Album != "Café 專輯" || got.Artist != "張雨生" || !slices.Equal(got.Genres, []string{"流行"}) {
			t.Fatalf("UTF-8 INFO 应原样读取：标题=%q 专辑=%q 艺人=%q 流派=%q", got.Title, got.Album, got.Artist, got.Genres)
		}
		if got.LegacyText != nil || got.ScanTags != nil && got.ScanTags.LegacyArtistParts != nil || len(got.latinArtistTags) != 0 {
			t.Fatalf("UTF-8 INFO 不应记旧编码：%v %+v %v", got.LegacyText, got.ScanTags, got.latinArtistTags)
		}
		want := []metadata.ArtistTagEvidence{{Role: "track_artist", TagKey: "IART", RawValue: "張雨生", SourceKind: "wav_info"}}
		if !reflect.DeepEqual(got.ArtistTagEvidence, want) {
			t.Fatalf("署名证据 = %+v，期望 %+v", got.ArtistTagEvidence, want)
		}
	})
	t.Run("西文Latin-1不当作旧编码", func(t *testing.T) {
		// “Café Society” 的 Latin-1 字节不是合法 UTF-8，按西文读法保留扫描值。
		raw := []byte("Caf\xe9 Society")
		got := parseRIFFLegacyFixture(t, "track.wav", artworkWAV(riffInfo(riffField("INAM", raw), riffField("IART", raw))))
		if got.Title != "Café Society" || got.Artist != "Café Society" {
			t.Fatalf("西文 Latin-1 应按 Latin-1 读出：标题=%q 艺人=%q", got.Title, got.Artist)
		}
		if got.LegacyText != nil || got.ScanTags != nil && got.ScanTags.LegacyArtistParts != nil {
			t.Fatalf("西文 Latin-1 不应记旧编码：%v %+v", got.LegacyText, got.ScanTags)
		}
	})
}

func TestRIFFLegacyAIFFAndDFFKeepRawBytes(t *testing.T) {
	for _, testCase := range []struct {
		name, file string
		data       []byte
	}{
		{"AIFF的NAME与AUTH", "track.aiff", parsertest.AIFF("", 44100, 16, 2, 4410, []byte{1, 2},
			parsertest.AIFFChunk("NAME", riffGBKTitle), parsertest.AIFFChunk("AUTH", riffGBKArtist))},
		{"DFF的DITI与DIAR", "track.dff", dsdTestDFF([]byte{0x96, 0x69, 0x80, 1, 0x55, 0xaa, 0x81, 0x18}, "DSD ", "DSD ",
			dsdTestDIIN(string(riffGBKTitle), string(riffGBKArtist)))},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := parseRIFFLegacyFixture(t, testCase.file, testCase.data)
			if !bytes.Equal(got.LegacyText["title"], riffGBKTitle) || !bytes.Equal(got.LegacyText["artist"], riffGBKArtist) {
				t.Fatalf("标题、艺人应记 GBK 原字节：%x / %x", got.LegacyText["title"], got.LegacyText["artist"])
			}
			requireLegacyArtistRaw(t, got, "artist", "ARTIST", riffGBKArtist)
			if got.InferredFields["title"] || got.InferredFields["artist"] || !utf8.ValidString(got.Title) || !utf8.ValidString(got.Artist) {
				t.Fatalf("旧编码文本应作标签值且为合法 UTF-8：标题=%q 艺人=%q 推断=%v", got.Title, got.Artist, got.InferredFields)
			}
		})
	}
}

func TestRIFFLegacyRawTagsAreValidUTF8(t *testing.T) {
	genre := riffGBK(t, "华语流行")
	for _, testCase := range []struct {
		name, file string
		data       []byte
		raw        map[string][]byte
	}{
		{"WAV的INFO", "track.wav", artworkWAV(riffUserID3(), riffInfo(
			riffField("INAM", riffGBKTitle), riffField("IPRD", riffGBKTitle), riffField("IART", riffGBKArtist),
			riffField("IAAR", riffGBKArtist), riffField("IGNR", genre),
		)), map[string][]byte{"INAM": riffGBKTitle, "IPRD": riffGBKTitle, "IART": riffGBKArtist, "IAAR": riffGBKArtist, "IGNR": genre}},
		{"AIFF的NAME与AUTH", "track.aiff", parsertest.AIFF("", 44100, 16, 2, 4410, []byte{1, 2},
			parsertest.AIFFChunk("NAME", riffGBKTitle), parsertest.AIFFChunk("AUTH", riffGBKArtist)),
			map[string][]byte{"NAME": riffGBKTitle, "AUTH": riffGBKArtist}},
		{"DFF的DITI与DIAR", "track.dff", dsdTestDFF([]byte{0x96, 0x69, 0x80, 1, 0x55, 0xaa, 0x81, 0x18}, "DSD ", "DSD ",
			dsdTestDIIN(string(riffGBKTitle), string(riffGBKArtist))),
			map[string][]byte{"DITI": riffGBKTitle, "DIAR": riffGBKArtist}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			file, err := os.Open(writeFingerprintFixture(t, testCase.file, testCase.data))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			got, err := ParseOpenedAudioFileWithRawTags(file, testCase.file)
			if err != nil {
				t.Fatalf("收集原始标签不应失败：%v", err)
			}
			seen := map[string]bool{}
			for _, tag := range got.RawTags {
				if !utf8.ValidString(tag.Value) {
					t.Fatalf("原始标签 %s 不是合法 UTF-8：%q", tag.Key, tag.Value)
				}
				raw, ok := testCase.raw[tag.Key]
				if !ok {
					continue
				}
				seen[tag.Key] = true
				if tag.Value != riffLatin1(raw) {
					t.Fatalf("原始标签 %s = %q，期望与 ID3 编码字节 0 一样按 Latin-1 读出 %q", tag.Key, tag.Value, riffLatin1(raw))
				}
			}
			// Latin-1 读法含 C1 控制字符的值（如“張”的 0x8f 0x88）与 ID3 编码字节 0 一样被原始标签视图略过，
			// 其余旧编码值必须出现。
			for key, raw := range testCase.raw {
				if strings.IndexFunc(riffLatin1(raw), unicode.IsControl) < 0 && !seen[key] {
					t.Fatalf("原始标签缺少 %s：%+v", key, got.RawTags)
				}
			}
		})
	}
}
