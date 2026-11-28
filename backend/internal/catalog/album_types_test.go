package catalog

import (
	"slices"
	"testing"
)

func TestNormalizeReleaseTypes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input []string
		want  []string
		valid bool
	}{
		{
			name:  "规范大小写、去重和排序",
			input: []string{"live", " Album ", "field RECORDING", "compilation", "ALBUM", "LIVE"},
			want:  []string{"Album", "Compilation", "Live", "Field recording"},
			valid: true,
		},
		{name: "只含副类型", input: []string{"demo", "soundtrack"}, want: []string{"Soundtrack", "Demo"}, valid: true},
		{name: "多个主类型", input: []string{"Album", "Single"}, want: []string{"Album"}},
		{name: "表外值", input: []string{"Live Album"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, valid := NormalizeAlbumTypes(tc.input)
			if !slices.Equal(got, tc.want) || valid != tc.valid {
				t.Fatalf("规范化 %q 得到 (%q, %t)，期望 (%q, %t)", tc.input, got, valid, tc.want, tc.valid)
			}
		})
	}
}
