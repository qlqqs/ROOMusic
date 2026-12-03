package curation

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func IsRoleCreditField(field string) bool {
	return metadata.CreditRoleOrder(field) < 6
}

// CheckFillAnswers 同时用于模型回包和写事务内的出处复核。
func CheckFillAnswers(item FillItem, answers []FillCheck) []FillCheck {
	fields := make([]FillField, len(answers))
	for i, a := range answers {
		if a.StatusError() {
			continue
		}
		fields[i] = a.FillField
		if IsRoleCreditField(a.Field) && len(a.Parts) > 0 {
			fields[i].Value = strings.Join(a.Parts, " / ")
		}
	}
	checks := checkFillFields(item, fields)
	files := make(map[string]*FillFile)
	for i := range item.Releases {
		for j := range item.Releases[i].Files {
			f := &item.Releases[i].Files[j]
			files[f.ID] = f
		}
	}
	type sourceKey struct {
		target, role, tag string
		occurrence        int
	}
	seen := make(map[sourceKey]int)
	for i, a := range answers {
		checks[i].Repaired = a.Repaired
		if !IsRoleCreditField(a.Field) {
			continue
		}
		c := &checks[i]
		c.Parts, c.Joins = a.Parts, a.Joins
		if c.omitted {
			continue
		}
		src := c.Source
		if len(c.Parts) == 1 && c.Parts[0] == src.Quote {
			c.Accepted, c.Different, c.Reason, c.omitted = true, false, "", true
			continue
		}
		if src.DecodeError != "" {
			continue
		}
		if !src.Valid() || src.Occurrence == nil || src.Tag == "" || src.Encoding != "" || src.File != c.Target {
			c.Reason = "invalid_source"
			continue
		}
		f := files[src.File]
		if f == nil {
			c.Reason = "unknown_source_file"
			continue
		}
		key := sourceKey{c.Target, c.Field, src.Tag, *src.Occurrence}
		if prev, ok := seen[key]; ok {
			checks[prev].Accepted, checks[prev].Different, checks[prev].Reason = false, false, "duplicate_field"
			c.Reason = "duplicate_field"
			continue
		}
		seen[key] = i
		if !slices.ContainsFunc(f.RoleCredits, func(e metadata.ArtistTagEvidence) bool {
			return e.Role == c.Field && e.TagKey == src.Tag && e.OccurrenceIndex == *src.Occurrence && e.RawValue == src.Quote
		}) {
			c.Reason = "quote_not_found"
			continue
		}
		c.Scan = src.Quote
		if !validRoleSplit(src.Quote, c.Parts, c.Joins) {
			c.Reason = "split_mismatch"
			continue
		}
		c.Accepted, c.Different, c.Reason = true, true, ""
	}
	for i := range checks {
		c := &checks[i]
		a := answers[i]
		if a.StatusError() {
			*c = a
			continue
		}
		c.Carried = a.Carried
		if c.Accepted {
			continue
		}
		if a.Carried {
			if !a.Unverified {
				c.omitted = true
				continue
			}
			*c = a
			continue
		}
		c.Unverified = writableFillValue(*c, item, files)
	}
	return checks
}

// 待核实建议仍须能绑定到真实目标，并能编码成该字段的目录类型。
func writableFillValue(c FillCheck, item FillItem, files map[string]*FillFile) bool {
	if strings.TrimSpace(c.Value) == "" || strings.ContainsRune(c.Value, 0) {
		return false
	}
	if c.Field == "year" {
		if _, err := strconv.ParseInt(c.Value, 10, 32); err != nil {
			return false
		}
	}
	if c.Field == "release_date" && !metadata.ValidDate(c.Value) {
		return false
	}
	if IsRoleCreditField(c.Field) {
		return files[c.Target] != nil && len(c.Parts) > 0 && !slices.ContainsFunc(c.Parts, func(s string) bool { return strings.TrimSpace(s) == "" })
	}
	if files[c.Target] != nil {
		return c.Field == "alias" || slices.Contains(fillTrackFields, c.Field)
	}
	return (c.Field == "alias" || slices.Contains(fillAlbumFields, c.Field)) &&
		slices.ContainsFunc(item.Releases, func(r FillRelease) bool { return c.Target == r.ID })
}

func validRoleSplit(raw string, parts, joins []string) bool {
	if len(parts) < 2 || len(parts) > 100 || len(joins) != len(parts)-1 {
		return false
	}
	boundaries := metadata.RoleCreditJoins(raw, true)
	offset := 0
	for i, name := range parts {
		if strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 || !strings.HasPrefix(raw[offset:], name) {
			return false
		}
		offset += len(name)
		if i < len(joins) {
			end := offset + len(joins[i])
			if !strings.HasPrefix(raw[offset:], joins[i]) || !slices.Contains(boundaries, [2]int{offset, end}) {
				return false
			}
			offset = end
		}
	}
	return offset == len(raw)
}
