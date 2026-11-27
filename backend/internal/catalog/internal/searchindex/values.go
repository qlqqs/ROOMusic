package searchindex

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// 单对象与批量双写共用造值和校验，不在 graph 复制搜索字段语义。
func appendValue(values []value, field, role, raw string, position int) []value {
	if field == "release_artist" || field == "album_artist" || field == "track_artist" {
		for i, name := range metadata.CanonicalArtistNames(raw) {
			values = append(values, value{Field: field, Role: role, Position: i + 1, Original: name})
		}
	} else if strings.TrimSpace(raw) != "" {
		values = append(values, value{Field: field, Role: role, Position: position, Original: raw})
	}
	return values
}
func appendCredit(values []value, role, name string, position int) ([]value, error) {
	switch role {
	case "lyricist", "composer", "arranger", "conductor", "performer", "producer":
	default:
		return nil, errors.New("unsupported search credit role")
	}
	return appendValue(values, "credit", role, name, position), nil
}
func normalizeValues(values []value) (string, error) {
	sortTitle := ""
	for i := range values {
		v := &values[i]
		if !utf8.ValidString(v.Original) || len(v.Original) > 4096 {
			return "", errors.New("search source text exceeds budget or is invalid")
		}
		if v.Field == "catalog_number" || v.Field == "work_catalog" {
			v.Normalized = textnorm.CatalogNumber(v.Original)
			v.PunctuationValues = PunctuationValues{}
			v.Loose, v.LooseGrams = distinctKey(textnorm.Loose(v.Normalized), v.Normalized)
		} else {
			v.Normalized = textnorm.SearchText(v.Original)
			v.PunctuationValues = PunctuationKeys(v.Normalized)
		}
		if len(v.Normalized) > 65536 {
			return "", errors.New("normalized search text exceeds budget")
		}
		if v.Field == "release_title" || v.Field == "track_title" {
			sortTitle = v.Normalized
		}
		v.Grams = ShortGrams(v.Normalized)
	}
	return sortTitle, nil
}

// PunctuationValues 保存普通字段两种去标点键及其对应的短片段。
type PunctuationValues struct {
	Loose        string   `json:"loose"`
	LooseGrams   []string `json:"loose_grams"`
	Compact      string   `json:"compact"`
	CompactGrams []string `json:"compact_grams"`
}

// PunctuationKeys 为目录字段和艺人名生成两种去标点投影，仅保存不同的非空键。
func PunctuationKeys(normalized string) PunctuationValues {
	var keys PunctuationValues
	keys.Loose, keys.LooseGrams = distinctKey(textnorm.SearchLoose(normalized), normalized)
	compact := textnorm.SearchCompact(normalized)
	if compact != keys.Loose {
		keys.Compact, keys.CompactGrams = distinctKey(compact, normalized)
	}
	return keys
}

func distinctKey(key, normalized string) (string, []string) {
	if key == "" || key == normalized {
		return "", nil
	}
	return key, ShortGrams(key)
}
