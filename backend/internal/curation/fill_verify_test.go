package curation

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func TestCheckFillFieldsCitations(t *testing.T) {
	dir, file, outside := 1, 2, 3
	item := FillItem{Releases: []FillRelease{{
		ID: "release",
		Files: []FillFile{{
			ID: "track", Path: "曲库/星の海/01 星の海.flac",
			Tags: map[string][]string{
				"ALBUM":   {"  星の海（初回盤） FLAC  ", "另一张专辑"},
				"COMMENT": {"星の海 - 测试组", "星の海 – 测试组", "星の海 — 测试组", "星の海-测试组", "Love / Hate & Hope, Again", "星の海 (初回盤 - 特典)"},
				"TITLE":   {"Ａ面とＢ面"},
			},
		}, {
			ID: "other", Path: "曲库/星の海/02 另一首.flac",
			Tags: map[string][]string{"TITLE": {"另一首"}},
		}},
	}}}
	for _, tc := range []struct {
		name, target, field, value string
		source                     FillCitation
		reason                     string
	}{
		{"标签原文保留版本括注和尾词", "release", "album", "星の海（初回盤） FLAC", FillCitation{File: "track", Tag: "ALBUM", Quote: "  星の海（初回盤） FLAC  "}, ""},
		{"引文在第二个标签值", "release", "album", "另一张专辑", FillCitation{File: "track", Tag: "ALBUM", Quote: "另一张专辑"}, ""},
		{"目录原文", "release", "album", "星の海", FillCitation{File: "track", Segment: &dir, Quote: "星の海"}, ""},
		{"文件名去位置与扩展名", "track", "title", "星の海", FillCitation{File: "track", Segment: &file, Quote: "01 星の海.flac"}, ""},
		{"引文不存在", "release", "album", "星の海", FillCitation{File: "track", Tag: "ALBUM", Quote: "星的海"}, "quote_not_found"},
		{"引文位于别的标签", "release", "album", "Ａ面とＢ面", FillCitation{File: "track", Tag: "ALBUM", Quote: "Ａ面とＢ面"}, "quote_not_found"},
		{"引文位于别的唯一路径段", "release", "album", "曲库", FillCitation{File: "track", Segment: &dir, Quote: "曲库"}, ""},
		{"未知路径段", "release", "album", "星の海", FillCitation{File: "track", Segment: &outside, Quote: "星の海"}, "unknown_path_segment"},
		{"同时选择标签与路径", "release", "album", "星の海", FillCitation{File: "track", Tag: "ALBUM", Segment: &dir, Quote: "星の海"}, "invalid_source"},
		{"未知文件", "track", "title", "另一首", FillCitation{File: "missing", Tag: "TITLE", Quote: "另一首"}, "unknown_source_file"},
		{"引用其他曲目的文件", "track", "title", "另一首", FillCitation{File: "other", Tag: "TITLE", Quote: "另一首"}, "invalid_target_or_field"},
		{"任意截词", "release", "album", "星", FillCitation{File: "track", Tag: "ALBUM", Quote: "星"}, "unsupported_transformation"},
		{"从引文外补字", "track", "title", "Ａ面とＢ面", FillCitation{File: "track", Tag: "TITLE", Quote: "Ａ面"}, "unsupported_transformation"},
		{"新增字符", "release", "album", "新・星の海", FillCitation{File: "track", Tag: "ALBUM", Quote: "星の海"}, "unsupported_transformation"},
		{"翻译改写", "release", "album", "星之海", FillCitation{File: "track", Tag: "ALBUM", Quote: "星の海"}, "unsupported_transformation"},
		{"保留全角原文", "track", "title", "Ａ面とＢ面", FillCitation{File: "track", Tag: "TITLE", Quote: "Ａ面とＢ面"}, ""},
		{"引文不能折叠宽度", "track", "title", "A面とB面", FillCitation{File: "track", Tag: "TITLE", Quote: "A面とB面"}, "quote_not_found"},
		{"建议不能折叠宽度", "track", "title", "A面とB面", FillCitation{File: "track", Tag: "TITLE", Quote: "Ａ面とＢ面"}, "unsupported_transformation"},
		{"空白半角横线", "release", "album", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海 - 测试组"}, "unsupported_transformation"},
		{"空白短横线", "release", "album", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海 – 测试组"}, "unsupported_transformation"},
		{"空白长横线", "track", "title", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海 — 测试组"}, "unsupported_transformation"},
		{"无空白横线", "release", "album", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海-测试组"}, "unsupported_transformation"},
		{"保留标题标点", "track", "title", "Love / Hate & Hope, Again", FillCitation{File: "track", Tag: "COMMENT", Quote: "Love / Hate & Hope, Again"}, ""},
		{"标题不按署名标点切分", "track", "title", "Love", FillCitation{File: "track", Tag: "COMMENT", Quote: "Love"}, "unsupported_transformation"},
		{"括注内的横线不能切出曲名", "track", "title", "特典", FillCitation{File: "track", Tag: "COMMENT", Quote: "特典"}, "unsupported_transformation"},
		{"不能用括注填专辑名", "release", "album", "初回盤", FillCitation{File: "track", Tag: "ALBUM", Quote: "初回盤"}, "unsupported_transformation"},
		{"不能用括注填归组名", "曲库/星の海", "group", "初回盤", FillCitation{File: "track", Tag: "ALBUM", Quote: "初回盤"}, "unsupported_transformation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckFillFields(item, []FillField{{Target: tc.target, Field: tc.field, Value: tc.value, Source: tc.source}})
			assertFillReasons(t, got, []string{tc.reason})
		})
	}
}

func TestCheckFillFieldsReanchorsCueCitations(t *testing.T) {
	dir, filename := 1, 2
	const number = "SYN-8740"
	tagSource := FillCitation{File: "track", Tag: "cue", Quote: number}
	for _, tc := range []struct {
		name, cue, value, reason string
		source                   FillCitation
		reanchored               bool
	}{
		{"CUE 标签改锚", "曲库/合成发行/合成唱片 SYN-8740.cue", number, "", tagSource, true},
		{"错引 CUE 目录段改锚", "曲库/合成发行/合成唱片 SYN-8740.cue", number, "",
			FillCitation{File: "track", CueSegment: &dir, Quote: number}, true},
		{"错引音频路径段改锚", "曲库/合成发行/合成唱片 SYN-8740.cue", number, "",
			FillCitation{File: "track", Segment: &dir, Quote: number}, true},
		{"两段命中保持原出处", "曲库/合成发行 SYN-8740/合成唱片 SYN-8740.cue", number, "quote_not_found", tagSource, false},
		{"改锚后仍须由引文推出值", "曲库/合成发行/合成唱片 SYN-8740.cue", "SYN-8741", "value_not_in_quote", tagSource, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
				ID: "track", Path: "曲库/合成发行/音频.flac", Cue: tc.cue,
				Tags: map[string][]string{"cue": {"TITLE 合成唱片"}},
			}}}}}
			checks := CheckFillFields(item, []FillField{{Target: "release", Field: "catalog_number", Value: tc.value, Source: tc.source}})
			assertFillReasons(t, checks, []string{tc.reason})
			got := checks[0].Source
			if !tc.reanchored {
				if got != tc.source {
					t.Fatalf("出处 = %+v，期望保留 %+v", got, tc.source)
				}
			} else if got.CueSegment == nil || *got.CueSegment != filename || got.Segment != nil ||
				got.Tag != "" || got.File != "track" || got.Quote != number {
				t.Fatalf("出处应改为原文件的 CUE 第 %d 段，实际 %+v", filename, got)
			}
		})
	}
}

