package app

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

type fillSchema map[string]any

func fillObjectSchema(properties fillSchema) fillSchema {
	return fillSchema{"type": "object", "properties": properties, "required": slices.Sorted(maps.Keys(properties)), "additionalProperties": false}
}

func fillArraySchema(variants []fillSchema) fillSchema {
	if len(variants) == 0 {
		return fillSchema{"type": "array", "maxItems": 0}
	}
	if len(variants) == 1 {
		return fillSchema{"type": "array", "items": variants[0]}
	}
	return fillSchema{"type": "array", "items": fillSchema{"anyOf": variants}}
}

func fillEnum(values ...string) fillSchema {
	return fillSchema{"type": "string", "enum": values}
}

func fillItemSchema(item fillModelInput) fillSchema {
	status := fillSchema{}
	curation.WalkFillSlots(item.Releases, func(slot curation.FillSlot, index int) {
		target, ok := status[slot.Target].(fillSchema)
		if !ok {
			target = fillSchema{}
			status[slot.Target] = target
		}
		if index >= 0 {
			roles, ok := target["role_credits"].(fillSchema)
			if !ok {
				roles = fillSchema{}
				target["role_credits"] = roles
			}
			roles[strconv.Itoa(index)] = fillEnum("new", "none")
		} else {
			target[slot.Field] = fillEnum("new", "none")
		}
	})
	for id, raw := range status {
		target := raw.(fillSchema)
		if roles, ok := target["role_credits"].(fillSchema); ok {
			target["role_credits"] = fillObjectSchema(roles)
		}
		status[id] = fillObjectSchema(target)
	}
	var releases, files, directories []string
	for _, r := range item.Releases {
		releases = append(releases, r.ID)
		for _, f := range r.Files {
			files = append(files, f.ID)
		}
	}
	for _, d := range item.Directories {
		directories = append(directories, d.ID)
	}
	var ordinary, roles []string
	for _, name := range curation.FillFieldNames() {
		if curation.IsRoleCreditField(name) {
			roles = append(roles, name)
		} else {
			ordinary = append(ordinary, name)
		}
	}
	str := fillSchema{"type": "string"}
	index := fillSchema{"type": "integer", "minimum": 0}
	stringsArray := fillArraySchema([]fillSchema{str})
	var sources, fields, hints []fillSchema
	if len(files) != 0 {
		file := fillEnum(files...)
		sources = append(sources,
			fillObjectSchema(fillSchema{"file_id": file, "tag": str, "quote": str}),
			fillObjectSchema(fillSchema{"file_id": file, "tag": str, "encoding": str, "quote": str}),
			fillObjectSchema(fillSchema{"file_id": file, "segment": index, "quote": str}),
			fillObjectSchema(fillSchema{"file_id": file, "cue_segment": index, "quote": str}),
		)
		fields = append(fields, fillObjectSchema(fillSchema{
			"target": file, "field": fillEnum(roles...), "parts": stringsArray, "joins": stringsArray,
			"source": fillObjectSchema(fillSchema{"file_id": file, "tag": str, "occurrence_index": index, "quote": str}),
		}))
	}
	if len(directories) != 0 {
		sources = append(sources, fillObjectSchema(fillSchema{"directory_id": fillEnum(directories...), "segment": index, "quote": str}))
	}
	if len(sources) != 0 {
		fields = append(fields, fillObjectSchema(fillSchema{
			"target": fillEnum(slices.Concat(releases, files)...), "field": fillEnum(ordinary...),
			"value": str, "source": fillSchema{"anyOf": sources},
		}))
	}
	if len(releases) != 0 {
		hints = append(hints, fillObjectSchema(fillSchema{
			"release_id": fillEnum(releases...), "origin": fillEnum("local"), "title": str, "artist": str,
		}))
	}
	return fillObjectSchema(fillSchema{
		"item_id": fillEnum(item.ID), "digest": fillEnum(item.Digest),
		"status": fillObjectSchema(status),
		"fields": fillArraySchema(fields), "hints": fillArraySchema(hints),
	})
}

func fillAnswerSchema(items []fillModelInput) json.RawMessage {
	var variants []fillSchema
	for _, item := range items {
		variants = append(variants, fillItemSchema(item))
	}
	raw, _ := json.Marshal(fillObjectSchema(fillSchema{"items": fillArraySchema(variants)}))
	return raw
}
