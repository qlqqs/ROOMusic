package metadata

import "testing"

func TestMediaFamily(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"2CD", "cd"},
		{" 3 x Compact Disc ", "cd"},
		{"2×LP", "vinyl"},
		{"2* Hybrid SACD", "sacd"},
		{"SHM-SACD", "sacd"},
		{"ＤＶＤ", "dvd"},
		{"Blu-ray", "bluray"},
		{"WEB-DL", "web"},
		{"webdl", "web"},
		{"download", "web"},
		{"Digital Media", "web"},
		{"水晶盘", ""},
		{"2", ""},
	} {
		if got := MediaFamily(tc.value); got != tc.want {
			t.Errorf("MediaFamily(%q) = %q，期望 %q", tc.value, got, tc.want)
		}
	}
}
