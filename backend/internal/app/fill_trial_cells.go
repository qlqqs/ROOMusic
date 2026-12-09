package app

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

type fillCell struct {
	slot          curation.FillSlot
	target, field string
	roleIndex     int
}

func (row fillRow) walkCells(visit func(fillCell)) {
	curation.WalkFillSlots(row.modelInput.Releases, func(short curation.FillSlot, index int) {
		slot := short
		slot.Target = row.Input.IDs[short.Target]
		visit(fillCell{slot, short.Target, short.Field, index})
	})
}

func (cell fillCell) label() string {
	if cell.roleIndex >= 0 {
		return cell.target + ".role_credits." + strconv.Itoa(cell.roleIndex)
	}
	return cell.target + "." + cell.field
}

type fillSubmittedField struct {
	fillRepairField
	label string
	raw   json.RawMessage
}

func (row *fillRow) bindCells(item map[string]json.RawMessage, toolReply bool) bool {
	type targetCells struct{ fields, roles map[string]json.RawMessage }
	targets := map[string]targetCells{}
	files := map[string]curation.FillFile{}
	for _, release := range row.modelInput.Releases {
		for _, file := range release.Files {
			files[file.ID] = file
		}
	}
	for id, raw := range item {
		if id == "digest" || id == "hints" {
			continue
		}
		if !strings.HasPrefix(id, "r") && !strings.HasPrefix(id, "f") || row.Input.IDs[id] == "" {
			return false
		}
		fields, ok := fillObject(raw)
		if !ok {
			return false
		}
		var roles map[string]json.RawMessage
		if raw, ok := fields["role_credits"]; ok {
			if len(files[id].RoleCredits) == 0 {
				return false
			}
			roles, ok = fillObject(raw)
			if !ok {
				return false
			}
			delete(fields, "role_credits")
		}
		targets[id] = targetCells{fields, roles}
	}
	row.slots = map[curation.FillSlot]string{}
	var checks []curation.FillCheck
	row.walkCells(func(cell fillCell) {
		if row.selectedCells != nil && !row.selectedCells[cell.label()] {
			return
		}
		target := targets[cell.target]
		raw := target.fields[cell.field]
		var quote string
		if cell.roleIndex >= 0 {
			index := strconv.Itoa(cell.roleIndex)
			raw = target.roles[index]
			delete(target.roles, index)
			quote = files[cell.target].RoleCredits[cell.roleIndex].RawValue
		} else {
			delete(target.fields, cell.field)
		}
		row.slots[cell.slot] = "none"
		if raw == nil {
			row.MissingCells++
			return
		}
		var blank string
		if json.Unmarshal(raw, &blank) == nil && blank == "无" {
			return
		}
		row.slots[cell.slot] = "new"
		entries := []json.RawMessage{raw}
		artist := cell.field == "artist" || cell.field == "album_artist"
		if artist || cell.field == "genre" {
			var list []json.RawMessage
			if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
				entries = list
			} else {
				// 非数组和空数组都要进入修复，保留原格以便反馈。
				row.addCellCheck(cell, raw, curation.FillCheck{FillField: curation.FillField{Field: cell.field, Source: curation.FillCitation{DecodeError: "invalid_target_or_field"}}}, &checks)
				return
			}
		}
		for _, entry := range entries {
			row.addCellCheck(cell, entry, readFillCell(cell, entry, artist, quote), &checks)
		}
	})
	for _, t := range targets {
		if len(t.fields)+len(t.roles) != 0 {
			return false
		}
	}
	if toolReply && row.MissingCells != 0 {
		return false
	}
	row.Checks = curation.CheckFillAnswers(row.Input.FillItem, checks)
	return true
}

func (row *fillRow) addCellCheck(cell fillCell, raw json.RawMessage, check curation.FillCheck, checks *[]curation.FillCheck) {
	check.Target = cell.target
	row.submitted = append(row.submitted, fillSubmittedField{fillRepairField{check.Target, check.Field, check.Value, check.Source}, cell.label(), raw})
	check.FillField = row.Input.restore(check.FillField)
	*checks = append(*checks, check)
}

func readFillCell(cell fillCell, raw json.RawMessage, artist bool, quote string) curation.FillCheck {
	f := curation.FillCheck{FillField: curation.FillField{Field: cell.field}}
	if cell.roleIndex >= 0 {
		f.Source = curation.FillCitation{File: cell.target, Tag: cell.slot.Tag, Occurrence: &cell.slot.Occurrence, Quote: quote}
		m, ok := fillObject(raw, "parts", "joins")
		hasNUL := func(s string) bool { return strings.ContainsRune(s, 0) }
		if !ok || !fillStringArray(m["parts"], &f.Parts) || slices.ContainsFunc(f.Parts, hasNUL) {
			f.Parts = nil
			f.Source.DecodeError = "invalid_split"
		} else if !fillStringArray(m["joins"], &f.Joins) || slices.ContainsFunc(f.Joins, hasNUL) {
			f.Joins = nil
			f.Source.DecodeError = "invalid_split"
		}
		return f
	}
	m, ok := fillObject(raw)
	f.Source = readFillSource(m["source"])
	valid := fillString(m["value"], &f.Value)
	expected := 2
	if artist {
		expected++
		var kind string
		if !fillString(m["kind"], &kind) || (kind != "name" && kind != "alias") {
			valid = false
		} else if kind == "alias" {
			f.Field = "alias"
		}
	}
	if !ok || !valid || len(m) > expected {
		f.Source = curation.FillCitation{Quote: f.Source.Quote, DecodeError: "invalid_target_or_field"}
	}
	return f
}

func fillString(raw json.RawMessage, out *string) bool {
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil || strings.ContainsRune(*s, 0) {
		return false
	}
	*out = *s
	return true
}

func readFillSource(raw json.RawMessage) curation.FillCitation {
	m, ok := fillObject(raw)
	var kind, id, tag, encoding, quote string
	var segment *int
	validQuote := fillString(m["quote"], &quote)
	invalid := curation.FillCitation{Quote: quote, DecodeError: "invalid_source"}
	if !ok || len(m) != 6 || !validQuote || strings.TrimSpace(quote) == "" || !fillString(m["kind"], &kind) || !fillString(m["id"], &id) || id == "" ||
		!fillString(m["tag"], &tag) || !fillString(m["encoding"], &encoding) || json.Unmarshal(m["segment"], &segment) != nil || segment == nil || *segment < 0 {
		return invalid
	}
	s := curation.FillCitation{File: id, Quote: quote}
	switch kind {
	case "tag", "encoded_tag":
		if tag == "" || *segment != 0 || (kind == "encoded_tag") != (encoding != "") {
			return invalid
		}
		s.Tag, s.Encoding = tag, encoding
	case "path", "cue_path", "directory_path":
		if tag != "" || encoding != "" {
			return invalid
		}
		switch kind {
		case "path":
			s.Segment = segment
		case "cue_path":
			s.CueSegment = segment
		case "directory_path":
			s.File, s.Directory, s.Segment = "", id, segment
		}
	default:
		return invalid
	}
	return s
}
