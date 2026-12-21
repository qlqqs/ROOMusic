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
		{
			name:  "作曲家和专辑标题分开出现",
			page:  "Franz Liszt (1811-1886)\nThe complete music for solo piano, Vol. 24 - Beethoven & Hummel Septets\nLeslie Howard",
			names: []string{"Liszt - The Complete Music for Solo Piano, Vol 24 - Beethoven and Hummel Septets", "Leslie Howard"},
			want:  true,
		},
		{
			name: "协奏曲标题的别称和三位艺人分开出现",
			page: "Beethoven: Piano Concerto No.5/Mozart: Piano Concerto No.20\n" +
				"Notes discuss the nickname Emperor and the performances.\nPianist Mira Vale. Conductor Rowan Hale. Silver Coast Orchestra.",
			names:   []string{"Beethoven Piano Concerto No. 5 'Emperor' & Mozart Piano Concerto No. 20", "Mira Vale / Rowan Hale / Silver Coast Orchestra"},
			artists: []string{"Mira Vale", "Rowan Hale", "Silver Coast Orchestra"},
			want:    true,
		},
		{name: "艺人姓和名顺序不同", page: "《夜航》由 Daye LIN 演奏", names: []string{"夜航", "Lin Daye"}, want: true},
		{
			name:  "专辑标题缺少一个词",
			page:  "Franz Liszt (1811-1886)\nThe complete music for solo piano, Vol. 24 - Beethoven & Septets\nLeslie Howard",
			names: []string{"Liszt - The Complete Music for Solo Piano, Vol 24 - Beethoven and Hummel Septets", "Leslie Howard"},
		},
		{name: "标题中的一个词只作为词内子串出现", page: "Living Stereo SACDs are hybrid discs", names: []string{"Living Stereo SACD Hybrid"}},
		{name: "含汉字的标题分开出现", page: "东京的音乐与事变的记录", names: []string{"东京事变"}},
		{name: "混合名字整段出现", page: "《夜航》由马也Crabbit演奏", names: []string{"夜航", "马也Crabbit"}, want: true},
		{name: "短拉丁名只在词内出现", page: "A fairytale soundtrack recorded in 1998", names: []string{"Air"}},
		{name: "短拉丁名作为整词出现", page: "Air released Moon Safari in 1998", names: []string{"Air"}, want: true},
		{name: "混合名字分开出现", page: "《夜航》提及马也的演出与 Crabbit 的录音", names: []string{"夜航", "马也Crabbit"}},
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
