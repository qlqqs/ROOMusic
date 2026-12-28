package metadata

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCanonicalArtistNamesPreservesWholeMultiValueDisplay(t *testing.T) {
	left, right := strings.Repeat("a", 4096), strings.Repeat("b", 4096)
	if got := CanonicalArtistNames(left + " / " + right); len(got) != 2 || got[0] != left || got[1] != right {
		t.Fatal("有界多值展示被整串截断")
	}
}

// appendEvidence 按次序收下同一来源的多条原文。
func appendEvidence(values []ArtistTagEvidence, role, key string, raws ...string) []ArtistTagEvidence {
	for _, raw := range raws {
		values = AppendArtistTagEvidence(values, ArtistTagEvidence{Role: role, TagKey: key, RawValue: raw, SourceKind: "flac_vorbis_comment"})
	}
	return values
}

func evidenceValues(values []ArtistTagEvidence, role string) []string {
	var raws []string
	for _, value := range values {
		if value.Role == role {
			raws = append(raws, value.RawValue)
		}
	}
	return raws
}

// requireContinuousOccurrences 核对同角色、同标签、同来源的次序仍从 0 连续。
func requireContinuousOccurrences(t *testing.T, values []ArtistTagEvidence) {
	t.Helper()
	next := map[[3]string]int{}
	for i, value := range values {
		key := [3]string{value.Role, value.TagKey, value.SourceKind}
		if value.OccurrenceIndex != next[key] {
			t.Fatalf("第 %d 项 %+v 的出现次序应为 %d", i, value, next[key])
		}
		next[key]++
	}
}

func TestAppendArtistTagEvidenceText(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      []string
	}{
		{"零字节拆成多值", "甲\x00乙", []string{"甲", "乙"}},
		{"丢掉空值", "\x00甲\x00\x00乙\x00", []string{"甲", "乙"}},
		{"只有零字节", "\x00\x00", nil},
		{"空原文", "", nil},
		{"换行与首尾空白保留", " 甲\n乙 ", []string{" 甲\n乙 "}},
		{"非法字节逐个替换", "甲\xb8\xe8乙", []string{"甲\ufffd\ufffd乙"}},
		{"上限内原样保留", strings.Repeat("a", 4096), []string{strings.Repeat("a", 4096)}},
		{"超过上限一字节", strings.Repeat("a", 4097), []string{strings.Repeat("a", 4096)}},
		{"多字节字符跨过上限", strings.Repeat("a", 4095) + "名", []string{strings.Repeat("a", 4095)}},
		{"多字节字符正好到上限", strings.Repeat("a", 4093) + "名乙", []string{strings.Repeat("a", 4093) + "名"}},
		{"替换后变长也不超限", strings.Repeat("\xff", 4096), []string{strings.Repeat("\ufffd", 1365)}},
		{"每个拆开的值各自截断", strings.Repeat("a", 4097) + "\x00乙", []string{strings.Repeat("a", 4096), "乙"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := appendEvidence(nil, "composer", "COMPOSER", tc.raw)
			if raws := evidenceValues(got, "composer"); !slices.Equal(raws, tc.want) {
				t.Fatalf("收下的原文 %.80q，期望 %.80q", raws, tc.want)
			}
			requireContinuousOccurrences(t, got)
		})
	}
}

func TestAppendArtistTagEvidenceOccurrencesPerSource(t *testing.T) {
	got := appendEvidence(nil, "track_artist", "ARTIST", "甲", "乙\x00丙")
	got = appendEvidence(got, "track_artist", "FEATURING", "丁")
	// 传入的次序不采用，按收下后的位置续排。
	got = AppendArtistTagEvidence(got, ArtistTagEvidence{Role: "track_artist", TagKey: "ARTIST", RawValue: "戊", SourceKind: "cue_track", OccurrenceIndex: 7})
	want := []ArtistTagEvidence{
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "甲", SourceKind: "flac_vorbis_comment"},
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "乙", SourceKind: "flac_vorbis_comment", OccurrenceIndex: 1},
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "丙", SourceKind: "flac_vorbis_comment", OccurrenceIndex: 2},
		{Role: "track_artist", TagKey: "FEATURING", RawValue: "丁", SourceKind: "flac_vorbis_comment"},
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "戊", SourceKind: "cue_track"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("署名证据 %+v，期望 %+v", got, want)
	}
}

