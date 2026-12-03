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

func fillItemSchema(item fillModelInput) fillSchema {
	str := fillSchema{"type": "string"}
	source := fillObjectSchema(fillSchema{
		"kind": fillEnum("tag", "encoded_tag", "path", "cue_path", "directory_path"),
		"id":   str, "tag": str, "encoding": str, "segment": fillSchema{"type": "integer", "minimum": 0}, "quote": str,
	})
	value := fillObjectSchema(fillSchema{"value": str, "source": source})
	artist := fillObjectSchema(fillSchema{"kind": fillEnum("name", "alias"), "value": str, "source": source})
	names := fillSchema{"type": "array", "items": str}
	role := fillObjectSchema(fillSchema{"parts": names, "joins": names})
	blank := func(s fillSchema) fillSchema {
		return fillSchema{"anyOf": []fillSchema{fillEnum("无"), s}}
	}
	scalar := blank(value)
	genres := blank(fillSchema{"type": "array", "items": value, "minItems": 1})
	artists := blank(fillSchema{"type": "array", "items": artist, "minItems": 1})
	split := blank(role)
	targets := map[string]fillSchema{}
	curation.WalkFillSlots(item.Releases, func(slot curation.FillSlot, index int) {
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
			roles[strconv.Itoa(index)] = split
		case slot.Field == "genre":
			target[slot.Field] = genres
		case slot.Field == "artist" || slot.Field == "album_artist":
			target[slot.Field] = artists
		default:
			target[slot.Field] = scalar
		}
	})
	properties := fillSchema{
		"digest": fillEnum(item.Digest),
		"hints": fillSchema{"type": "array", "items": fillObjectSchema(fillSchema{
			"release_id": str, "origin": fillEnum("local"), "title": str, "artist": str,
		})},
	}
	for id, target := range targets {
		if roles, ok := target["role_credits"].(fillSchema); ok {
			target["role_credits"] = fillObjectSchema(roles)
		}
		properties[id] = fillObjectSchema(target)
	}
	return fillObjectSchema(properties)
}

func fillBatchSchema(items []fillModelInput) fillSchema {
	rows := fillSchema{}
	for _, item := range items {
		rows[item.ID] = fillItemSchema(item)
	}
	return fillObjectSchema(fillSchema{"items": fillObjectSchema(rows)})
}

func fillAnswerSchema(items []fillModelInput) json.RawMessage {
	return fillBatchSchema(items).boundedJSON()
}
