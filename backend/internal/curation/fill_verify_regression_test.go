package curation

import (
	"slices"
	"testing"
)

func TestCheckFillFieldsPreviouslyRejectedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, field, tag, raw, scan, real string
		values                            []string
	}{
		{"注释中的厂牌", "label", "COMMENT", "由合成唱片社发行，2024 年重印", "", "", []string{"合成唱片社"}},
		{"描述中的厂牌", "label", "DESCRIPTION", "测试版由海岛唱片出版", "", "", []string{"海岛唱片"}},
		{"注释中的地区", "region", "COMMENT", "日本首发，后续再版", "", "", []string{"日本"}},
		{"描述中的地区", "region", "DESCRIPTION", "发行地区：中国台湾，附册", "", "", []string{"中国台湾"}},
		{"注释中的目录号", "catalog_number", "COMMENT", "编号 SYN-2401；二次压制", "", "", []string{"SYN-2401"}},
		{"描述中的目录号折叠大小写宽度", "catalog_number", "DESCRIPTION", "再版编号 ＳＹＮ－２４０２", "", "", []string{"syn-2402"}},
		{"斜线分隔流派", "genre", "GENRE", "Ambient / Drone", "", "", []string{"Ambient", "Drone"}},
		{"逗号分隔流派", "genre", "GENRE", "experimental,electronic,abstract", "", "", []string{"experimental", "electronic", "abstract"}},
		{"专辑名中的现场类型", "album_type", "ALBUM", "Across the Station Live 2024", "Album", "", []string{"Live"}},
		{"目录花括号中的厂牌", "label", "", "夜潮 {合成音像, SYN-8740, 2CD}", "", "", []string{"合成音像"}},
		{"无空格横线的别名", "alias", "", "Quinn Vale (奎因·维尔)-First Light (1997) [FLAC]", "", "", []string{"奎因·维尔"}},
		{"WEB与扫描值等价", "medium", "", "河岸 [WEB FLAC 24bit-48kHz]", "web", "", []string{"WEB"}},
		{"WEB与真实介质标签等价", "medium", "", "长夜 [WEB FLAC]", "Digital Media", "Digital Media", []string{"WEB"}},
		{"CD与扫描值等价", "medium", "", "雨港 {合成音像, CD FLAC}", "compact disc", "compact disc", []string{"CD"}},
		{"折叠后的厂牌与扫描值等价", "label", "DESCRIPTION", "测试版：Ｓｙｎｔｈ Ｒｅｃｏｒｄｓ", "Synth Records", "", []string{"synth records"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := FillFile{ID: "file"}
			source := FillCitation{File: file.ID, Tag: tc.tag, Quote: tc.raw}
			if tc.tag == "" {
				dir := 0
				source.Segment = &dir
				file.Path = tc.raw + "/01.flac"
			} else {
				file.Tags = map[string][]string{tc.tag: {tc.raw}}
			}
			if tc.real != "" {
				file.Real = map[string][]string{tc.field: {tc.real}}
			}
			item := FillItem{Releases: []FillRelease{{
				ID: "release", Artists: []string{"Quinn Vale"}, Scan: map[string]string{tc.field: tc.scan},
				Files: []FillFile{file},
			}}}
			var fields []FillField
			for _, value := range tc.values {
				fields = append(fields, FillField{Target: "release", Field: tc.field, Value: value, Source: source})
			}
			checks := CheckFillFields(item, fields)
			assertFillReasons(t, checks, make([]string, len(fields)))
			wantDifferent := tc.scan == "" || tc.field == "album_type"
			for _, check := range checks {
				if check.Different != wantDifferent {
					t.Errorf("Different = %t，期望 %t，建议 %+v", check.Different, wantDifferent, check)
				}
			}
			if writes := correctionWrites(item, checks); !wantDifferent && len(writes) != 0 {
				t.Errorf("等价值产生修正 %+v", writes)
			}
		})
	}
}

func TestCheckFillFieldsRejectsFilenameReplacementForRealArtist(t *testing.T) {
	const filename = "10 - 合成艺人甲 - 同一曲名.flac"
	const real = "合成艺人乙"
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "file", TrackID: "track", Path: "合成发行/" + filename, Artists: []string{real},
		Tags: map[string][]string{"ARTIST": {real}}, Real: map[string][]string{"artist": {real}},
		Scan: map[string]string{"artist": real, "track_number": "10"},
	}}}}}
	segment := 1
	checks := CheckFillFields(item, []FillField{{
		Target: "file", Field: "artist", Value: "合成艺人甲",
		Source: FillCitation{File: "file", Segment: &segment, Quote: filename},
	}})
	assertFillReasons(t, checks, []string{"real_tag_replacement"})
	if writes := correctionWrites(item, checks); len(writes) != 0 {
		t.Errorf("真实艺人标签受到保护，实际写入 %+v", writes)
	}
}

