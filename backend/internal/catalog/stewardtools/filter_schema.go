package stewardtools

import (
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/libraryfilter"
)

func whereProperty(tracks bool) string {
	type schema = map[string]any
	description := "album.title 标题，artist 专辑艺人，year 年份，album.genre 专辑流派（eq 或 contains 匹配任一项），label 厂牌，catalog_number 编号，barcode 条码，types 类型（任一项），media_type 介质，added_at 入库时间（RFC 3339），latest_scan_added 最近一次完成扫描新增，mb_match 匹配层级（release/release_group/none）。source.* 为对应字段的显示层（manual/model/scan/external/program），album_artist 专辑艺人，genre 流派，edition 版本，album_types 类型，source_type 来源类型，artwork 封面，country 地区。显示层、匹配层级和最近扫描新增仅管理员可用。"
	if tracks {
		description += "track.title 曲名，artist 艺人文本，artist_link 链接名（任一项），number 曲序，disc 碟号，duration 时长（秒），isrc 录音编码。track.source 的 track_number 曲序，disc_number 碟号，duration_ms 时长，works 作品，role_credits 署名。"
	}
	properties := schema{
		"field": schema{"type": "string", "enum": libraryfilter.Fields(tracks), "description": description},
		"op":    schema{"type": "string", "enum": libraryfilter.Operators(), "description": "eq/ne 等于/不等于，contains/not_contains 包含/不包含，empty/not_empty 为空/不为空（省略 value），gt/gte/lt/lte 大于/大于等于/小于/小于等于，regex/not_regex 正则匹配/不匹配（最多 200 字符）。"},
		"value": schema{"anyOf": []schema{{"type": "string"}, {"type": "number"}, {"type": "boolean"}}},
	}
	condition := schema{"type": "object", "additionalProperties": false, "required": []string{"field", "op"}, "properties": properties}
	branch := func(names ...string) schema {
		allowed := schema{}
		for _, name := range names {
			allowed[name] = schema{}
		}
		required := names
		if names[0] == "field" {
			required = []string{"field", "op"}
		}
		return schema{"required": required, "additionalProperties": false, "properties": allowed}
	}
	group := func(item schema, allowCondition bool) schema {
		array := schema{"type": "array", "minItems": 1, "maxItems": 8, "items": item}
		options := []schema{branch("all"), branch("any")}
		props := schema{"all": array, "any": array}
		if allowCondition {
			options = append(options, branch("field", "op", "value"))
			for name, property := range properties {
				props[name] = property
			}
		}
		return schema{"type": "object", "additionalProperties": false, "properties": props, "anyOf": options}
	}
	where := group(group(condition, true), false)
	where["description"] = "选 all（全部）或 any（任一），最多两层组，合计最多 8 个条件。"
	raw, err := json.Marshal(where)
	if err != nil {
		panic(err)
	}
	return `"where":` + string(raw)
}

// TrackWhereProperty 与 search_library 的曲目模式共用同一份字段和操作符说明。
func TrackWhereProperty() string { return whereProperty(true) }
