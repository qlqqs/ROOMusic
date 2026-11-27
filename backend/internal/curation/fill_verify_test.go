package curation

import (
	"slices"
	"testing"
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
		{"标签原文", "release", "album", "星の海", FillCitation{File: "track", Tag: "ALBUM", Quote: "  星の海（初回盤） FLAC  "}, ""},
		{"引文在第二个标签值", "release", "album", "另一张专辑", FillCitation{File: "track", Tag: "ALBUM", Quote: "另一张专辑"}, ""},
		{"目录原文", "release", "album", "星の海", FillCitation{File: "track", Segment: &dir, Quote: "星の海"}, ""},
		{"文件名去位置与扩展名", "track", "title", "星の海", FillCitation{File: "track", Segment: &file, Quote: "01 星の海.flac"}, ""},
		{"引文不存在", "release", "album", "星の海", FillCitation{File: "track", Tag: "ALBUM", Quote: "星的海"}, "quote_not_found"},
		{"引文位于别的标签", "release", "album", "Ａ面とＢ面", FillCitation{File: "track", Tag: "ALBUM", Quote: "Ａ面とＢ面"}, "quote_not_found"},
		{"引文位于别的路径段", "release", "album", "曲库", FillCitation{File: "track", Segment: &dir, Quote: "曲库"}, "quote_not_found"},
		{"未知路径段", "release", "album", "星の海", FillCitation{File: "track", Segment: &outside, Quote: "星の海"}, "unknown_path_segment"},
		{"同时选择标签与路径", "release", "album", "星の海", FillCitation{File: "track", Tag: "ALBUM", Segment: &dir, Quote: "星の海"}, "invalid_source_selector"},
		{"未知文件", "track", "title", "另一首", FillCitation{File: "missing", Tag: "TITLE", Quote: "另一首"}, "unknown_source_file"},
		{"引用其他曲目的文件", "track", "title", "另一首", FillCitation{File: "other", Tag: "TITLE", Quote: "另一首"}, "invalid_target_or_field"},
		{"任意截词", "release", "album", "星", FillCitation{File: "track", Tag: "ALBUM", Quote: "星"}, "unsupported_transformation"},
		{"从引文外补字", "track", "title", "Ａ面とＢ面", FillCitation{File: "track", Tag: "TITLE", Quote: "Ａ面"}, "unsupported_transformation"},
		{"新增字符", "release", "album", "新・星の海", FillCitation{File: "track", Tag: "ALBUM", Quote: "星の海"}, "unsupported_transformation"},
		{"翻译改写", "release", "album", "星之海", FillCitation{File: "track", Tag: "ALBUM", Quote: "星の海"}, "unsupported_transformation"},
		{"保留全角原文", "track", "title", "Ａ面とＢ面", FillCitation{File: "track", Tag: "TITLE", Quote: "Ａ面とＢ面"}, ""},
		{"引文不能折叠宽度", "track", "title", "A面とB面", FillCitation{File: "track", Tag: "TITLE", Quote: "A面とB面"}, "quote_not_found"},
		{"建议不能折叠宽度", "track", "title", "A面とB面", FillCitation{File: "track", Tag: "TITLE", Quote: "Ａ面とＢ面"}, "unsupported_transformation"},
		{"空白半角横线", "release", "album", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海 - 测试组"}, ""},
		{"空白短横线", "release", "album", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海 – 测试组"}, ""},
		{"空白长横线", "track", "title", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海 — 测试组"}, ""},
		{"无空白横线", "release", "album", "星の海", FillCitation{File: "track", Tag: "COMMENT", Quote: "星の海-测试组"}, "unsupported_transformation"},
		{"保留标题标点", "track", "title", "Love / Hate & Hope, Again", FillCitation{File: "track", Tag: "COMMENT", Quote: "Love / Hate & Hope, Again"}, ""},
		{"标题不按署名标点切分", "track", "title", "Love", FillCitation{File: "track", Tag: "COMMENT", Quote: "Love"}, "unsupported_transformation"},
		{"括注内的横线不能切出曲名", "track", "title", "特典", FillCitation{File: "track", Tag: "COMMENT", Quote: "特典"}, "unsupported_transformation"},
		{"不能用括注填专辑名", "release", "album", "初回盤", FillCitation{File: "track", Tag: "ALBUM", Quote: "初回盤"}, "unsupported_transformation"},
		{"不能用括注填归组名", "曲库/星の海", "group", "初回盤", FillCitation{File: "track", Tag: "ALBUM", Quote: "初回盤"}, "unsupported_transformation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckFillFields(item, []FillField{{Target: tc.target, Field: tc.field, Value: tc.value, Source: tc.source}})
			if len(got) != 1 || got[0].Reason != tc.reason || got[0].Accepted != (tc.reason == "") {
				t.Fatalf("核对结果 %+v，期望原因 %q", got, tc.reason)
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
	for _, tc := range []struct{ field, source, value string }{
		{"year", "夜航 (2024-02-11)", "2024"},
		{"region", "夜航（日本）", "日本"},
		{"medium", "夜航 [CD]", "CD"},
		{"album_type", "夜航【原声带】", "原声带"},
		{"catalog_number", "夜航（JP-X12）", "JP-X12"},
		{"barcode", "夜航 [4900000000000]", "4900000000000"},
		{"edition", "夜航【初回限定盤】", "初回限定盤"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
				ID: "track", Tags: map[string][]string{"COMMENT": {tc.source}},
			}}}}}
			got := CheckFillFields(item, []FillField{{
				Target: "release", Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "track", Tag: "COMMENT", Quote: tc.source},
			}})
			if len(got) != 1 || !got[0].Accepted {
				t.Fatalf("括注取值失败 %+v", got)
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
		{"删除真实标签的括注与空白", []FillField{{"release", "album", "真专辑", tag("a", "ALBUM", " 真专辑（加曲） ")}}, []string{""}},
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

func TestCheckFillFieldsCredits(t *testing.T) {
	for _, tc := range []struct{ source, value, reason string }{
		{"青空&白云", "白云", ""},
		{"青空＆白云", "白云", ""},
		{"青空,白云", "白云", ""},
		{"青空，白云", "白云", ""},
		{"青空 feat. 白云", "白云", ""},
		{"青空 / 白云", "白云", ""},
		{"青空；白云", "白云", ""},
		{"青空×白云", "白云", ""},
		{"青空 — 白云", "白云", ""},
		{"キャラ (CV: 声優名)", "声優名", ""},
		{"キャラ（cV： 声優名＆歌手）", "歌手", ""},
		{"FEAT. 青空", "青空", ""},
		{"ft. 青空", "青空", ""},
		{"Featuring 青空", "青空", ""},
		{"WITH 青空", "青空", ""},
		{"Vo. 青空", "青空", ""},
		{"Vo．青空", "青空", ""},
		{"Vocal: 青空", "青空", ""},
		{"Withers", "Withers", ""},
		{"Withers", "ers", "unsupported_transformation"},
		{"青空 & 白云", "青空和白云", "unsupported_transformation"},
		{"青空 & 白云", "白雲", "unsupported_transformation"},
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
			assertFillReasons(t, got, []string{tc.reason})
		})
	}
}

func TestCheckFillFieldsPositions(t *testing.T) {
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
		reason                   string
	}{
		{"track_number", "1", "01", "", &file, ""},
		{"track_number", "001", "1-01 标题", "", &file, ""},
		{"disc_number", "2", "CD2", "", &carrier, ""},
		{"disc_number", "02", "Disc 2", "", &folder, ""},
		{"track_number", "1", "1 标题", "", &file, "unsupported_transformation"},
		{"track_number", "24", "024", "", &file, "unsupported_transformation"},
		{"track_number", "24", "2024", "", &file, "unsupported_transformation"},
		{"track_number", "0", "0.flac", "", &file, "invalid_position"},
		{"track_number", "１", "01", "", &file, "invalid_position"},
		{"track_number", "1", "01", "", &folder, "quote_not_found"},
		{"track_number", "1", "01", "TRACKNUMBER", nil, "position_requires_path"},
		{"track_number", "2", "Disc 2", "", &folder, "real_tag_replacement"},
	} {
		t.Run(tc.field+"/"+tc.quote+"→"+tc.value, func(t *testing.T) {
			got := CheckFillFields(item, []FillField{{
				Target: "track", Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "track", Segment: tc.segment, Quote: tc.quote, Tag: tc.tag},
			}})
			assertFillReasons(t, got, []string{tc.reason})
			if got[0].Different {
				t.Fatalf("相同位置或被拒建议被记为差异 %+v", got[0])
			}
		})
	}
	t.Run("数值不同才计扫描差异", func(t *testing.T) {
		item.Releases[0].Files[0].Scan["track_number"] = "02"
		got := CheckFillFields(item, []FillField{{
			Target: "track", Field: "track_number", Value: "1",
			Source: FillCitation{File: "track", Segment: &file, Quote: "01"},
		}})
		assertFillReasons(t, got, []string{""})
		if !got[0].Different {
			t.Errorf("建议 1 与扫描 02 应记为差异 %+v", got)
		}
	})

}