func TestCheckFillFieldsMediaAndBarcodeValidation(t *testing.T) {
	for _, tc := range []struct {
		field, raw, quote, value, scan, reason string
	}{
		{"medium", "夜潮 {合成音像, SYN-8740, 2CD}", "2CD", "2CD", "CD", ""},
		{"medium", "合成奏鸣曲 (SACD Hybrid)", "SACD Hybrid", "SACD Hybrid", "", ""},
		{"medium", "合成协奏曲 [SHM-CD]", "SHM-CD", "SHM-CD", "", ""},
		{"medium", "水晶盘", "水晶盘", "水晶盘", "", "invalid_value"},
		{"barcode", "条码 0123-4567 8901", "条码 0123-4567 8901", "0123-4567 8901", "", ""},
		{"barcode", "条码 1234567", "1234567", "1234567", "", "invalid_value"},
		{"barcode", "条码 123456789012345", "123456789012345", "123456789012345", "", "invalid_value"},
		{"barcode", "条码 X12345678", "X12345678", "X12345678", "", "invalid_value"},
		{"label", "合成厂牌 / 再版", "再版", "合成厂牌", "", "value_not_in_quote"},
		{"label", "合成厂牌 / 再版", "合成厂牌 / 首版", "合成厂牌", "", "quote_not_found"},
	} {
		t.Run(tc.value+"/"+tc.quote, func(t *testing.T) {
			item := FillItem{Releases: []FillRelease{{
				ID: "release", Scan: map[string]string{tc.field: tc.scan},
				Files: []FillFile{{ID: "file", Tags: map[string][]string{"COMMENT": {tc.raw}}}},
			}}}
			checks := CheckFillFields(item, []FillField{{
				Target: "release", Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "file", Tag: "COMMENT", Quote: tc.quote},
			}})
			assertFillReasons(t, checks, []string{tc.reason})
			wantChange := tc.reason == "" && tc.scan == ""
			writes := correctionWrites(item, checks)
			if checks[0].Different != wantChange || (len(writes) == 1) != wantChange {
				t.Errorf("期望写修正 = %t，核对 %+v，写入 %+v", wantChange, checks, writes)
			}
		})
	}
}

func TestCorrectionWritesMergeScanAlbumTypes(t *testing.T) {
	for _, tc := range []struct {
		name, scan, value, reason string
		want                      []string
	}{
		{"同义词归一", "Album", "原声带", "", []string{"Album", "Soundtrack"}},
		{"合并主类型和副类型", "Album", "Live", "", []string{"Album", "Live"}},
		{"模型主类型优先并保留扫描副类型", "Album; Live", "迷你专辑", "", []string{"EP", "Live"}},
		{"已有同义类型", "Album; Soundtrack", "原声带", "", nil},
		{"未知类型保留原文待核实", "Album", "漂流纪念版", "album_type_unknown", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := FillItem{Releases: []FillRelease{{
				ID: "release", Scan: map[string]string{"album_type": tc.scan},
				Files: []FillFile{{ID: "file", Tags: map[string][]string{"ALBUM": {"夜潮 " + tc.value}}}},
			}}}
			checks := CheckFillAnswers(item, []FillCheck{{FillField: FillField{
				Target: "release", Field: "album_type", Value: tc.value,
				Source: FillCitation{File: "file", Tag: "ALBUM", Quote: "夜潮 " + tc.value},
			}}})
			assertFillReasons(t, checks, []string{tc.reason})
			writes := correctionWrites(item, checks)
			if tc.reason == "album_type_unknown" {
				if !checks[0].Unverified || len(writes) != 1 || writes[0].value != tc.value || len(writes[0].reviewBasis) != 1 {
					t.Fatalf("应写入待核实原文 %q，核对 %+v，写入 %+v", tc.value, checks, writes)
				}
				return
			}
			if checks[0].Different != (tc.want != nil) {
				t.Fatalf("专辑类型差异 %+v，期望写入 %q", checks, tc.want)
			}
			if tc.want == nil {
				if len(writes) != 0 {
					t.Errorf("期望无修正，实际 %+v", writes)
				}
				return
			}
			if len(writes) != 1 || writes[0].display != "album_types" {
				t.Fatalf("期望一条专辑类型修正，实际 %+v", writes)
			}
			write := writes[0]
			intent, err := correctionIntent(write.display, write.value, mergedFillAlbumTypes(write.scan, write.value))
			got, _ := intent.Value.([]string)
			if err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("写入类型 %q，期望 %q，错误 %v", got, tc.want, err)
			}
		})
	}
}

func TestCheckFillFieldsRejectsAliasForArtistNameSuffix(t *testing.T) {
	const directory = "MaRissa Vale (玛丽莎·维尔)-First Light"
	segment := 0
	item := FillItem{Releases: []FillRelease{{
		ID: "release", Artists: []string{"Rissa Vale"},
		Files: []FillFile{{ID: "file", Path: directory + "/01.flac"}},
	}}}
	checks := CheckFillFields(item, []FillField{{
		Target: "release", Field: "alias", Value: "玛丽莎·维尔",
		Source: FillCitation{File: "file", Segment: &segment, Quote: directory},
	}})
	assertFillReasons(t, checks, []string{"unsupported_transformation"})
}