func TestCheckFillFieldsFormatErrorsProduceNoWrites(t *testing.T) {
	segment := 0
	item := FillItem{Directories: []string{"专辑目录"}, Releases: []FillRelease{{
		ID: "release", Files: []FillFile{{
			ID: "track", TrackID: "track-id", Path: "专辑目录/曲目.flac",
			Tags: map[string][]string{"ALBUM": {"合成专辑"}},
		}},
	}}}
	for _, tc := range []struct {
		reason, target string
		source         FillCitation
	}{
		{"invalid_source", "release", FillCitation{File: "track", Quote: "合成专辑"}},
		{"invalid_split", "release", FillCitation{File: "track", Tag: "ALBUM", Quote: "合成专辑", DecodeError: "invalid_split"}},
		{"invalid_target_or_field", "track", FillCitation{File: "track", Tag: "ALBUM", Quote: "合成专辑"}},
		{"unknown_source_file", "release", FillCitation{File: "missing", Tag: "ALBUM", Quote: "合成专辑"}},
		{"unknown_source_directory", "release", FillCitation{Directory: "未知目录", Segment: &segment, Quote: "未知目录"}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			checks := CheckFillFields(item, []FillField{{Target: tc.target, Field: "album", Value: "合成专辑", Source: tc.source}})
			assertFillReasons(t, checks, []string{tc.reason})
			if writes := correctionWrites(item, checks); len(writes) != 0 {
				t.Fatalf("格式错误应产生零条修正，实际 %+v", writes)
			}
		})
	}
}

