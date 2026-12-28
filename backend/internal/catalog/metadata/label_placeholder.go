package metadata

import "strings"

// MissingLabelValue 判断目录号或厂牌是不是表示“没有”的占位写法。
// 本地标签和 MusicBrainz 都用这些词代替空值，按真实编号或厂牌查询只会命中大批不相干的发行。
func MissingLabelValue(value string) bool {
	switch strings.ToLower(strings.Join(strings.Fields(value), " ")) {
	case "none", "[none]", "n/a", "[no label]", "no label":
		return true
	}
	return false
}
