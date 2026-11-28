package curation

import "testing"

func TestCheckFillFieldsModelMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, field, raw, quote, value, reason string
	}{
		{"厂牌保留连字符与括注", "label", "℗ 2024 Sony Music - Japan (Archive)", "℗ 2024 Sony Music - Japan (Archive)", "Sony Music - Japan (Archive)", ""},
		{"厂牌不能按连字符拆分", "label", "Sony Music - Japan", "Sony Music", "Sony Music", "unsupported_transformation"},
		{"厂牌不能按括注拆分", "label", "Sony Music (Japan)", "Japan", "Japan", "unsupported_transformation"},
		{"厂牌引文缺值", "label", "℗ 2024 Sony Music - Japan", "℗ 2024", "Sony Music - Japan", "unsupported_transformation"},
		{"从流派标签引用一个值", "genre", "Genre: R&B / Soul；Jazz, Vocal", "Jazz, Vocal", "Jazz, Vocal", ""},
		{"流派引文缺值", "genre", "R&B / Soul; Jazz", "Jazz", "R&B / Soul", "unsupported_transformation"},
		{"一行不能填多个流派", "genre", "Soul；Jazz", "Soul；Jazz", "Soul；Jazz", "invalid_genre"},
		{"发行日期保留年精度", "release_date", "发行：2024", "2024", "2024", ""},
		{"发行日期保留月精度", "release_date", "发行：2024-02", "2024-02", "2024-02", ""},
		{"发行日期保留日精度", "release_date", "发行：2024-02-29", "2024-02-29", "2024-02-29", ""},
		{"发行日期引文缺值", "release_date", "发行：2024-02-29", "2024-02", "2024-02-29", "unsupported_transformation"},
		{"发行日期不能缩减原文精度", "release_date", "发行：2024-02-29", "2024-02", "2024-02", "unsupported_transformation"},
		{"发行日期格式错误", "release_date", "2024/02/29", "2024/02/29", "2024/02/29", "invalid_date"},
		{"发行日期不存在", "release_date", "2024-02-30", "2024-02-30", "2024-02-30", "invalid_date"},
		{"发行日期与扫描年份矛盾", "release_date", "2023-12", "2023-12", "2023-12", "year_conflict"},
		{"曲目ISRC允许连字符", "isrc", "ISRC: QM-Z9X-24-00001", "QM-Z9X-24-00001", "QM-Z9X-24-00001", ""},
		{"曲目ISRC引文缺值", "isrc", "ISRC: QM-Z9X-24-00001", "ISRC", "QMZ9X2400001", "unsupported_transformation"},
		{"曲目ISRC格式错误", "isrc", "QM-Z9X-24-0000X", "QM-Z9X-24-0000X", "QM-Z9X-24-0000X", "invalid_isrc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := FillItem{Releases: []FillRelease{{
				ID: "release", Scan: map[string]string{"year": "2024"},
				Files: []FillFile{{ID: "track", Tags: map[string][]string{"COMMENT": {tc.raw}}}},
			}}}
			target := "release"
			if tc.field == "isrc" {
				target = "track"
			}
			checks := CheckFillFields(item, []FillField{{
				Target: target, Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "track", Tag: "COMMENT", Quote: tc.quote},
			}})
			assertFillReasons(t, checks, []string{tc.reason})
			if checks[0].Different != (tc.reason == "") {
				t.Errorf("缺少扫描值时，可接受的建议应标为不同：%+v", checks[0])
			}
		})
	}
}

func TestCheckFillFieldsModelReleaseDateAndProposedYear(t *testing.T) {
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "track", Tags: map[string][]string{"COMMENT": {"2024-02-29", "2023", "2024"}},
	}}}}}
	date := FillField{Target: "release", Field: "release_date", Value: "2024-02-29",
		Source: FillCitation{File: "track", Tag: "COMMENT", Quote: "2024-02-29"}}
	for _, tc := range []struct{ year, reason string }{{"2024", ""}, {"2023", "year_conflict"}} {
		t.Run(tc.year, func(t *testing.T) {
			year := FillField{Target: "release", Field: "year", Value: tc.year,
				Source: FillCitation{File: "track", Tag: "COMMENT", Quote: tc.year}}
			assertFillReasons(t, CheckFillFields(item, []FillField{date, year}), []string{tc.reason, ""})
			assertFillReasons(t, CheckFillFields(item, []FillField{year, date}), []string{"", tc.reason})
		})
	}
}

func TestCheckFillFieldsModelMetadataScope(t *testing.T) {
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "track", Tags: map[string][]string{"COMMENT": {"1", "en", "Latn", "CD", "QMZ9X2400001", "Jazz", "2024"}},
	}}}}}
	for _, tc := range []struct{ target, field, value string }{
		{"track", "track_number", "1"}, {"track", "disc_number", "1"},
		{"release", "language", "en"}, {"release", "script", "Latn"}, {"release", "source_type", "CD"},
		{"release", "isrc", "QMZ9X2400001"}, {"track", "label", "Jazz"},
		{"track", "genre", "Jazz"}, {"track", "release_date", "2024"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			field := FillField{Target: tc.target, Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "track", Tag: "COMMENT", Quote: tc.value}}
			assertFillReasons(t, CheckFillFields(item, []FillField{field}), []string{"invalid_target_or_field"})
		})
	}
}