func TestCheckFillAnswersRoleFormatErrorsKeepOtherFields(t *testing.T) {
	occurrence := 0
	item := FillItem{Releases: []FillRelease{{
		ID: "release", Files: []FillFile{{
			ID: "track", TrackID: "track-id", Path: "专辑目录/曲目.flac",
			Tags: map[string][]string{"ALBUM": {"合成专辑"}},
			RoleCredits: []metadata.ArtistTagEvidence{{
				Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: occurrence, RawValue: "青空 & 白云",
			}},
		}},
	}}}
	roleSource := FillCitation{File: "track", Tag: "COMPOSER", Occurrence: &occurrence, Quote: "青空 & 白云"}
	for _, reason := range []string{"invalid_source", "unknown_source_file", "split_mismatch"} {
		t.Run(reason, func(t *testing.T) {
			role := FillCheck{
				FillField: FillField{Target: "track", Field: "composer", Source: roleSource},
				Parts:     []string{"青空", "白云"},
				Joins:     []string{" / "},
			}
			switch reason {
			case "invalid_source":
				role.Source.Occurrence = nil
			case "unknown_source_file":
				role.Target, role.Source.File = "missing", "missing"
			}
			album := FillCheck{FillField: FillField{
				Target: "release", Field: "album", Value: "合成专辑",
				Source: FillCitation{File: "track", Tag: "ALBUM", Quote: "合成专辑"},
			}}
			checks := CheckFillAnswers(item, []FillCheck{role, album})
			assertFillReasons(t, checks, []string{reason, ""})
			if !checks[1].Different {
				t.Fatalf("同范围合法的专辑修正应保留差异，实际 %+v", checks[1])
			}
			writes := correctionWrites(item, checks)
			if reason == "unknown_source_file" {
				if checks[0].Unverified || len(writes) != 1 {
					t.Fatalf("未知曲目无可写目标，核对 %+v，写入 %+v", checks[0], writes)
				}
			} else if !checks[0].Unverified || len(writes) != 2 || writes[0].field != "composer" || len(writes[0].reviewBasis) != 1 {
				t.Fatalf("可还原的角色署名应写为待核实，核对 %+v，写入 %+v", checks[0], writes)
			}
			last := writes[len(writes)-1]
			if last.field != "album" || last.value != album.Value {
				t.Fatalf("同范围的专辑修正应照常写入，实际 %+v", writes)
			}
		})
	}
}

func TestCheckFillAnswersNoCorrection(t *testing.T) {
	occurrence := 0
	const credit = "青空 & 白云"
	item := FillItem{Releases: []FillRelease{{
		ID: "release", Files: []FillFile{{
			ID: "track", TrackID: "track-id", Path: "专辑目录/曲目.flac",
			Tags: map[string][]string{"LABEL": {"合成厂牌"}},
			RoleCredits: []metadata.ArtistTagEvidence{{
				Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: occurrence, RawValue: credit,
			}},
		}},
	}}}
	for _, tc := range []struct {
		name, field, value, quote string
		parts, joins              []string
		reason                    string
		different, unverified     bool
		writes                    int
	}{
		{name: "单段署名与引文相同", field: "composer", quote: credit, parts: []string{credit}},
		{name: "单段署名与引文不同", field: "composer", quote: credit, parts: []string{"青空"},
			reason: "split_mismatch", unverified: true, writes: 1},
		{name: "多段署名照常写入", field: "composer", quote: credit, parts: []string{"青空", "白云"}, joins: []string{" & "},
			different: true, writes: 1},
		{name: "值和引文都为空", field: "label"},
		{name: "值和引文都是空白", field: "label", value: " ", quote: "\t"},
		{name: "只有值为空", field: "label", quote: "合成厂牌", reason: "empty_value_or_quote"},
		{name: "只有引文为空", field: "label", value: "合成厂牌", reason: "invalid_source", unverified: true, writes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := "release"
			source := FillCitation{File: "track", Tag: "LABEL", Quote: tc.quote}
			if tc.field == "composer" {
				target = "track"
				source.Tag, source.Occurrence = "COMPOSER", &occurrence
			}
			checks := CheckFillAnswers(item, []FillCheck{{
				FillField: FillField{Target: target, Field: tc.field, Value: tc.value, Source: source},
				Parts:     tc.parts,
				Joins:     tc.joins,
			}})
			assertFillReasons(t, checks, []string{tc.reason})
			if got := checks[0]; got.Different != tc.different || got.Unverified != tc.unverified {
				t.Fatalf("差异 = %t、待核实 = %t，期望 %t、%t，核对项 %+v",
					got.Different, got.Unverified, tc.different, tc.unverified, got)
			}
			writes := correctionWrites(item, checks)
			if len(writes) != tc.writes {
				t.Fatalf("修正写入 %d 项，期望 %d 项，实际 %+v", len(writes), tc.writes, writes)
			}
			if tc.different && (writes[0].split == nil || !slices.Equal(writes[0].split.Parts, tc.parts) ||
				!slices.Equal(writes[0].split.Joins, tc.joins)) {
				t.Fatalf("写入应保留姓名和原文连接词，实际 %+v", writes[0].split)
			}
		})
	}
}

