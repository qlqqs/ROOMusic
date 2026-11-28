package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// ArtistRef 的两个名字字段均为有效主名。作用域拆分后的身份由有效署名关系给出。
type ArtistRef struct {
	ArtistID    string `json:"artist_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

const maxArtistRefs = 100

type artistCredit struct {
	ArtistRef
	PathInferred bool `json:"path_inferred"`
}

type artistProjection []artistCredit

func readArtistProjection(data []byte) (artistProjection, error) {
	// 姓名上限 4096 字节；JSON 转义最坏可放大为六倍，再加固定字段预算。
	if len(data) == 0 || len(data) > maxArtistRefs*(2*4096*6+256) || !utf8.Valid(data) {
		return nil, errors.New("invalid artist refs projection size or encoding")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var projection artistProjection
	if err := decoder.Decode(&projection); err != nil {
		return nil, fmt.Errorf("decode artist refs: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("trailing artist refs projection")
	}
	if projection == nil || len(projection) > maxArtistRefs {
		return nil, errors.New("artist refs projection is null or exceeds bound")
	}
	seen := make(map[[2]string]bool, len(projection))
	for _, item := range projection {
		if !uuid.Valid(item.ArtistID) || !validArtistRefName(item.Name) || !validArtistRefName(item.DisplayName) {
			return nil, errors.New("invalid artist ref identity or name")
		}
		key := [2]string{item.ArtistID, item.Name}
		if seen[key] {
			return nil, errors.New("duplicate artist ref projection")
		}
		seen[key] = true
	}
	return projection, nil
}

func (p artistProjection) displayRefs() []ArtistRef {
	seen := make(map[string]bool, len(p))
	refs := make([]ArtistRef, 0, len(p))
	for _, c := range p {
		if !seen[c.ArtistID] {
			seen[c.ArtistID] = true
			refs = append(refs, ArtistRef{ArtistID: c.ArtistID, Name: c.DisplayName, DisplayName: c.DisplayName})
		}
	}
	return refs
}

func joinArtistRefs(refs []ArtistRef) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Name
	}
	return strings.Join(names, " / ")
}

func decodeArtistRefs(data []byte) ([]ArtistRef, error) {
	p, err := readArtistProjection(data)
	if err != nil {
		return nil, err
	}
	return p.displayRefs(), nil
}

func decodeArtistRefsForDisplay(data []byte, artistText *string) ([]ArtistRef, error) {
	refs, err := decodeArtistRefs(data)
	if err == nil && artistText != nil && len(refs) > 0 {
		*artistText = joinArtistRefs(refs)
	}
	return refs, err
}

func decodeTrackArtistRefs(data []byte, artistText *string) ([]ArtistRef, error) {
	p, err := readArtistProjection(data)
	if err != nil {
		return nil, err
	}
	refs := p.displayRefs()
	if artistText != nil && len(p) > 0 {
		*artistText = p.trackText(*artistText, refs)
	}
	return refs, nil
}

func (p artistProjection) displayText(raw string, tagText *string, refs []ArtistRef) string {
	if len(p) > 0 && tagText != nil && metadata.CanonicalTrackArtist(*tagText) == raw {
		raw = strings.TrimSpace(*tagText)
	}
	return p.trackText(raw, refs)
}

// 连接词的位置以原文为准，先尝试完整长名，避免把组合名里的短名或连接词也替换掉。
func (p artistProjection) trackText(raw string, refs []ArtistRef) string {
	if len(p) == 0 {
		return raw
	}
	if len(p) == 1 && raw == p[0].Name {
		return p[0].DisplayName
	}
	if slices.ContainsFunc(p, func(c artistCredit) bool { return c.PathInferred }) {
		return joinArtistRefs(refs)
	}
	ordered := slices.Clone(p)
	slices.SortStableFunc(ordered, func(a, b artistCredit) int { return len(b.Name) - len(a.Name) })
	type replacement struct {
		start, end int
		name       string
	}
	var matches []replacement
	const (
		connector byte = 1
		claimed   byte = 2
	)
	marks := make([]byte, len(raw))
	for _, join := range metadata.RoleCreditJoins(raw, true) {
		for i := join[0]; i < join[1]; i++ {
			marks[i] = connector
		}
	}
	for _, credit := range ordered {
		found := false
		for offset := 0; offset < len(raw); {
			at := strings.Index(raw[offset:], credit.Name)
			if at < 0 {
				break
			}
			start := offset + at
			end := start + len(credit.Name)
			offset = start + 1
			if marks[start] == connector || bytes.IndexByte(marks[start:end], claimed) >= 0 || !artistWordBoundary(raw, start) || !artistWordBoundary(raw, end) {
				continue
			}
			for i := start; i < end; i++ {
				marks[i] = claimed
			}
			matches = append(matches, replacement{start, end, credit.DisplayName})
			found = true
			offset = end
		}
		if !found {
			return joinArtistRefs(refs)
		}
	}
	slices.SortFunc(matches, func(a, b replacement) int { return a.start - b.start })
	var text strings.Builder
	end := 0
	for _, m := range matches {
		text.WriteString(raw[end:m.start])
		text.WriteString(m.name)
		end = m.end
	}
	text.WriteString(raw[end:])
	return text.String()
}

// 短名与连接词共享字母时，只替换独立的姓名，如 “F feat. B” 中的 F。
func artistWordBoundary(raw string, offset int) bool {
	if offset == 0 || offset == len(raw) {
		return true
	}
	left, _ := utf8.DecodeLastRuneInString(raw[:offset])
	right, _ := utf8.DecodeRuneInString(raw[offset:])
	return !(unicode.IsLetter(left) || unicode.IsDigit(left)) || !(unicode.IsLetter(right) || unicode.IsDigit(right))
}

// 歌词精确匹配沿用字段值，路径推断则沿用该位置去重后的主名。
func (p artistProjection) lyricsArtist(raw string) string {
	var inferred artistProjection
	for _, c := range p {
		if c.PathInferred {
			inferred = append(inferred, c)
		}
	}
	if len(inferred) > 0 {
		return joinArtistRefs(inferred.displayRefs())
	}
	return raw
}

func validArtistRefName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 4096 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}
