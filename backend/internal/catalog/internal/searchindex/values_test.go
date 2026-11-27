package searchindex

import (
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func TestSharedSearchValuesPreserveSourcesAndBudgets(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	values := appendValue(nil, "track_artist", "", "Zulu / Alpha / Alpha", 8)
	if len(values) != 2 || values[0].Original != "Zulu" || values[0].Position != 1 || values[1].Original != "Alpha" || values[1].Position != 2 {
		t.Fatalf("多名原文顺序/去重语义改变：%+v", values)
	}
	var err error
	values, err = appendCredit(values, "composer", " 作曲者甲 / 作曲者乙 ", 7)
	if err != nil || values[2].Original != " 作曲者甲 / 作曲者乙 " || values[2].Position != 7 {
		t.Fatalf("credit原文被拆分或修剪：%+v %v", values, err)
	}
	values = appendValue(values, "track_title", "", "繁體 ＡＢＣ", 1)
	values = appendValue(values, "catalog_number", "", "SRCL-1234", 1)
	title, err := normalizeValues(values)
	if err != nil || title != "繁体 abc" || values[4].Normalized != "srcl1234" {
		t.Fatalf("规范化或标题键改变：%q %+v %v", title, values, err)
	}
	for _, raw := range []string{strings.Repeat("x", 4097), string([]byte{0xff})} {
		if _, err := normalizeValues([]value{{Original: raw}}); err == nil {
			t.Fatal("原文预算/UTF-8校验放松")
		}
	}
	if _, err := appendCredit(nil, "unsupported", "姓名", 1); err == nil {
		t.Fatal("放宽了credit角色")
	}
}

func TestNormalizeValuesLoose(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ raw, normalized, loose string }{
		{"周杰伦", "周杰伦", ""},
		{"AC/DC", "ac/dc", "acdc"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			values := []value{{Field: "track_title", Original: tc.raw}}
			title, err := normalizeValues(values)
			if err != nil {
				t.Fatal(err)
			}
			v := values[0]
			if title != tc.normalized || v.Normalized != tc.normalized || v.Loose != tc.loose {
				t.Fatalf("规范键/去标点键不符：title=%q value=%+v", title, v)
			}
			if tc.loose == "" {
				// 写入层将空 Loose 转为 NULL；两个派生列必须一起留空。
				if v.LooseGrams != nil {
					t.Fatalf("NULL 去标点键仍带 grams：%v", v.LooseGrams)
				}
			} else if !reflect.DeepEqual(v.LooseGrams, ShortGrams(tc.loose)) {
				t.Fatalf("去标点 grams 不符：%v", v.LooseGrams)
			}
		})
	}
}

func TestNormalizeValuesPunctuationKeys(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ raw, normalized, loose, compact string }{
		{"Don't Stop", "don't stop", "don t stop", "dont stop"},
		{"Spider-Man", "spider-man", "spider man", "spiderman"},
		{"Guns N' Roses", "guns n' roses", "guns n roses", ""},
		{"Guns N’ Roses", "guns n’ roses", "guns n roses", ""},
		{"Guns Nʼ Roses", "guns nʼ roses", "guns n roses", ""},
		{"Earth, Wind & Fire", "earth, wind & fire", "earth wind fire", ""},
		{"Earth,Wind&Fire", "earth,wind&fire", "earth wind fire", "earthwindfire"},
		{"AC/DC", "ac/dc", "acdc", ""},
		{"S.H.E", "s.h.e", "she", ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			values := []value{{Field: "track_title", Original: tc.raw}}
			if _, err := normalizeValues(values); err != nil {
				t.Fatal(err)
			}
			v := values[0]
			if v.Original != tc.raw || v.Normalized != tc.normalized || v.Loose != tc.loose || v.Compact != tc.compact {
				t.Fatalf("索引键 = (%q, %q, %q)，期望 (%q, %q, %q)，原文 %q", v.Normalized, v.Loose, v.Compact,
					tc.normalized, tc.loose, tc.compact, v.Original)
			}
			if tc.compact == "" {
				if v.CompactGrams != nil {
					t.Errorf("空删除式索引键仍有 grams：%v", v.CompactGrams)
				}
			} else if !reflect.DeepEqual(v.CompactGrams, ShortGrams(tc.compact)) {
				t.Errorf("删除式索引的 grams 不符：%v", v.CompactGrams)
			}
		})
	}
}
