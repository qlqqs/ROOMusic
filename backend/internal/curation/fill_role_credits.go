package curation

import (
	"slices"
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
		fields[i] = a.FillField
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
		if !IsRoleCreditField(a.Field) {
			continue
		}
		c := &checks[i]
		c.Parts, c.Joins = a.Parts, a.Joins
		c.Value = strings.Join(a.Parts, " / ")
		src := c.Source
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
			c.Reason = "invalid_split"
			continue
		}
		c.Accepted, c.Different, c.Reason = true, true, ""
	}
	return acceptFillFormatErrors(checks)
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
