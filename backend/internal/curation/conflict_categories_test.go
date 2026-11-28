package curation

import (
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/operations"
)

func TestConflictCodeMapping(t *testing.T) {
	wantByCategory := map[string][]string{
		"structure":  {"track_count", "media_count_mismatch", "position_conflict", "inferred_positions", "flattened_discs", "disc_fuzzy", "disc_spread"},
		"duration":   {"duration_mismatch", "duration_soft", "duration_outlier", "duration_missing"},
		"text":       {"title_mismatch", "artist_mismatch", "title_artist_mismatch", "tag_text_mismatch"},
		"identifier": {"barcode_mismatch", "catalog_mismatch", "media_format_mismatch", "pseudo_release", "isrc_mismatch", "isrc_spread", "acoustid_mismatch", "acoustid_sparse", "acoustid_spread", "release_tag_mismatch", "mixed_release_tags", "group_tag_mismatch", "artist_tag_mismatch", "disc_tag_mismatch", "recording_tag_mismatch", "track_tag_mismatch"},
		"grouping":   {"different_release_groups", "ambiguous_editions", "ambiguous", "too_many", "list_truncated"},
	}
	want := map[string]string{}
	for category, codes := range wantByCategory {
		for _, code := range codes {
			want[code] = category
		}
	}

	codes, categories := conflictCodeMapping()
	if len(codes) != len(categories) {
		t.Fatalf("冲突代码与类别长度不同：%d、%d", len(codes), len(categories))
	}
	got := map[string]string{}
	for i, code := range codes {
		if previous, exists := got[code]; exists {
			t.Fatalf("冲突代码 %q 重复登记为 %q、%q", code, previous, categories[i])
		}
		got[code] = categories[i]
	}
	if !maps.Equal(got, want) {
		t.Fatalf("冲突代码映射为 %v，期望 %v", got, want)
	}
	// 未登记的代码由列表查询归入 other，实际响应由集成用例验证。
	for _, code := range []string{"request_limit", "insufficient_evidence", "insufficient_corroboration", "existing_link", "suppressed", "new_conflict_code"} {
		if category, exists := got[code]; exists {
			t.Errorf("冲突代码 %q 应归入 other，映射表登记为 %q", code, category)
		}
	}
}

func TestCurationListRejectsInvalidFilters(t *testing.T) {
	writer := &Writer{}
	for _, tc := range []struct {
		name   string
		list   func(...string) (json.RawMessage, error)
		values []string
	}{
		{"未知类别", func(values ...string) (json.RawMessage, error) {
			return writer.MatchConflicts(t.Context(), 1, 20, values...)
		}, []string{"unknown"}},
		{"空类别", func(values ...string) (json.RawMessage, error) {
			return writer.MatchConflicts(t.Context(), 1, 20, values...)
		}, []string{""}},
		{"重复类别", func(values ...string) (json.RawMessage, error) {
			return writer.MatchConflicts(t.Context(), 1, 20, values...)
		}, []string{"text", "duration"}},
		{"未知状态", func(values ...string) (json.RawMessage, error) {
			return writer.Corrections(t.Context(), 1, 20, values...)
		}, []string{"unknown"}},
		{"空状态", func(values ...string) (json.RawMessage, error) {
			return writer.Corrections(t.Context(), 1, 20, values...)
		}, []string{""}},
		{"重复状态", func(values ...string) (json.RawMessage, error) {
			return writer.Corrections(t.Context(), 1, 20, values...)
		}, []string{"active", "inactive"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := tc.list(tc.values...)
			status, code, _ := operations.Problem(err)
			if body != nil || status != http.StatusBadRequest || code != "invalid_input" {
				t.Fatalf("列表参数 %q 返回 %d %s，响应 %s，期望 400 invalid_input", tc.values, status, code, body)
			}
		})
	}
}