func TestCheckFillFieldsTitlesFromFilenames(t *testing.T) {
	for _, tc := range []struct{ filename, value, realTitle, reason string }{
		{"1-01 星の海.flac", "星の海", "", ""},
		{"1.01 星の海.flac", "星の海", "", ""},
		{"7 Rings.flac", "Rings", "7 Rings", "real_tag_replacement"},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			segment := 1
			file := FillFile{ID: "track", Path: "合成专辑/" + tc.filename}
			if tc.realTitle != "" {
				file.Tags = map[string][]string{"TITLE": {tc.realTitle}}
				file.Real = map[string][]string{"title": {tc.realTitle}}
			}
			item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{file}}}}
			got := CheckFillFields(item, []FillField{{
				Target: "track", Field: "title", Value: tc.value,
				Source: FillCitation{File: "track", Segment: &segment, Quote: tc.filename},
			}})
			assertFillReasons(t, got, []string{tc.reason})
		})
	}
}

func TestCheckFillFieldsBracketValues(t *testing.T) {
	for _, tc := range []struct{ field, source, value, scan string }{
		{"year", "夜航 (2024-02-11)", "2024", ""},
		{"region", "夜航（日本）", "日本", ""},
		{"medium", "夜航 [CD]", "CD", "cd"},
		{"album_type", "夜航【原声带】", "原声带", "Soundtrack"},
		{"catalog_number", "夜航（JP-X12）", "JP-X12", ""},
		{"barcode", "夜航 [4900000000000]", "4900000000000", ""},
		{"edition", "夜航【初回限定盤】", "初回限定盤", ""},
	} {
		t.Run(tc.field, func(t *testing.T) {
			item := FillItem{Releases: []FillRelease{{ID: "release", Scan: map[string]string{tc.field: tc.scan}, Files: []FillFile{{
				ID: "track", Tags: map[string][]string{"COMMENT": {tc.source}},
			}}}}}
			got := CheckFillFields(item, []FillField{{
				Target: "release", Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "track", Tag: "COMMENT", Quote: tc.source},
			}})
			assertFillReasons(t, got, []string{""})
			if got[0].Different != (tc.scan == "") {
				t.Errorf("扫描值 %q 的括注核对结果 %+v", tc.scan, got[0])
			}
		})
	}
}

func TestCheckFillFieldsRealTagsAndSharedFragments(t *testing.T) {
	dir := 0
	item := FillItem{Releases: []FillRelease{{
		ID: "release", Scan: map[string]string{"album": "真专辑", "album_artist": "真艺人"},
		Files: []FillFile{
			{ID: "a", Path: "同名片段/01 曲.flac", Tags: map[string][]string{"ALBUM": {" 真专辑（加曲） "}, "ARTIST": {"真艺人"}, "COMMENT": {"真专辑"}, "TITLE": {"同名片段"}}, Real: map[string][]string{"album": {" 真专辑（加曲） "}}},
			{ID: "b", Path: "同名片段/02 曲.flac", Tags: map[string][]string{"ALBUM": {"同名片段"}, "ARTIST": {"同名片段"}}, Real: map[string][]string{"album_artist": {"真艺人"}}},
		},
	}}}
	tag := func(file, name, quote string) FillCitation {
		return FillCitation{File: file, Tag: name, Quote: quote}
	}
	for _, tc := range []struct {
		name   string
		fields []FillField
		want   []string
	}{
		{"真实标签去掉空白并保留加曲括注", []FillField{{"release", "album", "真专辑（加曲）", tag("a", "ALBUM", " 真专辑（加曲） ")}}, []string{""}},
		{"不能用其他文件的字面值替换真实专辑", []FillField{{"release", "album", "同名片段", tag("b", "ALBUM", "同名片段")}}, []string{"real_tag_replacement"}},
		{"不能重排真实标签", []FillField{{"release", "album", "真艺人", tag("a", "ARTIST", "真艺人")}}, []string{"real_tag_replacement"}},
		{"不能对调真实专辑和艺人", []FillField{
			{"release", "album", "真艺人", tag("a", "ARTIST", "真艺人")},
			{"release", "album_artist", "真专辑", tag("a", "COMMENT", "真专辑")},
		}, []string{"real_tag_replacement", "real_tag_replacement"}},
		{"两个文件都引用同一目录段", []FillField{
			{"release", "album", "同名片段", FillCitation{File: "a", Segment: &dir, Quote: "同名片段"}},
			{"release", "album_artist", "同名片段", FillCitation{File: "b", Segment: &dir, Quote: "同名片段"}},
		}, []string{"album_artist_reused_fragment", "album_artist_reused_fragment"}},
		{"同时把同一标签当专辑名和曲目艺人", []FillField{
			{"release", "album", "同名片段", tag("a", "TITLE", "同名片段")},
			{"a", "artist", "同名片段", tag("a", "TITLE", "同名片段")},
		}, []string{"album_artist_reused_fragment", "album_artist_reused_fragment"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertFillReasons(t, CheckFillFields(item, tc.fields), tc.want)
		})
	}
	t.Run("独立标签可使用同名", func(t *testing.T) {
		copy := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{ID: "b", Tags: item.Releases[0].Files[1].Tags}}}}}
		checks := CheckFillFields(copy, []FillField{
			{"release", "album", "同名片段", tag("b", "ALBUM", "同名片段")},
			{"release", "album_artist", "同名片段", tag("b", "ARTIST", "同名片段")},
		})
		assertFillReasons(t, checks, []string{"", ""})
	})
	t.Run("同一路径段可分别引用艺人和专辑", func(t *testing.T) {
		item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
			ID: "track", Path: "艺人 - 专辑/01 曲.flac",
		}}}}}
		checks := CheckFillFields(item, []FillField{
			{Target: "release", Field: "album_artist", Value: "艺人", Source: FillCitation{File: "track", Segment: &dir, Quote: "艺人"}},
			{Target: "release", Field: "album", Value: "专辑", Source: FillCitation{File: "track", Segment: &dir, Quote: "专辑"}},
		})
		assertFillReasons(t, checks, []string{"", ""})
	})
}