func TestAppendArtistTagEvidenceAtItemLimit(t *testing.T) {
	numbered := func(prefix string, n int) []string {
		values := make([]string, n)
		for i := range values {
			values[i] = prefix + strings.Repeat("一", i)
		}
		return values
	}
	performers := numbered("乐手", 101)
	for _, tc := range []struct {
		name                          string
		build                         func() []ArtistTagEvidence
		performers, artists, composer []string
	}{
		{"其他角色满额后丢弃新项", func() []ArtistTagEvidence {
			return appendEvidence(nil, "performer", "PERFORMER", performers...)
		}, performers[:100], nil, nil},
		{"主艺人挤掉最后一条其他角色", func() []ArtistTagEvidence {
			values := appendEvidence(nil, "performer", "PERFORMER", performers...)
			return appendEvidence(values, "track_artist", "ARTIST", "主艺人")
		}, performers[:99], []string{"主艺人"}, nil},
		{"连续几条主艺人依次挤掉", func() []ArtistTagEvidence {
			values := appendEvidence(nil, "performer", "PERFORMER", performers[:98]...)
			values = appendEvidence(values, "composer", "COMPOSER", "作曲甲", "作曲乙")
			return appendEvidence(values, "track_artist", "ARTIST", "主艺人甲", "主艺人乙\x00主艺人丙")
		}, performers[:97], []string{"主艺人甲", "主艺人乙", "主艺人丙"}, nil},
		{"只挤排在后面的角色", func() []ArtistTagEvidence {
			values := appendEvidence(nil, "track_artist", "ARTIST", "主艺人甲")
			values = appendEvidence(values, "composer", "COMPOSER", "作曲甲")
			values = appendEvidence(values, "performer", "PERFORMER", performers[:98]...)
			return appendEvidence(values, "track_artist", "ARTIST", "主艺人乙")
		}, performers[:97], []string{"主艺人甲", "主艺人乙"}, []string{"作曲甲"}},
		{"全是主艺人时丢弃新项", func() []ArtistTagEvidence {
			values := appendEvidence(nil, "track_artist", "ARTIST", numbered("主艺人", 100)...)
			return appendEvidence(values, "track_artist", "ARTIST", "第一百零一位")
		}, nil, numbered("主艺人", 100), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.build()
			if len(got) != MaxArtistTagEvidenceItems {
				t.Fatalf("收下 %d 项，期望 %d", len(got), MaxArtistTagEvidenceItems)
			}
			for role, want := range map[string][]string{"performer": tc.performers, "track_artist": tc.artists, "composer": tc.composer} {
				if raws := evidenceValues(got, role); !slices.Equal(raws, want) {
					t.Errorf("%s 收下 %d 项，期望 %d 项，或内容不同", role, len(raws), len(want))
				}
			}
			requireContinuousOccurrences(t, got)
		})
	}

	albumArtist := appendEvidence(appendEvidence(nil, "performer", "PERFORMER", performers...), "album_artist", "ALBUMARTIST", "专辑艺人")
	if raws := evidenceValues(albumArtist, "album_artist"); !slices.Equal(raws, []string{"专辑艺人"}) || len(albumArtist) != 100 {
		t.Fatalf("专辑艺人应同样挤掉其他角色：%v", raws)
	}
}

// 同一份证据会接上不同轨的署名，挤掉其中一项不能改到别处还在用的集合。
func TestAppendArtistTagEvidenceKeepsSharedInput(t *testing.T) {
	shared := appendEvidence(nil, "composer", "COMPOSER", slices.Repeat([]string{"作曲"}, 50)...)
	shared = appendEvidence(shared, "performer", "PERFORMER", slices.Repeat([]string{"乐手"}, 50)...)
	before := slices.Clone(shared)
	first := appendEvidence(shared[:100:100], "track_artist", "ARTIST", "第一轨", "第一轨客演")
	second := appendEvidence(shared[:100:100], "track_artist", "ARTIST", "第二轨")
	if !reflect.DeepEqual(shared, before) {
		t.Fatal("收下新署名改动了传入的集合")
	}
	if !slices.Equal(evidenceValues(first, "track_artist"), []string{"第一轨", "第一轨客演"}) ||
		!slices.Equal(evidenceValues(second, "track_artist"), []string{"第二轨"}) {
		t.Fatalf("两轨的署名互相影响：%v、%v", evidenceValues(first, "track_artist"), evidenceValues(second, "track_artist"))
	}
}
