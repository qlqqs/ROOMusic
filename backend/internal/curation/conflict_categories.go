package curation

import (
	"slices"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
)

// 顺序也是列表中类别的展示顺序。未登记的代码统一归入 other。
var conflictCategories = apicontract.ConflictCategories()

var conflictCategoryCodes = map[string][]string{
	"structure":  {"track_count", "media_count_mismatch", "position_conflict", "inferred_positions", "flattened_discs", "disc_fuzzy", "disc_spread"},
	"duration":   {"duration_mismatch", "duration_soft", "duration_outlier", "duration_missing"},
	"text":       {"title_mismatch", "artist_mismatch", "title_artist_mismatch", "tag_text_mismatch"},
	"identifier": {"barcode_mismatch", "catalog_mismatch", "media_format_mismatch", "pseudo_release", "isrc_mismatch", "isrc_spread", "acoustid_mismatch", "acoustid_sparse", "acoustid_spread", "release_tag_mismatch", "mixed_release_tags", "group_tag_mismatch", "artist_tag_mismatch", "disc_tag_mismatch", "recording_tag_mismatch", "track_tag_mismatch"},
	"grouping":   {"different_release_groups", "ambiguous_editions", "ambiguous", "too_many", "list_truncated"},
}

func validConflictCategory(category string) bool {
	return slices.Contains(conflictCategories, category)
}

func conflictCodeMapping() (codes, categories []string) {
	for _, category := range conflictCategories {
		for _, code := range conflictCategoryCodes[category] {
			codes = append(codes, code)
			categories = append(categories, category)
		}
	}
	return codes, categories
}