func TestCheckFillFieldsRejectsReuseWithLongerQuote(t *testing.T) {
	dir := 0
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "track", Path: "星の海 - 测试组/01 曲.flac",
	}}}}}
	got := CheckFillFields(item, []FillField{
		{Target: "release", Field: "album", Value: "星の海", Source: FillCitation{File: "track", Segment: &dir, Quote: "星の海"}},
		{Target: "release", Field: "album_artist", Value: "星の海", Source: FillCitation{File: "track", Segment: &dir, Quote: "星の海 - 测试组"}},
	})
	assertFillReasons(t, got, []string{"album_artist_reused_fragment", "album_artist_reused_fragment"})
}

func assertFillReasons(t *testing.T, checks []FillCheck, want []string) {
	t.Helper()
	var got []string
	for _, check := range checks {
		if check.Accepted != (check.Reason == "") {
			t.Errorf("结果与拒绝原因不一致 %+v", check)
		}
		got = append(got, check.Reason)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("拒绝原因 %q，期望 %q", got, want)
	}
}

func TestCheckFillFieldsRejectsRoleCredits(t *testing.T) {
	for _, tc := range []struct{ source, value string }{
		{"青空&白云", "白云"},
		{"青空＆白云", "白云"},
		{"青空,白云", "白云"},
		{"青空，白云", "白云"},
		{"青空 feat. 白云", "白云"},
		{"青空 / 白云", "白云"},
		{"青空；白云", "白云"},
		{"青空×白云", "白云"},
		{"青空 — 白云", "白云"},
		{"キャラ (CV: 声優名)", "声優名"},
		{"キャラ（cV： 声優名＆歌手）", "歌手"},
		{"FEAT. 青空", "青空"},
		{"ft. 青空", "青空"},
		{"Featuring 青空", "青空"},
		{"WITH 青空", "青空"},
		{"Vo. 青空", "青空"},
		{"Vo．青空", "青空"},
		{"Vocal: 青空", "青空"},
		{"Withers", "Withers"},
		{"Withers", "ers"},
		{"青空 & 白云", "青空和白云"},
		{"青空 & 白云", "白雲"},
	} {
		t.Run(tc.source+"/"+tc.value, func(t *testing.T) {
			item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
				ID: "track", Tags: map[string][]string{"CREDIT": {tc.source}},
				Real: map[string][]string{"composer": {tc.source}},
			}}}}}
			got := CheckFillFields(item, []FillField{{
				Target: "track", Field: "composer", Value: tc.value,
				Source: FillCitation{File: "track", Tag: "CREDIT", Quote: tc.source},
			}})
			assertFillReasons(t, got, []string{"invalid_target_or_field"})
		})
	}
}

