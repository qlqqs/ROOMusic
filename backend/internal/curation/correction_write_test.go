package curation

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func TestCorrectionWritesOnlyChangedDisplayValues(t *testing.T) {
	for _, tc := range []struct {
		field, target, scan, changed string
	}{
		{"label", "release", "合成厂牌", "新厂牌"},
		{"release_date", "release", "2014-01", "2014-01-19"},
		{"title", "file", "扫描曲名", "新曲名"},
		{"year", "release", "2014", "2015"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			scan := map[string]string{tc.field: tc.scan}
			item := FillItem{Releases: []FillRelease{{
				ID: "release", Scan: scan,
				Files: []FillFile{{ID: "file", TrackID: "track", Scan: scan,
					Tags: map[string][]string{"COMMENT": {tc.scan, tc.changed}},
				}},
			}}}
			for _, value := range []string{tc.scan, tc.changed} {
				t.Run(value, func(t *testing.T) {
					checks := CheckFillFields(item, []FillField{{
						Target: tc.target, Field: tc.field, Value: value,
						Source: FillCitation{File: "file", Tag: "COMMENT", Quote: value},
					}})
					assertFillReasons(t, checks, []string{""})
					if checks[0].Different != (value == tc.changed) {
						t.Errorf("扫描值为 %q，核对结果为 %+v", tc.scan, checks[0])
					}
					writes := correctionWrites(item, checks)
					if value == tc.scan {
						if len(writes) != 0 {
							t.Errorf("与扫描值相同的字段产生了修正：%+v", writes)
						}
					} else if len(writes) != 1 || writes[0].display != tc.field || writes[0].value != value {
						t.Errorf("期望写一条 %s=%q 的修正，收到 %+v", tc.field, value, writes)
					}
				})
			}
		})
	}
}

func TestCorrectionWritesCompareWholeGenreList(t *testing.T) {
	item := FillItem{Releases: []FillRelease{{
		ID: "release", Scan: map[string]string{"genre": "ＳＯＵＬ； Jazz、Folk"},
		Files: []FillFile{{ID: "file", Tags: map[string][]string{"GENRE": {"Soul; JAZZ; Folk; Rock"}}}},
	}}}
	for _, tc := range []struct {
		name      string
		values    []string
		different bool
	}{
		{"equivalent_list", []string{"Soul", "JAZZ", "Folk"}, false},
		{"same_set_in_different_order", []string{"Folk", "Soul", "JAZZ"}, false},
		{"one_value_changed", []string{"Soul", "JAZZ", "Rock"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields []FillField
			for _, value := range tc.values {
				fields = append(fields, FillField{Target: "release", Field: "genre", Value: value,
					Source: FillCitation{File: "file", Tag: "GENRE", Quote: value}})
			}
			checks := CheckFillFields(item, fields)
			assertFillReasons(t, checks, []string{"", "", ""})
			for _, check := range checks {
				if check.Different != tc.different {
					t.Errorf("流派 %q 的 Different=%t，期望整组为 %t", check.Value, check.Different, tc.different)
				}
			}
			var values []string
			for _, write := range correctionWrites(item, checks) {
				if write.display != "genre" || len(write.sources) != 1 || write.sources[0].Quote != write.value {
					t.Errorf("每条流派修正应保留自己的引文：%+v", write)
				}
				values = append(values, write.value)
			}
			var want []string
			if tc.different {
				want = tc.values
			}
			if !slices.Equal(values, want) {
				t.Errorf("写入流派 %q，期望 %q", values, want)
			}
		})
	}
}

