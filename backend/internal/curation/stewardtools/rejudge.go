package stewardtools

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// 模型只提交题号、结论和理由。原操作和请求管理员从服务端影子项读取。
func (a adapter) rejudgeTool(allowed availability) tool.Definition {
	return tool.Definition{
		Name: "submit_rejudge", Description: "提交本批重判结论", Scope: tool.ScopeShared, MinRole: tool.RoleAdmin, Available: allowed,
		Input: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"item_id":` + idSchema + `,"verdict":{"type":"string","enum":["same","different","typo","keep","merge","undetermined"]},"reason":` + noteSchema + `},"required":["item_id","verdict","reason"]}`), Output: json.RawMessage(`{"type":"object"}`),
		Preview: func(ctx context.Context, _ tool.Caller, _ json.RawMessage) (tool.Preview, error) {
			return tool.Preview{Summary: i18n.T("按本次全库重判请求执行结论", "Apply the decision from this library-wide reassessment").In(i18n.FromContext(ctx)), BackgroundDirect: true}, nil
		},
		Handler: a.submitRejudge,
	}
}

func (a adapter) submitRejudge(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	var in curation.VerificationInput
	if json.Unmarshal(raw, &in) != nil {
		return nil, invalid()
	}
	run, items, err := a.claimed(ctx, c)
	if err != nil {
		return nil, err
	}
	if run.TaskKind != "rejudge" {
		return nil, outOfBatch()
	}
	p, err := selectItem(items, in.ItemID, false)
	if err != nil {
		return nil, err
	}
	result, err := a.writer.SubmitRejudge(bindItem(ctx, run, c, p), p, in.Verdict, in.Reason, run.Model)
	if err != nil {
		return nil, toolError(err)
	}
	return json.Marshal(map[string]string{"status": result})
}