func TestCheckFillFieldsRejectsPositions(t *testing.T) {
	carrier, folder, file := 0, 1, 2
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "track", Path: "CD2/Disc 2/1-01 标题 2024 0.flac",
		Tags: map[string][]string{"TRACKNUMBER": {"01"}},
		Scan: map[string]string{"disc_number": "2", "track_number": "01"},
		Real: map[string][]string{"disc_number": {"02"}, "track_number": {"01"}},
	}}}}}
	for _, tc := range []struct {
		field, value, quote, tag string
		segment                  *int
	}{
		{"track_number", "1", "01", "", &file},
		{"track_number", "001", "1-01 标题", "", &file},
		{"disc_number", "2", "CD2", "", &carrier},
		{"disc_number", "02", "Disc 2", "", &folder},
		{"track_number", "1", "1 标题", "", &file},
		{"track_number", "24", "024", "", &file},
		{"track_number", "24", "2024", "", &file},
		{"track_number", "0", "0.flac", "", &file},
		{"track_number", "１", "01", "", &file},
		{"track_number", "1", "01", "", &folder},
		{"track_number", "1", "01", "TRACKNUMBER", nil},
		{"track_number", "2", "Disc 2", "", &folder},
	} {
		t.Run(tc.field+"/"+tc.quote+"→"+tc.value, func(t *testing.T) {
			got := CheckFillFields(item, []FillField{{
				Target: "track", Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "track", Segment: tc.segment, Quote: tc.quote, Tag: tc.tag},
			}})
			assertFillReasons(t, got, []string{"invalid_target_or_field"})
			if got[0].Different {
				t.Fatalf("相同位置或被拒建议被记为差异 %+v", got[0])
			}
		})
	}
	t.Run("数字与扫描不同也拒绝", func(t *testing.T) {
		item.Releases[0].Files[0].Scan["track_number"] = "02"
		got := CheckFillFields(item, []FillField{{
			Target: "track", Field: "track_number", Value: "1",
			Source: FillCitation{File: "track", Segment: &file, Quote: "01"},
		}})
		assertFillReasons(t, got, []string{"invalid_target_or_field"})
		if got[0].Different {
			t.Errorf("被拒的位置不能记为差异 %+v", got)
		}
	})

}

func TestCheckFillFieldsCreditScanSets(t *testing.T) {
	for _, tc := range []struct {
		name, raw                    string
		values, scan, reasons, joins []string
		different                    bool
	}{
		{"与扫描署名一致", "青空＆白云 feat. 星", []string{"青空", "白云", "星"}, []string{"青空", "白云", "星"}, []string{"", "", ""}, []string{"＆", " feat. "}, false},
		{"保留重复人名且依原序", "青空、白云 & 青空", []string{"青空", "白云", "青空"}, []string{"青空、白云 & 青空"}, []string{"", "", ""}, []string{"、", " & "}, true},
		{"扫描已存多人时允许按斜线拆分", "青空 / 白云", []string{"青空", "白云"}, []string{"青空", "白云"}, []string{"", ""}, []string{" / "}, false},
		{"顺序颠倒", "青空＆白云", []string{"白云", "青空"}, nil, []string{"split_mismatch", "split_mismatch"}, nil, false},
		{"原文没有重复人名", "青空＆白云", []string{"青空", "白云", "青空"}, nil, []string{"split_mismatch", "split_mismatch", "split_mismatch"}, nil, false},
		{"多人拆分遗漏最后一位", "青空＆白云 feat. 星", []string{"青空", "白云"}, nil, []string{"split_mismatch", "split_mismatch"}, nil, false},
		{"一行引文无出处", "青空＆白云", []string{"青空", "雨"}, nil, []string{"split_mismatch", "quote_not_found"}, nil, false},
		{"扫描署名中的斜线属于同一个艺人", "22/7", []string{"22/7"}, []string{"22/7"}, []string{""}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := FillFile{ID: "a", Tags: map[string][]string{"ARTIST": {tc.raw}}, Artists: tc.scan}
			item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{
				file, {ID: "b", Tags: map[string][]string{"ARTIST": {"山"}}},
			}}}}
			fields := []FillField{{Target: "b", Field: "artist", Value: "山", Source: FillCitation{File: "b", Tag: "ARTIST", Quote: "山"}}}
			var splitIndices []int
			for _, value := range tc.values {
				splitIndices = append(splitIndices, len(fields))
				fields = append(fields, FillField{Target: "a", Field: "artist", Value: value, Source: FillCitation{File: "a", Tag: "ARTIST", Quote: value}})
			}
			got := CheckFillFields(item, fields)
			assertFillReasons(t, got, append([]string{""}, tc.reasons...))
			if !got[0].Different {
				t.Fatal("独立目标应保留差异")
			}
			for _, check := range got[1:] {
				if check.Different != tc.different {
					t.Errorf("署名差异 %+v，期望 %v", check, tc.different)
				}
			}
			if tc.joins != nil {
				split, ok := fillArtistSplit(file, got, splitIndices)
				if !ok || !slices.Equal(split.Parts, tc.values) || !slices.Equal(split.Joins, tc.joins) {
					t.Fatalf("署名拆分 %+v，期望姓名 %q 和连接符 %q", split, tc.values, tc.joins)
				}
			}
		})
	}
}

