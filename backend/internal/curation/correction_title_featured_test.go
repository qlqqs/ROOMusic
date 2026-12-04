package curation

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func featuredArtistFillItem(full string, raw ...string) FillItem {
	return FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
		ID: "file", TrackID: "track", Path: "合成发行/01.flac",
		Tags:     map[string][]string{"ARTIST": raw},
		Real:     map[string][]string{"artist": raw},
		Artists:  metadata.CanonicalArtistNames(full),
		Scan:     map[string]string{"artist": full},
		ScanTags: metadata.ScanTags{TitleFeaturedArtist: full},
	}}}}}
}

func featuredArtistFillField(value, quote string) FillField {
	return FillField{Target: "file", Field: "artist", Value: value,
		Source: FillCitation{File: "file", Tag: "ARTIST", Quote: quote}}
}

func TestFillArtistTitleFeaturedEchoes(t *testing.T) {
	for _, tc := range []struct {
		name, full  string
		raw         []string
		fields      []FillField
		wantReasons []string
	}{
		{
			name: "original_single_row", full: "North feat. Lumen", raw: []string{"North"},
			fields: []FillField{featuredArtistFillField("North", "North")}, wantReasons: []string{""},
		},
		{
			name: "original_split_rows", full: "North / Harbor feat. Lumen", raw: []string{"North / Harbor"},
			fields:      []FillField{featuredArtistFillField("North", "North"), featuredArtistFillField("Harbor", "Harbor")},
			wantReasons: []string{"", ""},
		},
		{
			name: "original_multi_value_tag", full: "North / Harbor feat. Lumen", raw: []string{"North", "Harbor"},
			fields:      []FillField{featuredArtistFillField("North", "North"), featuredArtistFillField("Harbor", "Harbor")},
			wantReasons: []string{"", ""},
		},
		{
			name: "enriched_single_row", full: "North feat. Lumen", raw: []string{"North"},
			fields:      []FillField{featuredArtistFillField("North feat. Lumen", "North feat. Lumen")},
			wantReasons: []string{"quote_not_found"},
		},
		{
			name: "enriched_split_rows", full: "North feat. Lumen", raw: []string{"North"},
			fields:      []FillField{featuredArtistFillField("North", "North"), featuredArtistFillField("Lumen", "Lumen")},
			wantReasons: []string{"", "quote_not_found"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := featuredArtistFillItem(tc.full, tc.raw...)
			answers := make([]FillCheck, len(tc.fields))
			for i, field := range tc.fields {
				answers[i] = FillCheck{FillField: field}
			}
			trial := CheckFillFields(item, tc.fields)
			checked := CheckFillAnswers(item, answers)
			for _, checks := range [][]FillCheck{trial, checked} {
				assertFillReasons(t, checks, tc.wantReasons)
				for _, check := range checks {
					if check.Different || check.Unverified {
						t.Errorf("照录署名产生了差异或待核实建议：%+v", check)
					}
				}
				if writes := correctionWrites(item, checks); len(writes) != 0 {
					t.Errorf("照录署名产生了写入：%+v", writes)
				}
			}
		})
	}
}

func TestCorrectionWritesAndReverifiesTitleFeaturedArtist(t *testing.T) {
	for _, tc := range []struct {
		name, full, want string
		raw              []string
		fields           []FillField
		parts, joins     []string
	}{
		{
			name: "single_model_row", full: "North(Norte) feat. Lumen", want: "North feat. Lumen",
			raw:    []string{"North(Norte)"},
			fields: []FillField{featuredArtistFillField("North", "North(Norte)")},
		},
		{
			name: "original_ampersand_split_rows", full: "North & Harbor feat. Lumen",
			want: "North & Harbor feat. Lumen", raw: []string{"North & Harbor"},
			fields: []FillField{featuredArtistFillField("North", "North"), featuredArtistFillField("Harbor", "Harbor")},
			parts:  []string{"North", "Harbor", "Lumen"}, joins: []string{" & ", " feat. "},
		},
		{
			name: "explicit_join_and_multiple_guests", full: "North(Norte) & Harbor feat. Lumen / Willow",
			want: "North & Harbor feat. Lumen / Willow", raw: []string{"North(Norte) & Harbor"},
			fields: []FillField{featuredArtistFillField("North", "North(Norte)"), featuredArtistFillField("Harbor", "Harbor")},
			parts:  []string{"North", "Harbor", "Lumen", "Willow"}, joins: []string{" & ", " feat. ", " / "},
		},
		{
			name: "implicit_join_in_multi_value_tag", full: "North(Norte) / Harbor feat. Lumen",
			want: "North / Harbor feat. Lumen", raw: []string{"North(Norte)", "Harbor"},
			fields: []FillField{featuredArtistFillField("North", "North(Norte)"), featuredArtistFillField("Harbor", "Harbor")},
			parts:  []string{"North", "Harbor", "Lumen"}, joins: []string{" / ", " feat. "},
		},
		{
			name: "guest_already_in_model_split", full: "North(Norte) & Harbor feat. Harbor",
			want: "North & Harbor", raw: []string{"North(Norte) & Harbor"},
			fields: []FillField{featuredArtistFillField("North", "North(Norte)"), featuredArtistFillField("Harbor", "Harbor")},
			parts:  []string{"North", "Harbor"}, joins: []string{" & "},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := featuredArtistFillItem(tc.full, tc.raw...)
			checks := CheckFillFields(item, tc.fields)
			assertFillReasons(t, checks, make([]string, len(tc.fields)))
			for _, check := range checks {
				if !check.Different {
					t.Fatalf("实际修正未被识别为差异：%+v", check)
				}
			}
			assertWrite := func(checks []FillCheck) correctionValue {
				t.Helper()
				writes := correctionWrites(item, checks)
				if len(writes) != 1 || writes[0].field != "artist" || writes[0].track != "track" || writes[0].value != tc.want {
					t.Fatalf("写入为 %+v，期望曲目艺人 %q", writes, tc.want)
				}
				if split := writes[0].split; tc.parts == nil {
					if split != nil {
						t.Fatalf("单行修正产生了模型署名拆分：%+v", split)
					}
				} else if split == nil || !slices.Equal(split.Parts, tc.parts) || !slices.Equal(split.Joins, tc.joins) || split.raw() != tc.want {
					t.Fatalf("拆分为 %+v，期望姓名 %q、连接词 %q", split, tc.parts, tc.joins)
				}
				return writes[0]
			}
			write := assertWrite(checks)

			// 模拟出处从数据库读回，按原模型答复重建并核对。
			sources, err := json.Marshal(write.sources)
			if err != nil {
				t.Fatal(err)
			}
			write.sources = nil
			if err := json.Unmarshal(sources, &write.sources); err != nil {
				t.Fatal(err)
			}
			slot := item.Slot(tc.fields[0])
			rebuilt := rebuildCorrectionSlot(slot, []correctionValue{write})
			if len(rebuilt) != len(tc.fields) {
				t.Fatalf("重建了 %d 行，期望 %d 行：%+v", len(rebuilt), len(tc.fields), rebuilt)
			}
			for i, check := range rebuilt {
				if !check.Carried || check.FillField != tc.fields[i] {
					t.Fatalf("重建第 %d 行为 %+v，期望原答复 %+v", i, check, tc.fields[i])
				}
			}
			rechecked := CheckFillAnswers(item, rebuilt)
			assertFillReasons(t, rechecked, make([]string, len(tc.fields)))
			for _, check := range rechecked {
				if check.omitted || check.Unverified {
					t.Errorf("重核后修正失效：%+v", check)
				}
			}
			assertWrite(rechecked)
		})
	}
}
