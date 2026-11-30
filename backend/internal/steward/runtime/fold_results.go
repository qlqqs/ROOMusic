package runtime

import (
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

// 只收起有明确重读入口的大结果；调用参数、原始消息和数据库证据仍可核对。
func foldReadResults(history []Message) ([]Message, int) {
	older := len(history)
	for older > 0 && history[older-1].Role == string(provider.RoleTool) {
		older--
	}
	folded := history
	count := 0
	for i, stored := range history[:older] {
		if stored.Role != string(provider.RoleTool) || len(stored.Content) < 2048 {
			continue
		}
		var content messageContent
		if json.Unmarshal(stored.Content, &content) != nil || content.Source == nil || len(content.Source.ViewedImages) > 0 || len(content.Content) != 1 {
			continue
		}
		block := content.Content[0]
		if block.Type != provider.BlockToolResult || block.ToolResult == nil || block.ToolResult.IsError {
			continue
		}
		brief := briefReadResult(*content.Source, block.ToolResult.Content)
		if brief == "" {
			continue
		}
		block.ToolResult.Content = brief
		encoded, err := json.Marshal(content)
		if err != nil || len(encoded) >= len(stored.Content) {
			continue
		}
		if count == 0 {
			folded = slices.Clone(history)
		}
		folded[i].Content = encoded
		count++
	}
	return folded, count
}

type evidenceRef struct {
	ID              string `json:"id,omitempty"`
	ReleaseID       string `json:"release_id,omitempty"`
	SnapshotID      string `json:"snapshot_id,omitempty"`
	ExternalID      string `json:"external_id,omitempty"`
	Source          string `json:"source,omitempty"`
	MBID            string `json:"mbid,omitempty"`
	Title           string `json:"title,omitempty"`
	TracklistStatus string `json:"tracklist_status,omitempty"`
	Candidates      []struct {
		ExternalID string `json:"external_id"`
	} `json:"candidates,omitempty"`
}

type resultPage struct {
	Page          int    `json:"page"`
	PageSize      int    `json:"page_size"`
	Total         int    `json:"total"`
	TotalRelation string `json:"total_relation,omitempty"`
	HasMore       *bool  `json:"has_more,omitempty"`
}

type readResultBrief struct {
	evidenceRef
	Folded     bool          `json:"folded"`
	Truncated  bool          `json:"original_truncated,omitempty"`
	Reread     string        `json:"reread"`
	Page       *resultPage   `json:"pagination,omitempty"`
	NextOffset *int          `json:"next_offset,omitempty"`
	Entries    []evidenceRef `json:"entries,omitempty"`
}

func briefReadResult(source toolSource, result string) string {
	brief := readResultBrief{Folded: true, Truncated: source.Truncated}
	switch source.Name {
	case "api_list_conflicts", "api_get_match_results":
		brief.Reread = "用原查询读取候选索引，再按本地发行、来源、快照和候选编号调用 api_get_match_candidate 分页取证。"
	case "api_get_match_candidate":
		brief.Reread = "用原调用中的快照和候选编号，按碟和页码重读曲目。"
	case "get_release", "get_release_evidence", "get_music_metadata", "search_music_metadata", "search_library":
		brief.Reread = "可按原调用参数重新查询，需要核对具体值时读取相应详情。"
	default:
		return ""
	}

	// 较早版本把过大的 JSON 前缀编码为字符串。只标明截断并提示重读，不把前缀当成完整依据。
	var data struct {
		evidenceRef
		Folded     bool          `json:"folded"`
		Items      []evidenceRef `json:"items"`
		Results    []evidenceRef `json:"results"`
		Metadata   evidenceRef   `json:"metadata"`
		Pagination *resultPage   `json:"pagination"`
		NextOffset *int          `json:"next_offset"`
	}
	if !source.Truncated {
		if json.Unmarshal([]byte(result), &data) != nil || data.Folded {
			return ""
		}
		brief.evidenceRef = data.evidenceRef
		if source.Name == "get_music_metadata" {
			brief.evidenceRef = data.Metadata
		}
		brief.Page = data.Pagination
		brief.NextOffset = data.NextOffset
		switch source.Name {
		case "api_list_conflicts":
			brief.Entries = data.Items
		case "api_get_match_results", "search_music_metadata":
			brief.Entries = data.Results
		}
	}
	raw, err := json.Marshal(brief)
	if err != nil || len(raw) >= len(result) {
		return ""
	}
	return string(raw)
}
