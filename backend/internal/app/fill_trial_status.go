package app

import (
	"encoding/json"
	"strconv"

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

func (row *fillRow) bindStatus(raw json.RawMessage, fields []curation.FillCheck) {
	var card map[string]json.RawMessage
	_ = json.Unmarshal(raw, &card)
	type targetCard struct{ fields, roles map[string]json.RawMessage }
	targets := map[string]targetCard{}
	for target, entry := range card {
		var t targetCard
		_ = json.Unmarshal(entry, &t.fields)
		_ = json.Unmarshal(t.fields["role_credits"], &t.roles)
		targets[target] = t
	}
	keys := make([]curation.FillSlot, len(fields))
	count := map[curation.FillSlot]int{}
	for i, c := range fields {
		f := c.FillField
		if curation.IsRoleCreditField(f.Field) {
			f.Source = repairField(row.rawFields[i]).Source
		}
		keys[i] = row.Input.Slot(f)
		count[keys[i]]++
	}
	row.slots = map[curation.FillSlot]string{}
	row.issues = map[curation.FillSlot]string{}
	row.issueFields = map[curation.FillSlot][]json.RawMessage{}
	row.walkCells(func(cell fillCell) {
		t := targets[cell.target]
		raw := t.fields[cell.field]
		if cell.roleIndex >= 0 {
			raw = t.roles[strconv.Itoa(cell.roleIndex)]
		}
		var status, reason string
		_ = json.Unmarshal(raw, &status)
		switch {
		case status != "new" && status != "none":
			reason = "missing_status"
		case status == "new" && count[cell.slot] == 0:
			reason = "missing_value"
		case status == "none" && count[cell.slot] > 0:
			reason = "status_conflict"
		}
		if reason != "" {
			row.issues[cell.slot] = reason
			status = "none"
		}
		row.slots[cell.slot] = status
	})
	kept, rawFields := fields[:0], row.rawFields[:0]
	for i, c := range fields {
		if row.issues[keys[i]] == "" {
			key := keys[i]
			if _, exists := row.slots[key]; exists && curation.IsRoleCreditField(key.Field) && c.Source.DecodeError != "" {
				c.Source.Tag, c.Source.Occurrence = key.Tag, &key.Occurrence
			}
			kept = append(kept, c)
			rawFields = append(rawFields, row.rawFields[i])
		} else {
			row.issueFields[keys[i]] = append(row.issueFields[keys[i]], row.rawFields[i])
		}
	}
	row.rawFields = rawFields
	row.Checks = curation.CheckFillAnswers(row.Input.FillItem, kept)
}

func (row *fillRow) appendStatusErrors() {
	row.walkCells(func(cell fillCell) {
		if reason := row.issues[cell.slot]; reason != "" {
			f := curation.FillField{Target: cell.slot.Target, Field: cell.slot.Field}
			if cell.roleIndex >= 0 {
				f.Source.Tag, f.Source.Occurrence = cell.slot.Tag, &cell.slot.Occurrence
			}
			row.Checks = append(row.Checks, curation.FillCheck{FillField: f, Reason: reason, Repaired: row.repairSent})
		}
	})
}
