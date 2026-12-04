package curation

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func TestPatchNameTypo(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, local, external, want string
	}{
		{"first_japanese_title", "沙雪―リムルル―", "紗雪 —リムルル—", "紗雪―リムルル―"},
		{"second_japanese_title", "巌蛇羅―ガンダラ―", "巌陀羅 —ガンダラ—", "巌陀羅―ガンダラ―"},
		{"insert_prefix", "Samurai Spirits Arrange Sound Trax", "侍魂 SAMURAI SPIRITS ARRANGE SOUND TRAX", "侍魂 Samurai Spirits Arrange Sound Trax"},
		{"delete_letter", "Foo A Baz", "Foo Baz", "Foo Baz"},
		{"keep_latin_case_and_punctuation", "Coast—Xetters!", "COAST — LETTERS", "Coast—Letters!"},
		// 沿用本地词间写法会得到 CoastLetters!，规范化后仍缺少空格。
		{"fallback_when_word_boundary_differs", "CoastXetters!", "COAST Letters?", "COAST Letters?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := patchNameTypo(tc.local, tc.external); got != tc.want {
				t.Fatalf("patchNameTypo(%q, %q) = %q，期望 %q", tc.local, tc.external, got, tc.want)
			}
		})
	}
}

func TestFeaturedArtistCandidateKeepsPatchedName(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	const suffix = " feat. Cirra"
	want := VerificationCandidate{
		Before:              "Nörth―Lumem!" + suffix,
		After:               "Nörth―Lumen!" + suffix,
		ExternalValue:       "Nörth-Lumen",
		TitleFeaturedSuffix: suffix,
		Structure:           true,
	}
	v := want
	v.After = "Nörth―Lumen! " + suffix
	if got := v.WithPatchedName(); got != want {
		t.Fatalf("规范化后的候选 = %+v，期望 %+v", got, want)
	}

	unrelated := want
	unrelated.ExternalValue = "South Aster"
	for _, structural := range []bool{true, false} {
		if !want.nearbyName(structural) {
			t.Errorf("nearbyName(%t) 未识别含嘉宾候选的主署名错字", structural)
		}
		if unrelated.nearbyName(structural) {
			t.Errorf("nearbyName(%t) 接受了无关的外部署名 %q", structural, unrelated.ExternalValue)
		}
	}
}