func TestCheckFillFieldsKeepsAlbumArtistTrackRoster(t *testing.T) {
	names := []string{"Artist A", "Artist B", "Artist C", "Artist D", "Artist E", "Artist F", "Artist G", "Artist H", "Artist I", "Artist J"}
	roster := strings.Join(names, ", ")
	release := FillRelease{
		ID: "release", Artists: []string{"Various Artists"}, Scan: map[string]string{"album_artist": "Various Artists"},
	}
	for i, name := range names {
		id := fmt.Sprintf("%02d", i+1)
		release.Files = append(release.Files, FillFile{
			ID: id, Path: "Mix/" + id + ".flac",
			Tags: map[string][]string{"ARTIST": {name}, "ALBUMARTIST": {roster}},
			Real: map[string][]string{"artist": {name}, "album_artist": {roster}},
		})
	}
	item := FillItem{Releases: []FillRelease{release}}
	for _, tc := range []struct {
		name   string
		values []string
	}{
		{"照抄名单", []string{roster}},
		{"逐名拆分", names},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields []FillField
			file := release.Files[0]
			for _, value := range tc.values {
				fields = append(fields, FillField{Target: release.ID, Field: "album_artist", Value: value,
					Source: FillCitation{File: file.ID, Tag: "ALBUMARTIST", Quote: value}})
			}
			checks := CheckFillFields(item, fields)
			if len(checks) != len(fields) {
				t.Fatalf("核对结果数 = %d，期望 %d", len(checks), len(fields))
			}
			for _, check := range checks {
				if !check.Accepted || check.Different || check.Reason != "album_artist_track_roster" || len(check.Parts) != 0 {
					t.Errorf("建议 %q 应接受且不产生差异或署名细分，实际 %+v", check.Value, check)
				}
			}
			if writes := correctionWrites(item, checks); len(writes) != 0 {
				t.Errorf("群星名单生成了修正写入或 local_credit_parts 署名细分：%+v", writes)
			}
		})
	}
}

func TestCheckFillFieldsTrialEvidence(t *testing.T) {
	dir, cue := 0, 1
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "track", Path: "夜航 {NetEase, WEB} {Hong Kong Release}/01 曲.flac", Cue: "夜航/KICM-3038.cue",
		Tags:     map[string][]string{"ARTIST": {"周杰伦 (Jay Chou)", "キャラ (CV: 声優)"}, "COMMENT": {"夜航 - Single", "星舟 (Deluxe Edition)"}},
		Readings: map[string]map[string]string{"gbk": {"title": "星舟 [FLAC]"}},
	}}}}}
	for _, tc := range []struct {
		name, target, field, value string
		citation                   FillCitation
		reason                     string
	}{
		{"花括号逗号分隔介质", "release", "medium", "WEB", FillCitation{Segment: &dir, Quote: "{NetEase, WEB}"}, ""},
		{"花括号地区去 Release", "release", "region", "Hong Kong", FillCitation{Segment: &dir, Quote: "Hong Kong Release"}, ""},
		{"CUE 文件名目录号", "release", "catalog_number", "KICM-3038", FillCitation{CueSegment: &cue, Quote: "KICM-3038.cue"}, ""},
		{"凭记忆的目录号", "release", "catalog_number", "KICM-3039", FillCitation{CueSegment: &cue, Quote: "KICM-3039"}, "quote_not_found"},
		{"保留 Single 后缀", "release", "album", "夜航 - Single", FillCitation{Tag: "COMMENT", Quote: "夜航 - Single"}, ""},
		{"Single 另填类型", "release", "album_type", "Single", FillCitation{Tag: "COMMENT", Quote: "夜航 - Single"}, ""},
		{"禁止删 Single", "release", "album", "夜航", FillCitation{Tag: "COMMENT", Quote: "夜航 - Single"}, "unsupported_transformation"},
		{"保留 Deluxe Edition 后缀", "release", "album", "星舟 (Deluxe Edition)", FillCitation{Tag: "COMMENT", Quote: "星舟 (Deluxe Edition)"}, ""},
		{"Deluxe Edition 另填版本", "release", "edition", "Deluxe Edition", FillCitation{Tag: "COMMENT", Quote: "星舟 (Deluxe Edition)"}, ""},
		{"禁止删 Deluxe Edition", "release", "album", "星舟", FillCitation{Tag: "COMMENT", Quote: "星舟 (Deluxe Edition)"}, "unsupported_transformation"},
		{"艺人去同人别名", "track", "artist", "周杰伦", FillCitation{Tag: "ARTIST", Quote: "周杰伦 (Jay Chou)"}, ""},
		{"同人别名单列", "track", "alias", "Jay Chou", FillCitation{Tag: "ARTIST", Quote: "周杰伦 (Jay Chou)"}, ""},
		{"CV 角色括注不能当别名", "track", "alias", "声優", FillCitation{Tag: "ARTIST", Quote: "キャラ (CV: 声優)"}, "unsupported_transformation"},
		{"旧编码读法保留原文", "track", "title", "星舟 [FLAC]", FillCitation{Tag: "title", Encoding: "gbk", Quote: "星舟 [FLAC]"}, ""},
		{"旧编码读法删除噪声", "track", "title", "星舟", FillCitation{Tag: "title", Encoding: "gbk", Quote: "星舟 [FLAC]"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.citation.File = "track"
			assertFillReasons(t, CheckFillFields(item, []FillField{{Target: tc.target, Field: tc.field, Value: tc.value, Source: tc.citation}}), []string{tc.reason})
		})
	}
}

