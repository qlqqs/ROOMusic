package curation

import (
	"reflect"
	"testing"
)

func TestCorrectionSlotRebuild(t *testing.T) {
	source := func(tag, quote string) correctionSource {
		return correctionSource{FillCitation: FillCitation{File: "file", Tag: tag, Quote: quote}}
	}
	value := func(field, name string, sources ...correctionSource) correctionValue {
		return correctionValue{field: field, value: name, sources: sources}
	}
	artist := value("artist", "A & B", source("ARTIST", "A"), source("ARTIST", "B"))
	artist.split = &LocalSplit{Parts: []string{"A", "B"}, Joins: []string{" & "}}
	alias := value("alias", "别名", source("ARTIST", "A（别名）"))
	role := value("composer", "A / B", source("COMPOSER", "A & B"))
	occ := 7
	role.sources[0].Occurrence = &occ
	role.split = artist.split
	truncated := artist
	truncated.sources = truncated.sources[:1]
	for _, tc := range []struct {
		name                  string
		slot                  FillSlot
		values                []correctionValue
		names, fields, quotes []string
	}{
		{"普通", FillSlot{Target: "release", Field: "label"}, []correctionValue{value("label", "厂牌", source("COMMENT", "合成厂牌"))}, []string{"厂牌"}, []string{"label"}, []string{"合成厂牌"}},
		{"流派", FillSlot{Target: "release", Field: "genre"}, []correctionValue{value("genre", "Jazz", source("GENRE", "Jazz")), value("genre", "Soul", source("COMMENT", "Soul"))}, []string{"Jazz", "Soul"}, []string{"genre", "genre"}, []string{"Jazz", "Soul"}},
		{"艺人与别名", FillSlot{Target: "file", Field: "artist"}, []correctionValue{artist, alias}, []string{"A", "B", "别名"}, []string{"artist", "artist", "alias"}, []string{"A", "B", "A（别名）"}},
		{"多值艺人", FillSlot{Target: "file", Field: "artist"}, []correctionValue{value("artist", "A / B", source("ARTIST", "A"), source("ARTIST", "B"))}, []string{"A", "B"}, []string{"artist", "artist"}, []string{"A", "B"}},
		{"角色", FillSlot{Target: "file", Field: "composer", Tag: "COMPOSER", Occurrence: occ}, []correctionValue{role}, []string{"A / B"}, []string{"composer"}, []string{"A & B"}},
		{"部分缺出处整格跳过", FillSlot{Target: "file", Field: "artist"}, []correctionValue{alias, truncated}, nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := rebuildCorrectionSlot(tc.slot, tc.values)
			if len(cs) != len(tc.names) {
				t.Fatalf("重建格 %+v", cs)
			}
			for i, c := range cs {
				if c.Target != tc.slot.Target || c.Field != tc.fields[i] || c.Value != tc.names[i] || c.Source.Quote != tc.quotes[i] || !c.Carried || !c.Accepted || (FillItem{}).Slot(c.FillField) != tc.slot {
					t.Fatalf("重建项 %d：%+v", i, c)
				}
				if c.Field == "composer" && (!reflect.DeepEqual(c.Parts, role.split.Parts) || !reflect.DeepEqual(c.Joins, role.split.Joins) || c.Source.Occurrence == nil || *c.Source.Occurrence != occ) {
					t.Fatalf("角色拆分或出处失真：%+v", c)
				}
			}
		})
	}
}

func TestCorrectionSlotCarriedReviewBasis(t *testing.T) {
	item := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{ID: "file", Tags: map[string][]string{"COMMENT": {"当前标签"}}}}}}}
	basis := FillCheck{FillField: FillField{Target: "release", Field: "label", Value: "旧标签", Source: FillCitation{File: "file", Tag: "COMMENT", Quote: "旧标签"}}, Reason: "value_not_in_quote", Unverified: true}
	previous := basis
	previous.Reason = "quote_not_found"
	previous.reviewBasis = &basis
	previous.Carried = true
	cs := CheckFillAnswers(item, []FillCheck{previous})
	writes := correctionWrites(item, cs)
	if len(cs) != 1 || !cs[0].Carried || cs[0].Accepted || !cs[0].Unverified || len(writes) != 1 || !reflect.DeepEqual(writes[0].reviewBasis, []FillCheck{basis}) {
		t.Fatalf("旧待核实项应保留原依据：%+v，写入 %+v", cs, writes)
	}
	previous.Unverified, previous.Accepted, previous.reviewBasis = false, true, nil
	cs = CheckFillAnswers(item, []FillCheck{previous})
	if len(cs) != 1 || !cs[0].omitted || cs[0].Unverified || len(correctionWrites(item, cs)) != 0 {
		t.Fatalf("旧通过项依据失效仍进入结果：%+v", cs)
	}
}
