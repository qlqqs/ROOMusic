package app

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

type fillSchema map[string]any

// OpenAI Structured Outputs 严格模式公开上限：整个 Schema 的对象属性数，以及属性名、枚举值与常量的总字符数。
const (
	fillSchemaPropertyLimit  = 5000
	fillSchemaCharacterLimit = 120000
)

type fillSchemaSize struct {
	properties, characters int
}

func (size fillSchemaSize) exceedsLimits() bool {
	return size.properties > fillSchemaPropertyLimit || size.characters > fillSchemaCharacterLimit
}

func (s fillSchema) size() fillSchemaSize {
	var size fillSchemaSize
	var measure func(fillSchema)
	measure = func(node fillSchema) {
		defs, _ := node["$defs"].(fillSchema)
		for name, child := range defs {
			size.characters += utf8.RuneCountInString(name)
			measure(child.(fillSchema))
		}
		properties, _ := node["properties"].(fillSchema)
		size.properties += len(properties)
		for name, child := range properties {
			size.characters += utf8.RuneCountInString(name)
			measure(child.(fillSchema))
		}
		values, _ := node["enum"].([]string)
		for _, value := range values {
			size.characters += utf8.RuneCountInString(value)
		}
		if value, ok := node["const"].(string); ok {
			size.characters += utf8.RuneCountInString(value)
		}
		if element, ok := node["items"].(fillSchema); ok {
			measure(element)
		}
		variants, _ := node["anyOf"].([]fillSchema)
		for _, variant := range variants {
			measure(variant)
		}
	}
	measure(s)
	return size
}

// 超限时返回 nil，调用方在发起模型请求前执行拆批或结束追问。
func (s fillSchema) boundedJSON() json.RawMessage {
	if s.size().exceedsLimits() {
		return nil
	}
	raw, _ := json.Marshal(s)
	return raw
}

func fillObjectSchema(properties fillSchema) fillSchema {
	return fillSchema{"type": "object", "properties": properties, "required": slices.Sorted(maps.Keys(properties)), "additionalProperties": false}
}

func fillEnum(values ...string) fillSchema {
	return fillSchema{"type": "string", "enum": values}
}

func fillRef(name string) fillSchema {
	return fillSchema{"$ref": "#/$defs/" + name}
}

func fillDefinitions() fillSchema {
	str := fillSchema{"type": "string"}
	names := fillSchema{"type": "array", "items": str}
	blank := func(value fillSchema) fillSchema {
		return fillSchema{"anyOf": []fillSchema{fillEnum("无"), value}}
	}
	list := func(entry string) fillSchema {
		return blank(fillSchema{"type": "array", "items": fillRef(entry), "minItems": 1})
	}
	return fillSchema{
		"source": fillObjectSchema(fillSchema{"kind": fillEnum("tag", "encoded_tag", "path", "cue_path", "directory_path"), "id": str, "tag": str, "encoding": str, "segment": fillSchema{"type": "integer"}, "quote": str}),
		"value":  fillObjectSchema(fillSchema{"value": str, "source": fillRef("source")}),
		"name":   fillObjectSchema(fillSchema{"kind": fillEnum("name", "alias"), "value": str, "source": fillRef("source")}),
		"scalar": blank(fillRef("value")),
		"artist": list("name"), "genre": list("value"),
		"split": blank(fillObjectSchema(fillSchema{"parts": names, "joins": names})),
	}
}

// 同一批文件有相同数量的角色格时，连同必填键一起复用整个文件定义。
func fillItemSchema(item fillModelInput, defs fillSchema, selected map[string]bool) fillSchema {
	targets := map[string]fillSchema{}
	curation.WalkFillSlots(item.Releases, func(slot curation.FillSlot, index int) {
		cell := fillCell{target: slot.Target, field: slot.Field, roleIndex: index}
		if selected != nil && !selected[cell.label()] {
			return
		}
		target := targets[slot.Target]
		if target == nil {
			target = fillSchema{}
			targets[slot.Target] = target
		}
		switch {
		case index >= 0:
			roles, ok := target["role_credits"].(fillSchema)
			if !ok {
				roles = fillSchema{}
				target["role_credits"] = roles
			}
			roles[strconv.Itoa(index)] = fillRef("split")
		case slot.Field == "genre":
			target[slot.Field] = fillRef("genre")
		case slot.Field == "artist" || slot.Field == "album_artist":
			target[slot.Field] = fillRef("artist")
		default:
			target[slot.Field] = fillRef("scalar")
		}
	})
	properties := fillSchema{"digest": fillEnum(item.Digest)}
	for id, target := range targets {
		name := "release"
		if _, file := target["isrc"]; file {
			name = "file"
		}
		if roles, ok := target["role_credits"].(fillSchema); ok {
			name += "Roles" + strconv.Itoa(len(roles))
			target["role_credits"] = fillObjectSchema(roles)
		}
		if selected != nil {
			properties[id] = fillObjectSchema(target)
		} else {
			defs[name] = fillObjectSchema(target)
			properties[id] = fillRef(name)
		}
	}
	return fillObjectSchema(properties)
}

func fillBatchSchema(items []fillModelInput) fillSchema {
	defs := fillDefinitions()
	rows := fillSchema{}
	for _, item := range items {
		rows[item.ID] = fillItemSchema(item, defs, nil)
	}
	root := fillObjectSchema(fillSchema{"items": fillObjectSchema(rows)})
	root["$defs"] = defs
	return root
}

func fillAnswerSchema(items []fillModelInput) json.RawMessage {
	return fillBatchSchema(items).boundedJSON()
}