func TestCheckFillFieldsCreditScanSets(t *testing.T) {
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{
		{ID: "a", Tags: map[string][]string{"ARTIST": {"青空＆白云 feat. 星"}}, Scan: map[string]string{"artist": "青空 / 白云"}},
		{ID: "b", Tags: map[string][]string{"ARTIST": {"山"}}},
	}}}}
	for _, tc := range []struct {
		name      string
		values    []string
		different bool
	}{
		{"顺序一致", []string{"青空", "白云"}, false},
		{"顺序颠倒", []string{"白云", "青空"}, false},
		{"重复值去重", []string{"青空", "白云", "青空"}, false},
		{"遗漏值", []string{"青空"}, true},
		{"添加通过值", []string{"青空", "白云", "星"}, true},
		{"添加被拒值", []string{"青空", "白云", "雨"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := []FillField{{Target: "b", Field: "artist", Value: "山", Source: FillCitation{File: "b", Tag: "ARTIST", Quote: "山"}}}
			for _, value := range tc.values {
				fields = append(fields, FillField{Target: "a", Field: "artist", Value: value, Source: FillCitation{File: "a", Tag: "ARTIST", Quote: value}})
			}
			got := CheckFillFields(item, fields)
			if len(got) != len(fields) || !got[0].Accepted || !got[0].Different {
				t.Fatalf("独立目标的扫描差异错误 %+v", got)
			}
			for _, check := range got[1:] {
				if check.Value == "雨" {
					if check.Accepted || check.Reason != "quote_not_found" || check.Different {
						t.Errorf("被拒值参与差异比较 %+v", check)
					}
				} else if !check.Accepted || check.Different != tc.different {
					t.Errorf("署名差异 %+v，期望 %v", check, tc.different)
				}
			}
		})
	}
}
