package curation

import (
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func TestDescriptionPageMatches(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, page string
		names      []string
		artists    []string
		want       bool
	}{
		{name: "日文新旧字形", page: "東京事變發表新作", names: []string{"東京事変"}, want: true},
		{name: "标题标点", page: "乐队发行了 Vol. 24", names: []string{"Vol 24", "乐队"}, want: true},
		{name: "英文连接符", page: "A and B 演奏《夜航》", names: []string{"夜航", "A & B"}, want: true},
		{name: "分别出现的合作艺人", page: "《夜航》由甲录制，乙参与制作", names: []string{"夜航", "甲×乙"}, artists: []string{"甲", "乙"}, want: true},
		{name: "完整署名", page: "《夜航》由甲×乙录制", names: []string{"夜航", "甲×乙"}, want: true},
		{name: "只有译名", page: "Night Voyage 由甲录制，乙参与制作", names: []string{"夜航", "甲×乙"}, artists: []string{"甲", "乙"}},
		{name: "缺少一位艺人", page: "《夜航》由甲录制", names: []string{"夜航", "甲×乙"}, artists: []string{"甲", "乙"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DescriptionPageMatches(tc.page, tc.names, tc.artists...); got != tc.want {
				t.Errorf("DescriptionPageMatches(%q, %q, %q) = %t，期望 %t", tc.page, tc.names, tc.artists, got, tc.want)
			}
		})
	}
}

func TestSelectDescriptionLinks(t *testing.T) {
	link := func(kind, path string) map[string]string {
		return map[string]string{"type": kind, "url": "https://reference.invalid/" + path}
	}
	want := []map[string]string{
		link("wikipedia", "wiki"), link("wikidata", "data"), link("official homepage", "official"),
		link("review", "review"), link("allmusic", "allmusic"), link("discogs", "discogs"),
		link("other databases", "database"), link("purchase for download", "download"),
		link("streaming", "stream-1"), link("streaming", "stream-2"), link("streaming", "stream-3"), link("streaming", "stream-4"),
	}
	input := []map[string]string{link("social network", "social"), link("streaming", "wiki")}
	for i := 7; i >= 0; i-- {
		input = append(input, want[i])
	}
	input = append(input, want[0])
	input = append(input, want[8:]...)
	input = append(input, link("streaming", "stream-5"))
	if got := selectDescriptionLinks(input); !reflect.DeepEqual(got, want) {
		t.Errorf("引用筛选结果 %v，期望 %v", got, want)
	}
}
