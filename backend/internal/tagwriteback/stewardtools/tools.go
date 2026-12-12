package stewardtools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
	"github.com/qlqq/roomusic/backend/internal/tagwriteback"
)

func input(limit int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{"release_ids":{"type":"array","minItems":1,"maxItems":%d,"items":{"type":"string","minLength":36,"maxLength":36}}},"required":["release_ids"]}`, limit))
}

func scope(raw json.RawMessage, limit int) (tagwriteback.Scope, error) {
	var args struct {
		IDs []string `json:"release_ids"`
	}
	invalid := &tool.Error{Code: tool.CodeInvalidInput, Message: "请指定有效的专辑发行编号列表"}
	if json.Unmarshal(raw, &args) != nil || len(args.IDs) < 1 || len(args.IDs) > limit {
		return tagwriteback.Scope{}, invalid
	}
	result := tagwriteback.Scope{Type: "releases"}
	seen := map[string]bool{}
	for _, id := range args.IDs {
		if !uuid.Valid(id) {
			return tagwriteback.Scope{}, invalid
		}
		id = strings.ToLower(id)
		if !seen[id] {
			result.ReleaseIDs = append(result.ReleaseIDs, id)
			seen[id] = true
		}
	}
	return result, nil
}

func toolError(err error) error {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return &tool.Error{Code: tool.CodeTargetNotFound, Message: "未找到指定专辑"}
	case errors.Is(err, tagwriteback.ErrRunning):
		return &tool.Error{Code: "tag_writeback_running", Message: err.Error()}
	case errors.Is(err, tagwriteback.ErrNoAuthorizedRoot):
		return &tool.Error{Code: "no_authorized_root", Message: err.Error()}
	default:
		return &tool.Error{Code: "tag_writeback_failed", Message: "暂时无法处理文件标签任务"}
	}
}

func StewardTools(service *tagwriteback.Service, runner *tagwriteback.Runner) []tool.Definition {
	preview := tool.Definition{Name: "tag_writeback_preview", Description: "读取指定 1 至 20 张专辑发行的实际文件标签，按发行返回预计改动键与跳过原因的数量。不会写入文件。",
		Scope: tool.ScopeRead, MinRole: tool.RoleAdmin, Input: input(20), Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(ctx context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			selected, err := scope(raw, 20)
			if err != nil {
				return nil, err
			}
			var items []map[string]any
			for _, id := range selected.ReleaseIDs {
				detail, err := service.Detail(ctx, id)
				if err != nil {
					return nil, toolError(err)
				}
				items = append(items, map[string]any{"release_id": id, "status": detail.Status, "summary": detail.Summary, "written": detail.Written, "restorable_files": detail.RestorableFiles})
			}
			return json.Marshal(map[string]any{"items": items})
		}}
	shared := func(kind, label, description string) tool.Definition {
		return tool.Definition{Name: "tag_writeback_" + kind, Label: label, Description: description + "仅接受明确指定的 1 至 200 张专辑发行，一次启动一个后台任务。不能按全库、目录或筛选条件执行。不可通用撤销，须人工确认。",
			Scope: tool.ScopeShared, MinRole: tool.RoleAdmin, Revertible: false, Input: input(200), Output: json.RawMessage(`{"type":"object"}`),
			Preview: func(ctx context.Context, _ tool.Caller, raw json.RawMessage) (tool.Preview, error) {
				selected, err := scope(raw, 200)
				if err != nil {
					return tool.Preview{}, err
				}
				summary, err := service.Summary(ctx, selected)
				if err != nil {
					return tool.Preview{}, toolError(err)
				}
				return tool.Preview{Label: label, Target: strings.Join(selected.ReleaseIDs, ", "), Changes: []tool.Change{}, Summary: fmt.Sprintf("%s，涉及 %d 张指定专辑、%d 个文件，不能通用撤销。", label, len(selected.ReleaseIDs), summary.Files)}, nil
			},
			Handler: func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
				selected, err := scope(raw, 200)
				if err != nil {
					return nil, err
				}
				run, err := runner.Start(ctx, caller.User.ID, caller.IdempotencyKey, "steward", kind, selected)
				if err != nil {
					return nil, toolError(err)
				}
				return json.Marshal(map[string]any{"run": run})
			}}
	}
	return []tool.Definition{preview, shared("write", "写入文件标签", "将已核实的整理结果写入已授权目录中的音乐文件，首次写入前保存原标签。"), shared("restore", "恢复原标签", "恢复指定专辑首次写入前的文件标签，跳过外部已改动的文件。")}
}