func TestCheckFillFieldsTitlePreservesVersionAndCredit(t *testing.T) {
	for _, note := range []string{"(Live)", "(Instrumental)", "(Remastered 2011)", "(feat. X)"} {
		t.Run(note, func(t *testing.T) {
			title := "夜航 " + note
			filename := "2-04 " + title + " [FLAC, 24bit].flac"
			segment := 1
			item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{ID: "track", Path: "合成专辑/" + filename}}}}}
			field := FillField{Target: "track", Field: "title", Value: title, Source: FillCitation{File: "track", Segment: &segment, Quote: filename}}
			assertFillReasons(t, CheckFillFields(item, []FillField{field}), []string{""})
			field.Value = "夜航"
			assertFillReasons(t, CheckFillFields(item, []FillField{field}), []string{"unsupported_transformation"})
		})
	}
}

func TestCheckFillFieldsRejectsSplittingStoredArtist22Slash7(t *testing.T) {
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "track", Artists: []string{"22/7"}, Tags: map[string][]string{"ARTIST": {"22/7"}},
		Real: map[string][]string{"artist": {"22/7"}},
	}}}}}
	checks := CheckFillFields(item, []FillField{
		{Target: "track", Field: "artist", Value: "22", Source: FillCitation{File: "track", Tag: "ARTIST", Quote: "22"}},
		{Target: "track", Field: "artist", Value: "7", Source: FillCitation{File: "track", Tag: "ARTIST", Quote: "7"}},
	})
	for _, check := range checks {
		if check.Accepted {
			t.Errorf("扫描层只存了一个真实艺人 22/7，不应接受拆名 %+v", check)
		}
	}
}

func TestCheckFillAnswersNelsonsMultiValueAlbumArtist(t *testing.T) {
	const conductor = "Andris Nelsons"
	const orchestra = "Wiener Philharmoniker"
	item := FillItem{Releases: []FillRelease{{
		ID: "release", Artists: []string{orchestra, conductor},
		Files: []FillFile{{ID: "file", Tags: map[string][]string{"ALBUMARTIST": {conductor, orchestra}}}},
	}}}
	for _, tc := range []struct {
		name   string
		values []string
		reason string
	}{
		{"依原标签值顺序", []string{conductor, orchestra}, ""},
		{"标签值数不等", []string{conductor}, "split_mismatch"},
		{"标签值顺序颠倒", []string{orchestra, conductor}, "split_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var answers []FillCheck
			var reasons []string
			for _, value := range tc.values {
				answers = append(answers, FillCheck{FillField: FillField{
					Target: "release", Field: "album_artist", Value: value,
					Source: FillCitation{File: "file", Tag: "ALBUMARTIST", Quote: value},
				}})
				reasons = append(reasons, tc.reason)
			}
			checks := CheckFillAnswers(item, answers)
			assertFillReasons(t, checks, reasons)
			for _, check := range checks {
				if check.Unverified != (tc.reason != "") || check.Different {
					t.Errorf("多值署名核对结果 %+v", check)
				}
			}
			if tc.reason == "" {
				writes := correctionWrites(item, checks)
				if len(writes) != 1 || writes[0].split == nil ||
					!slices.Equal(writes[0].split.Parts, tc.values) || !slices.Equal(writes[0].split.Joins, []string{""}) ||
					writes[0].value != conductor+" / "+orchestra {
					t.Fatalf("多值标签应按原顺序写入多人署名，实际 %+v", writes)
				}
			}
		})
	}
}
