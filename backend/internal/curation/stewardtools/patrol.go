package stewardtools

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const localTextSchema = `{"type":"string","minLength":1,"maxLength":4096}`

func (a adapter) localCleanupTool(allowed availability) tool.Definition {
	return tool.Definition{
		Name: "submit_local_cleanup", Description: "提交本目录的文件归组与碟曲顺序，无法判断时说明原因。",
		Scope: tool.ScopeShared, Revertible: true, MinRole: tool.RoleAdmin, Available: allowed,
		Input: json.RawMessage(`{"type":"object",
"properties":{"item_id":{"type":"string"},"decision":{"type":"string","enum":["apply","undetermined"]},"reason":{"type":"string","minLength":1,"maxLength":4096},"grouping":{"type":"object",
"properties":{"albums":{"type":"array","items":{"type":"object",
"properties":{"files":{"type":"array","items":{"type":"object",
"properties":{"file_id":{"type":"string"},"disc":{"type":"integer","minimum":1},"track":{"type":"integer","minimum":1},"tracks":{"type":"array","items":{"type":"object",
"properties":{"track_id":{"type":"string"},"disc":{"type":"integer","minimum":1},"track":{"type":"integer","minimum":1}},"required":["track_id","disc","track"],"additionalProperties":false}}},"required":["file_id"],"additionalProperties":false}}},"required":["files"],"additionalProperties":false}}},"required":["albums"],"additionalProperties":false}},"required":["item_id","decision"],"additionalProperties":false}`),
		Output:  json.RawMessage(`{"type":"object"}`),
		Preview: a.submissionPreview("local_cleanup", i18n.T("整理文件归组与碟曲顺序", "Organize file grouping and disc and track order")),
		Handler: a.submitLocalCleanup,
	}
}

// 两类提交均由后端核对批次，实际写入再校验当前数据和字段来源。
func (a adapter) submissionPreview(kind string, summary i18n.Text) func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
	return func(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
		var in struct {
			ItemID string `json:"item_id"`
		}
		if json.Unmarshal(raw, &in) != nil {
			return tool.Preview{}, invalid()
		}
		_, item, err := a.localItem(ctx, c, in.ItemID, kind)
		if err != nil {
			return tool.Preview{}, err
		}
		return tool.Preview{Target: item.TargetID, Summary: summary.In(i18n.FromContext(ctx)), BackgroundDirect: true}, nil
	}
}

func (a adapter) localItem(ctx context.Context, c tool.Caller, id, kind string) (*curation.ModelRun, curation.PendingItem, error) {
	run, items, err := a.claimed(ctx, c)
	if err != nil {
		return nil, curation.PendingItem{}, err
	}
	item, err := selectItem(items, id, false)
	if err != nil {
		return nil, item, err
	}
	if run.TaskKind != "local" || item.Kind != kind {
		return nil, item, outOfBatch()
	}
	return run, item, nil
}

func (a adapter) submitLocalCleanup(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	var in curation.LocalInput
	if json.Unmarshal(raw, &in) != nil {
		return nil, invalid()
	}
	run, item, err := a.localItem(ctx, c, in.ItemID, "local_cleanup")
	if err != nil {
		return nil, err
	}
	if err = a.writer.SubmitLocal(bindItem(ctx, run, c, item), in); err != nil {
		return nil, toolError(err)
	}
	return json.RawMessage(`{"status":"handled"}`), nil
}
