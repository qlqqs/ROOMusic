package similar

import (
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"testing"
)

func TestRecommendationMainGenre(t *testing.T) {
	idx := NewIndex()
	var tags sonic.Tags
	tags[5], tags[2], tags[sonic.GenreCount] = 0.7, 0.5, 1
	var v sonic.Embedding
	v[1] = 1
	idx.Add("tagged", "a", "b", "c", &v, &tags)
	idx.Add("pending", "a", "b", "d", &v, nil)
	keys := sonic.TagKeys()
	genres, err := idx.MainGenres(t.Context(), func(int32) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tagged", "pending"} {
		want := ""
		if name == "tagged" {
			want = keys[5]
		}
		at, _ := idx.Find(testID(name))
		if got := genres[at]; got != want {
			t.Errorf("%s 的主流派为 %s，期望 %s", name, got, want)
		}
	}
}
