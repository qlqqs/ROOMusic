package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// 接口路径参数 id 与治理工具的目标同义，预览和审查共用参数转换规则。
var reviewAPITools = map[string]struct{ name, idField string }{
	"api_review_issue":            {"review_release_issue", "release_id"},
	"api_correct_release":         {"correct_release", "release_id"},
	"api_correct_track":           {"correct_track", "track_id"},
	"api_change_group":            {"change_release_group", "release_id"},
	"api_set_group_default":       {"set_default_release", "group_id"},
	"api_claim_release":           {"claim_release", "release_id"},
	"api_merge_releases":          {"merge_releases", "target_release_id"},
	"api_merge_artist":            {"merge_artists", "artist_id"},
	"api_rename_artist":           {"rename_artist", "artist_id"},
	"api_ignore_artist_candidate": {"ignore_artist_candidate", "artist_id"},
}

func ReviewGovernanceTool(name string) string {
	return reviewAPITools[name].name
}

func ReviewAPIInput(ctx context.Context, reads *governance.Store, name string, raw json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	var id string
	if err := json.Unmarshal(fields["id"], &id); err != nil || !uuid.Valid(id) {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "目标编号无效"}
	}
	switch name {
	case "api_add_artist_alias":
		return json.Marshal(map[string]string{"artist_id": id})
	case "api_set_release_artwork", "api_clear_release_artwork", "api_select_match", "api_dismiss_match_conflict":
		// 匹配接口只用路径上的发行编号定位目标。
		return json.Marshal(map[string]string{"release_id": id})
	}
	alias, ok := reviewAPITools[name]
	if !ok {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "接口没有对应的治理预览"}
	}
	fields[alias.idField] = fields["id"]
	delete(fields, "id")
	if name == "api_review_issue" && fields["basis"] != nil {
		fields["basis_token"] = fields["basis"]
		delete(fields, "basis")
	}
	if name == "api_correct_track" {
		state, err := reads.LoadTrackCorrectionState(ctx, strings.ToLower(id))
		if errors.Is(err, catalog.ErrTrackNotFound) {
			return nil, &tool.Error{Code: tool.CodeNotFound, Message: "曲目不存在"}
		}
		if err != nil {
			return nil, err
		}
		fields["release_id"], err = json.Marshal(state.ReleaseID)
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(fields)
}