func TestCorrectionWritesKeepArtistSplitForSameNames(t *testing.T) {
	scanned := []string{"青空", "白云"}
	const raw = "白云 feat. 青空"
	item := FillItem{Releases: []FillRelease{{
		ID: "release", Scan: map[string]string{"album_artist": "青空 & 白云"}, Artists: scanned,
		Files: []FillFile{{ID: "file", TrackID: "track", Artists: scanned,
			Scan: map[string]string{"artist": "青空 & 白云"},
			Tags: map[string][]string{"ARTIST": {raw}, "ALBUMARTIST": {raw}},
		}},
	}}}
	for _, tc := range []struct{ field, target, tag, splitTarget, role string }{
		{"album_artist", "release", "ALBUMARTIST", "release", "album_artist"},
		{"artist", "file", "ARTIST", "track", "track_artist"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			parts := []string{"白云", "青空"}
			var fields []FillField
			for _, value := range parts {
				fields = append(fields, FillField{Target: tc.target, Field: tc.field, Value: value,
					Source: FillCitation{File: "file", Tag: tc.tag, Quote: value}})
			}
			checks := CheckFillFields(item, fields)
			assertFillReasons(t, checks, []string{"", ""})
			for _, check := range checks {
				if check.Different {
					t.Errorf("改动顺序和连接词后姓名集合仍一致：%+v", check)
				}
			}
			writes := correctionWrites(item, checks)
			if len(writes) != 1 || writes[0].split == nil {
				t.Fatalf("同一组姓名仍应写入署名拆分：%+v", writes)
			}
			write := writes[0]
			split := write.split
			if write.display != tc.field || write.value != raw || split.Target != tc.splitTarget || split.Role != tc.role ||
				!slices.Equal(split.Parts, parts) || !slices.Equal(split.Joins, []string{" feat. "}) {
				t.Errorf("署名应保留原文顺序和连接词，得到 %+v，拆分 %+v", write, split)
			}
		})
	}
}

func TestCorrectionWritesKeepRoleAndAlias(t *testing.T) {
	const roleQuote = "青空 & 白云"
	item := FillItem{Directories: []string{"合成专辑"}, Releases: []FillRelease{{
		ID: "release", Scan: map[string]string{"album": "合成专辑"},
		Files: []FillFile{{
			ID: "file", TrackID: "track", Path: "合成专辑/01.flac",
			Tags: map[string][]string{"ARTIST": {"青空 (天空)"}, "ALBUM": {"合成专辑"}},
			RoleCredits: []metadata.ArtistTagEvidence{{
				Role: "composer", TagKey: "COMPOSER", RawValue: roleQuote,
			}},
		}},
	}}}
	occurrence := 0
	checks := CheckFillAnswers(item, []FillCheck{
		{FillField: FillField{Target: "file", Field: "composer",
			Source: FillCitation{File: "file", Tag: "COMPOSER", Quote: roleQuote, Occurrence: &occurrence}},
			Parts: []string{"青空", "白云"}, Joins: []string{" & "}},
		{FillField: FillField{Target: "release", Field: "alias", Value: "天空",
			Source: FillCitation{File: "file", Tag: "ARTIST", Quote: "青空 (天空)"}}},
		{FillField: FillField{Target: "合成专辑", Field: "group", Value: "合成专辑",
			Source: FillCitation{File: "file", Tag: "ALBUM", Quote: "合成专辑"}}},
	})
	assertFillReasons(t, checks, []string{"", "", "invalid_target_or_field"})
	if checks[2].Unverified {
		t.Fatalf("旧归组名进入待核实字段：%+v", checks[2])
	}
	writes := correctionWrites(item, checks)
	if len(writes) != 2 {
		t.Fatalf("期望写入角色署名及别名，收到 %+v", writes)
	}
	for i, write := range writes {
		if write.field != checks[i].Field || write.value != checks[i].Value {
			t.Errorf("修正为 %s=%q，期望 %s=%q", write.field, write.value, checks[i].Field, checks[i].Value)
		}
	}
	split := writes[0].split
	if split == nil || split.Target != "track" || split.Role != "composer" || split.Ref != "track/COMPOSER/0" ||
		!slices.Equal(split.Parts, []string{"青空", "白云"}) || !slices.Equal(split.Joins, []string{" & "}) {
		t.Errorf("作曲署名应保留拆分及原始标签定位，得到 %+v", split)
	}
}
