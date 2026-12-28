package metadata

import (
	"strings"
	"testing"
)

func TestCanonicalArtistNamesPreservesWholeMultiValueDisplay(t *testing.T) {
	left, right := strings.Repeat("a", 4096), strings.Repeat("b", 4096)
	if got := CanonicalArtistNames(left + " / " + right); len(got) != 2 || got[0] != left || got[1] != right {
		t.Fatal("有界多值展示被整串截断")
	}
}
