package curation

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func TestBoundedIndex(t *testing.T) {
	for _, tc := range []struct {
		name, s, substr string
		want            int
	}{
		{"地区只在词内", "music", "us", -1},
		{"版本只在词内", "alive", "live", -1},
		{"厂牌只在词内", "remix", "emi", -1},
		{"年份嵌在目录号里", "vicl-61999", "1999", -1},
		{"空子串", "music", "", -1},
		{"完整目录号带连字符", "catalog vicl-61999 jp", "vicl-61999", 8},
		{"完整目录号带空格", "catalog vicl 61999", "vicl 61999", 8},
		{"目录号的连字符是边界", "vicl-61999", "vicl", 0},
		{"值在开头", "us edition", "us", 0},
		{"值在结尾", "made in us", "us", 8},
		{"值即全文", "us", "us", 0},
		{"括号与标点是边界", "[1999] (us)", "1999", 1},
		{"首次词内、再次完整", "remix emi", "emi", 6},
		{"数字紧邻字母", "cd2", "cd", -1},
		{"中文值嵌在中文里", "中国流行摇滚乐", "流行摇滚", len("中国")},
		{"日文值紧邻假名", "東京事変ライブ初回盤", "初回盤", len("東京事変ライブ")},
		{"拉丁值紧邻汉字", "日本盤us", "us", len("日本盤")},
		{"汉字值紧邻拉丁字母", "us盤", "盤", len("us")},
		{"韩文不要求边界", "방탄소년단", "소년", len("방탄")},
		{"西里尔字母相邻", "кинотеатр", "кино", -1},
		{"西里尔整词", "группа кино", "кино", len("группа ")},
		{"拉丁值紧邻西里尔字母", "usа", "us", -1},
		{"拉丁字母不可当作汉字边界", "musicus", "us", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := BoundedIndex(tc.s, tc.substr); got != tc.want {
				t.Errorf("BoundedIndex(%q, %q) = %d，期望 %d", tc.s, tc.substr, got, tc.want)
			}
			if got := ContainsBounded(tc.s, tc.substr); got != (tc.want >= 0) {
				t.Errorf("ContainsBounded(%q, %q) = %t，期望 %t", tc.s, tc.substr, got, tc.want >= 0)
			}
		})
	}
}

// 九个片段字段的引文核对与真实标签核对都按词边界判断。
func TestCheckFillFieldsSubstringBoundary(t *testing.T) {
	quotes := []string{
		"Music", "Alive", "Remix", "VICL-61999", "[1999] US 盤", "Live at Budokan", "EMI Music Japan",
		"VICL 61999", "中国流行摇滚", "東京事変ライブ初回盤", "日本盤US",
	}
	item := FillItem{Releases: []FillRelease{{
		ID:    "release",
		Files: []FillFile{{ID: "track", Path: "曲库/专辑/01 曲.flac", Tags: map[string][]string{"COMMENT": quotes}}},
	}}}
	for _, tc := range []struct {
		name, field, value, quote, reason string
	}{
		{"地区不能由词内子串通过", "region", "US", "Music", "value_not_in_quote"},
		{"版本不能由词内子串通过", "edition", "Live", "Alive", "value_not_in_quote"},
		{"厂牌不能由词内子串通过", "label", "EMI", "Remix", "value_not_in_quote"},
		{"年份不能取自目录号", "year", "1999", "VICL-61999", "value_not_in_quote"},
		{"方括号里的年份", "year", "1999", "[1999] US 盤", ""},
		{"空格分隔的地区", "region", "US", "[1999] US 盤", ""},
		{"开头的版本", "edition", "Live", "Live at Budokan", ""},
		{"开头的厂牌", "label", "EMI", "EMI Music Japan", ""},
		{"带连字符的完整目录号", "catalog_number", "VICL-61999", "VICL-61999", ""},
		{"带空格的完整目录号", "catalog_number", "VICL 61999", "VICL 61999", ""},
		{"中文流派", "genre", "流行摇滚", "中国流行摇滚", ""},
		{"日文版本紧邻假名", "edition", "初回盤", "東京事変ライブ初回盤", ""},
		{"结尾的地区紧邻汉字", "region", "US", "日本盤US", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckFillFields(item, []FillField{{Target: "release", Field: tc.field, Value: tc.value,
				Source: FillCitation{File: "track", Tag: "COMMENT", Quote: tc.quote}}})
			assertFillReasons(t, got, []string{tc.reason})
		})
	}
	t.Run("真实标签只在词内含有建议值", func(t *testing.T) {
		withReal := FillItem{Releases: []FillRelease{{ID: "release", Files: []FillFile{{
			ID: "track", Path: "曲库/专辑/01 曲.flac",
			Tags: map[string][]string{"COMMENT": {"US"}}, Real: map[string][]string{"country": {"Music"}},
		}}}}}
		got := CheckFillFields(withReal, []FillField{{Target: "release", Field: "region", Value: "US",
			Source: FillCitation{File: "track", Tag: "COMMENT", Quote: "US"}}})
		assertFillReasons(t, got, []string{"real_tag_replacement"})
	})
	if metadata.GenreKey("VICL-61999") != "vicl-61999" {
		t.Fatalf("规范化键须保留目录号连字符作为分隔，实际 %q", metadata.GenreKey("VICL-61999"))
	}
}

func TestValidLocalTextWordBoundary(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	fragments := []string{"Moon.Lit_Sky-Walk", "Alive in Tokyo"}
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"Sky Walk", true},
		{"Moon", true},
		{"Tokyo", true},
		{"Wal", false},
		{"Live", false},
		{"Lit Sky Wal", false},
	} {
		if got := validLocalText(tc.value, fragments); got != tc.want {
			t.Errorf("validLocalText(%q) = %t，期望 %t", tc.value, got, tc.want)
		}
	}
}

func TestQuotedNameKeyWordBoundary(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		quote, name string
		want        bool
	}{
		{"Daft Punk's new album was released in 2013.", "Daft Punk", true},
		{"The band AC/DC toured Europe.", "AC/DC", true},
		{"Airbag played the show.", "Air", false},
		{"Remixed by Emika.", "Emi", false},
	} {
		if got := ContainsBounded(quotedNameKey(tc.quote), quotedNameKey(tc.name)); got != tc.want {
			t.Errorf("网页引文 %q 中找 %q 得到 %t，期望 %t", tc.quote, tc.name, got, tc.want)
		}
	}
}
