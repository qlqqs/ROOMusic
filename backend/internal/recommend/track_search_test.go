package recommend

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

func TestFilteredTagScoreOrder(t *testing.T) {
	s := New(nil, nil, nil, nil)
	read := func(context.Context, *sql.Tx) ([]string, error) {
		return []string{"d", "c", "b", "a", "excluded", "untagged"}, nil
	}
	scores := map[string][]float64{"b": {0.5, 1}, "a": {0.5, 0}, "c": {0.25, 1}, "d": {1, 0}, "excluded": {1, 1}}
	ids, err := s.filtered(t.Context(), nil, "", read, TrackFilter{Exclude: []string{"excluded"}}, "tag_score", scores)
	if err != nil || !slices.Equal(ids, []string{"d", "a", "b", "c"}) {
		t.Fatalf("标签排序 %v，错误 %v", ids, err)
	}
}
