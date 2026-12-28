package metadata

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxArtistTagEvidenceItems 是每条曲目的原始署名证据上限（跨角色合计）。
const MaxArtistTagEvidenceItems = 100

// ArtistTagEvidence 保存解码后、拆分与规范化之前的原始署名；重复项不能去重。
// OccurrenceIndex 是相同角色、标签键与来源内从零开始的出现次序。
type ArtistTagEvidence struct {
	Role            string `json:"role"`
	TagKey          string `json:"tag_key"`
	RawValue        string `json:"raw_value"`
	SourceKind      string `json:"source_kind"`
	OccurrenceIndex int    `json:"occurrence_index"`
}

// AppendArtistTagEvidence 收下一条署名原文，解析器、CUE 以及 CUE 与物理轨合并共用这一条规则，
// 一条异常署名只影响它自己，不让整首歌存不进去：
//   - 原文里的 NUL 按多值分隔，与 ID3 多值标签的读法一致，空值丢弃；
//   - 非法 UTF-8 字节换成替换字符，超过 MaxTextBytes 的在字符边界截断，与曲名、注释的读法一致；
//   - OccurrenceIndex 按已收下的同角色、同标签、同来源项续排，entry 自带的值不用；
//   - 满 MaxArtistTagEvidenceItems 后，其他角色的新项丢弃；新项是曲目艺人或专辑艺人时挤掉最后一条其他角色的项，
//     否则署名很多的古典专辑会丢掉主艺人。
func AppendArtistTagEvidence(values []ArtistTagEvidence, entry ArtistTagEvidence) []ArtistTagEvidence {
	for _, raw := range strings.Split(entry.RawValue, "\x00") {
		if raw == "" {
			continue
		}
		if len(values) >= MaxArtistTagEvidenceItems {
			if !primaryArtistRole(entry.Role) {
				continue
			}
			last := len(values) - 1
			for last >= 0 && primaryArtistRole(values[last].Role) {
				last--
			}
			if last < 0 {
				continue
			}
			// 另建切片：调用方可能还在别处使用挤掉之前的集合。
			values = slices.Concat(values[:last], values[last+1:])
		}
		entry.RawValue = boundedEvidenceText(raw)
		entry.OccurrenceIndex = 0
		for _, previous := range values {
			if previous.Role == entry.Role && previous.TagKey == entry.TagKey && previous.SourceKind == entry.SourceKind {
				entry.OccurrenceIndex++
			}
		}
		values = append(values, entry)
	}
	return values
}

func primaryArtistRole(role string) bool {
	return role == "track_artist" || role == "album_artist"
}

// boundedEvidenceText 与 BoundedText 一样替换非法字节、按字符截断，但保留换行等控制字符：
// 署名原文要按换行拆分多值。
func boundedEvidenceText(raw string) string {
	if len(raw) <= MaxTextBytes && utf8.ValidString(raw) {
		return raw
	}
	var result strings.Builder
	for _, character := range raw {
		if result.Len()+utf8.RuneLen(character) > MaxTextBytes {
			break
		}
		result.WriteRune(character)
	}
	return result.String()
}
