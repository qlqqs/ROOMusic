package personal

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestPlaylistM3UDecode(t *testing.T) {
	gbk, err := simplifiedchinese.GBK.NewEncoder().String("#PLAYLIST:晚间聆听\n中文/海风.flac\n")
	if err != nil {
		t.Fatal(err)
	}
	gb18030, err := simplifiedchinese.GB18030.NewEncoder().String("#PLAYLIST:晚间聆听\n中文/𠮷.flac\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, input, want string }{
		{"UTF8", "#PLAYLIST:晚间聆听\n中文/海风.flac\n", "#PLAYLIST:晚间聆听\n中文/海风.flac\n"},
		{"UTF8BOM", "\ufeff#EXTM3U\n中文/海风.flac\n", "#EXTM3U\n中文/海风.flac\n"},
		{"GBK", gbk, "#PLAYLIST:晚间聆听\n中文/海风.flac\n"},
		{"GB18030", gb18030, "#PLAYLIST:晚间聆听\n中文/𠮷.flac\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeM3U([]byte(tc.input))
			if err != nil || got != tc.want {
				t.Fatalf("decodeM3U = %q, %v，期望 %q", got, err, tc.want)
			}
		})
	}
}

func TestPlaylistM3UPath(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"LinuxAbsolute", "/mnt/Music/专辑/Track.FLAC", "mnt/music/专辑/track.flac"},
		{"RelativeNFC", "./Album/Cafe\u0301.FLAC", "album/café.flac"},
		{"FileURI", "file:///Music/%E6%B5%B7%E9%A3%8E%20Live.flac", "music/海风 live.flac"},
		{"FileLocalhost", "file://localhost/Music/Album.flac", "music/album.flac"},
		{"Windows", `D:\Music\专辑\Track.FLAC`, "music/专辑/track.flac"},
		{"ParentSegments", "../../mnt/library/../专辑/Track.FLAC", "专辑/track.flac"},
		{"HTTP", "http://example.test/music.flac", ""},
		{"HTTPS", "https://example.test/music.flac", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := m3uPath(tc.input); got != tc.want {
				t.Fatalf("m3uPath(%q) = %q，期望 %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestPlaylistM3UExtInfo(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        m3uInfo
	}{
		{"ArtistAndTitle", " 180.5, 艺人 - Café - Live ", m3uInfo{artist: "艺人", title: "café - live", seconds: 180.5}},
		{"TitleOnly", "180, 歌名 ", m3uInfo{title: "歌名", seconds: 180}},
		{"InvalidSeconds", "invalid,艺人 - 歌名", m3uInfo{}},
		{"UnknownSeconds", "-1,艺人 - 歌名", m3uInfo{}},
		{"InfiniteSeconds", "+Inf,艺人 - 歌名", m3uInfo{}},
		{"NaNSeconds", "NaN,艺人 - 歌名", m3uInfo{}},
		{"NoLabel", "180", m3uInfo{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseExtInfo(tc.input); got != tc.want {
				t.Fatalf("parseExtInfo(%q) = %+v，期望 %+v", tc.input, got, tc.want)
			}
		})
	}
}

func TestPlaylistM3UWalk(t *testing.T) {
	body := strings.Join([]string{
		"#EXTM3U", "#PLAYLIST: 第一份", "#PLAYLIST: 第二份",
		"#EXTINF:180,艺人 - 歌名", "", "# 评论", "  专辑/第一首.flac  ",
		"", "专辑/第二首.flac", "https://example.test/第三首.flac", "",
	}, "\r\n")
	var got []m3uEntry
	name := walkM3U(body, func(entry m3uEntry) { got = append(got, entry) })
	want := []m3uEntry{
		{line: 7, text: "  专辑/第一首.flac  ", path: "专辑/第一首.flac", info: m3uInfo{artist: "艺人", title: "歌名", seconds: 180}},
		{line: 9, text: "专辑/第二首.flac", path: "专辑/第二首.flac"},
		{line: 10, text: "https://example.test/第三首.flac"},
	}
	if name != "第一份" || !slices.Equal(got, want) {
		t.Fatalf("walkM3U = %q, %+v，期望第一份与 %+v", name, got, want)
	}
}

func TestPlaylistM3UName(t *testing.T) {
	for _, tc := range []struct{ name, directive, filename, want string }{
		{"Directive", " 指令歌单 ", "文件歌单.m3u8", "指令歌单"},
		{"Filename", "", `D:\歌单\周末.精选.M3U8`, "周末.精选"},
		{"Controls", "\t夜\x00间\u0085聆听\r", "文件歌单.m3u", "夜间聆听"},
		{"HundredRunes", strings.Repeat("歌𠮷", 51), "文件歌单.m3u8", strings.Repeat("歌𠮷", 50)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := importPlaylistName(tc.directive, tc.filename)
			if err != nil || got != tc.want {
				t.Fatalf("importPlaylistName = %q, %v，期望 %q", got, err, tc.want)
			}
		})
	}
}

