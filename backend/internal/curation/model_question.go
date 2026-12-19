package curation

import (
	"encoding/json"
	"strings"
)

type modelMessageItem struct {
	ID              string            `json:"item_id"`
	Kind            string            `json:"kind"`
	Route           string            `json:"route"`
	ReleaseID       string            `json:"release_id,omitempty"`
	ArtistID        string            `json:"artist_id,omitempty"`
	Evidence        json.RawMessage   `json:"evidence"`
	Candidates      json.RawMessage   `json:"candidates,omitempty"`
	Conflicts       json.RawMessage   `json:"conflicts,omitempty"`
	CanonicalTitle  string            `json:"canonical_title,omitempty"`
	CanonicalArtist string            `json:"canonical_artist,omitempty"`
	Requirements    string            `json:"write_requirements"`
	Local           map[string]any    `json:"local,omitempty"`
	Verification    *VerificationPlan `json:"verification,omitempty"`
}

// ModelMessageRow 用同一份题面估算上下文、保存领取快照并发送模型请求。
func (p PendingItem) ModelMessageRow(route string) (json.RawMessage, error) {
	if p.IsDescription() {
		var input map[string]json.RawMessage
		if err := json.Unmarshal(p.Evidence, &input); err != nil {
			return nil, err
		}
		row := map[string]any{"item_id": p.ID}
		fields := []string{"title", "artist", "artists", "year", "album_type", "local_tracks", "labels", "release_group_mbid", "known_links"}
		if p.Kind == "artist_description" {
			fields = []string{"name", "aliases", "albums", "known_links"}
		} else {
			row["local_track_count"] = input["track_count"]
		}
		for _, field := range fields {
			row[field] = input[field]
		}
		row["lang"] = input["lang"]
		if existing := input["existing"]; len(existing) > 0 && string(existing) != "null" {
			row["existing_description"] = existing
		}
		if len(p.PreparedReferenceLinks) > 0 {
			row["reference_links"] = p.PreparedReferenceLinks
		}
		return json.Marshal(row)
	}
	if p.Kind == "local_cleanup" {
		var source map[string]json.RawMessage
		if err := json.Unmarshal(p.Evidence, &source); err != nil {
			return nil, err
		}
		evidence := map[string]json.RawMessage{}
		for _, key := range []string{"directory_key", "release_ids", "directories", "releases", "grouping_requested"} {
			if v, ok := source[key]; ok {
				evidence[key] = v
			}
		}
		raw, err := json.Marshal(evidence)
		if err != nil {
			return nil, err
		}
		return json.Marshal(modelMessageItem{ID: p.ID, Kind: p.Kind, Route: route, ReleaseID: p.TargetID, Evidence: raw, Requirements: writeRequirements(p)})
	}
	if p.Kind == "rejudge" {
		var shadow rejudgeEvidence
		if err := json.Unmarshal(p.Evidence, &shadow); err != nil {
			return nil, err
		}
		return json.Marshal(modelMessageItem{ID: p.ID, Kind: p.Kind, Route: route, ReleaseID: p.TargetID, Evidence: shadow.Snapshot, Requirements: writeRequirements(p)})
	}
	if p.Kind == "release_merge" || strings.HasPrefix(p.Kind, "verify_") {
		var evidence map[string]json.RawMessage
		if err := json.Unmarshal(p.Evidence, &evidence); err != nil {
			return nil, err
		}
		for _, key := range []string{"decision_snapshot", "redo", "rejudge", "decision_reason"} {
			delete(evidence, key)
		}
		raw, err := json.Marshal(evidence)
		if err != nil {
			return nil, err
		}
		p.Evidence = raw
	}
	return json.Marshal(modelMessageItem{
		ID: p.ID, Kind: p.Kind, Route: route, ReleaseID: p.TargetID, ArtistID: p.ArtistID,
		Evidence: p.Evidence, Candidates: p.Candidates, Conflicts: p.Conflicts,
		CanonicalTitle: p.CanonicalTitle, CanonicalArtist: p.CanonicalArtist,
		Requirements: writeRequirements(p), Local: p.PreparedLocal, Verification: p.PreparedVerification,
	})
}
func writeRequirements(p PendingItem) string {
	switch p.Kind {
	case "artist_identity":
		return "核实本地署名，搜索网页并提交 MusicBrainz 艺人编号、依据和本项实际查到的引用。程序核对发行结构。"
	case "release_match", "recording_match":
		return "从本项候选选择，或提出名字、艺人、编号、版本、类型线索；编号必须来自本地原文。"
	case "rejudge":
		return "按原问题的类型和证据重新判断；证据不足选 undetermined。"
	case "verify_name":
		return "判断是否错字，保留译名、罗马字、版本后缀和风格差异。"
	case "local_cleanup":
		return "根据本项完整目录，提交文件归组与碟曲顺序。"
	case "release_merge":
		return "发行并入须有生效的版本或录音对应与完整结构证据。"
	default:
		return "按本地署名及对应的外部艺人身份资料判断。"
	}
}
