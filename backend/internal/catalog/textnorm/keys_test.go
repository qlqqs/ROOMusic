package textnorm

import (
	"slices"
	"testing"
)

func TestDescriptionWords(t *testing.T) {
	if err := LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{"Vol. 24", []string{"vol", "24"}},
		{"No.5", []string{"no", "5"}},
		{"Pathétique", []string{"pathetique"}},
		{"A & B", []string{"a", "and", "b"}},
	} {
		if got := DescriptionWords(tc.input); !slices.Equal(got, tc.want) {
			t.Errorf("DescriptionWords(%q) = %q，期望 %q", tc.input, got, tc.want)
		}
	}
}

func TestMatchTextDescriptionKeysUnchanged(t *testing.T) {
	if err := LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{"東京事変", "东京事変"}, {"東京事變", "东京事变"},
		{"Vol 24", "vol 24"}, {"Vol. 24", "vol.24"},
		{"A & B", "a&b"}, {"A and B", "a and b"},
	} {
		if got := MatchText(tc.input); got != tc.want {
			t.Errorf("MatchText(%q) = %q，期望 %q", tc.input, got, tc.want)
		}
	}
}

func TestMergeKeyGroupingContract(t *testing.T) {
	for _, input := range []string{"Beyoncé — Live", "BEYONCE\u00a0LIVE", "Beyonce\u0301\t.Li-ve"} {
		if got := MergeKey(input); got != "beyoncelive" {
			t.Errorf("MergeKey(%q) = %q，期望 beyoncelive", input, got)
		}
	}
	for _, pair := range [][2]string{
		{"繁體", "繁体"}, {"かな", "カナ"}, {"The Who", "Who The"}, {"Album (Deluxe)", "Album"},
	} {
		if a, b := MergeKey(pair[0]), MergeKey(pair[1]); a == b {
			t.Errorf("不同原名 %q 和 %q 得到相同键 %q", pair[0], pair[1], a)
		}
	}
	if got := MergeKey(" —\t . "); got != "" {
		t.Errorf("无文字的合并键 = %q", got)
	}
}