func TestPlaylistM3UPathSuffix(t *testing.T) {
	var paths pathSuffix
	paths.add("目录甲/cd1/同名.flac", "甲")
	paths.add("目录乙/cd1/同名.flac", "乙")
	paths.add("目录乙/cd2/同名.flac", "丙")
	paths.add("发行/整轨.flac", "丁")
	paths.add("发行/整轨.flac", "丁")
	for _, tc := range []struct{ name, path, want string }{
		{"LongestUnique", "其他根/目录乙/cd1/同名.flac", "乙"},
		{"ShorterUnique", "改过的目录/cd2/同名.flac", "丙"},
		{"AmbiguousDirectory", "其他根/cd1/同名.flac", ""},
		{"AmbiguousBasename", "同名.flac", ""},
		{"SameTrackTwice", "其他根/发行/整轨.flac", "丁"},
		{"NoMatch", "目录甲/cd1/另一首.flac", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := paths.match(tc.path); got != tc.want {
				t.Fatalf("match(%q) = %q，期望 %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestPlaylistM3UNamedTracks(t *testing.T) {
	names := indexTrackNames([]catalog.PlaylistFileTrack{
		{ID: "原版", Artist: "  Écho  ", Title: "潮汐", RawArtist: "原始艺人", RawTitle: "原始歌名", Seconds: 180},
		{ID: "现场版", Artist: "Écho", Title: "潮汐", Seconds: 240},
		{ID: "重复一", Artist: "艺人", Title: "同名", Seconds: 180},
		{ID: "重复二", Artist: "艺人", Title: "同名", Seconds: 180},
		{ID: "区间一", Artist: "艺人", Title: "区间", Seconds: 178},
		{ID: "区间二", Artist: "艺人", Title: "区间", Seconds: 182},
	})
	for _, tc := range []struct{ name, extinf, want string }{
		{"InclusiveLower", "178,E\u0301CHO - 潮汐", "原版"},
		{"InclusiveUpper", "182,écho - 潮汐", "原版"},
		{"OutsideWindow", "182.01,écho - 潮汐", ""},
		{"RawTags", "180,原始艺人 - 原始歌名", "原版"},
		{"AmbiguousSameDuration", "180,艺人 - 同名", ""},
		{"AmbiguousAtBothBounds", "180,艺人 - 区间", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := names.match(parseExtInfo(tc.extinf)); got != tc.want {
				t.Fatalf("match(%q) = %q，期望 %q", tc.extinf, got, tc.want)
			}
		})
	}
}

func TestPlaylistM3UReceiptLimit(t *testing.T) {
	result := PlaylistImportResult{Playlist: PlaylistState{Name: strings.Repeat("&", 100)}}
	longLine := strings.Repeat("\"\\\t\u0001<&潮", 100)
	for i := 1; i <= 201; i++ {
		result.addUnmatched(m3uEntry{line: i + 100_000, text: longLine})
	}
	before, err := json.Marshal(result)
	if err != nil || len(before) <= 64<<10 {
		t.Fatalf("夹具应超过 64 KiB，实际 %d 字节，错误 %v", len(before), err)
	}

	result.limitReceipt()
	after, err := json.Marshal(result)
	if err != nil || len(after) > 64<<10 {
		t.Fatalf("收据为 %d 字节，错误 %v", len(after), err)
	}
	if result.Stats.UnmatchedTotal != 201 || len(result.Unmatched) != 200 {
		t.Fatalf("应保留前 200 条，共 201 条，实际保留 %d 条，共 %d 条", len(result.Unmatched), result.Stats.UnmatchedTotal)
	}
	for i, entry := range result.Unmatched {
		if entry.Line != i+100_001 || entry.Text == "" || len(entry.Text) > 300 || !utf8.ValidString(entry.Text) || !strings.HasPrefix(longLine, entry.Text) {
			t.Fatalf("第 %d 条预览不正确：%+v", i+1, entry)
		}
	}
}
