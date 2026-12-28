package parser

import (
	"sort"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func artistTagRole(key string) string {
	field := audioTagKeys[tagName(key)].field
	if field == "track_artist" || field == "album_artist" {
		return field
	}
	if assignments := creditTagRoles(key); len(assignments) > 0 {
		return assignments[0].Role
	}
	return ""
}

func captureArtistTag(observation *AudioObservation, key, raw string) {
	captureArtistTagRole(observation, artistTagRole(key), key, raw)
}

func captureArtistTagRole(observation *AudioObservation, role, key, raw string) {
	if role == "" {
		return
	}
	observation.ArtistTagEvidence = metadata.AppendArtistTagEvidence(observation.ArtistTagEvidence,
		metadata.ArtistTagEvidence{Role: role, TagKey: key, RawValue: raw, SourceKind: observation.SourceKind})
	if role == "track_artist" {
		observation.Artist = artistEvidenceDisplay(observation.ArtistTagEvidence, role)
	}
}

// artistEvidenceKey 定位一条署名证据。证据满额时会挤掉中间的项，不能用切片下标定位。
type artistEvidenceKey struct {
	role, tagKey string
	occurrence   int
}

// markLatinEvidence 在收下原文之前标记它按 Latin-1 读出；NUL 拆出的每一项都标记。
func (o *AudioObservation) markLatinEvidence(role, key, raw string) {
	next := 0
	for _, entry := range o.ArtistTagEvidence {
		if entry.Role == role && entry.TagKey == key && entry.SourceKind == o.SourceKind {
			next++
		}
	}
	for _, part := range strings.Split(raw, "\x00") {
		if part == "" {
			continue
		}
		if o.latinArtistTags == nil {
			o.latinArtistTags = map[artistEvidenceKey]bool{}
		}
		o.latinArtistTags[artistEvidenceKey{role, key, next}] = true
		next++
	}
}

func artistEvidenceDisplay(evidence []metadata.ArtistTagEvidence, role string) string {
	names := make(map[string]bool)
	for _, entry := range evidence {
		if entry.Role != role {
			continue
		}
		for _, name := range metadata.CanonicalArtistNames(entry.RawValue) {
			names[name] = true
		}
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	return strings.Join(ordered, " / ")
}
