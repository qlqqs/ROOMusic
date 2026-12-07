package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// ClientPageTools 是浏览器端诊断的两个工具：列出页面、对在线页面做现场检查。
func ClientPageTools(pages *clientevents.Pages) []tool.Definition {
	return []tool.Definition{listClientPages(pages), probeClientPage(pages)}
}

func listClientPages(pages *clientevents.Pages) tool.Definition {
	return tool.Definition{
		Name: "list_client_pages", Description: "列出用户的浏览器页面：所属用户、当前页面路径、前端版本是否与服务器一致、能否现场检查、最后活动时间。user 可填用户名或用户编号。",
		MinRole: tool.RoleAdmin, Scope: tool.ScopeRead, ReadOnly: true, Untrusted: true, MaxOutputBytes: 512 << 10,
		Input:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"user":{"type":"string"},"online_only":{"type":"boolean"}}}`),
		Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(ctx context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			var input struct {
				User       string `json:"user"`
				OnlineOnly bool   `json:"online_only"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return nil, err
			}
			items, err := pages.List(ctx, input.User, input.OnlineOnly)
			if err != nil {
				return nil, &tool.Error{Code: "diagnostics_unavailable", Message: i18n.T("暂时无法读取页面列表。", "The page list is temporarily unavailable.").In(i18n.FromContext(ctx))}
			}
			return json.Marshal(map[string]any{"pages": items})
		},
	}
}

// probeInput 的检查项取自 clientevents.ProbeChecks，清单只在那里维护。
func probeInput() json.RawMessage {
	checks, err := json.Marshal(clientevents.ProbeChecks)
	if err != nil {
		panic(err)
	}
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["page_id","checks"],"properties":{
"page_id":{"type":"string"},
"checks":{"type":"array","minItems":1,"items":{"type":"string","enum":` + string(checks) + `}},
"fetch":{"type":"object","additionalProperties":false,"required":["method","path"],"properties":{"method":{"type":"string","enum":["GET","HEAD"]},"path":{"type":"string"},"accept":{"type":"string"}}}}}`)
}

var probeSeconds = int(clientevents.ProbeWait / time.Second)

func probeClientPage(pages *clientevents.Pages) tool.Definition {
	return tool.Definition{
		Name: "probe_client_page",
		Description: fmt.Sprintf("对用户正开着的页面做固定的只读检查，结果至多等 %d 秒。", probeSeconds) + "fetch：经该页面（带该用户的登录状态、经过实际的反向代理）请求本站路径，只能 GET 或 HEAD；" +
			"page：页面结构与文字；screenshot：当前视口截图；cache、storage、player、resources、console、environment：前端缓存、本地存储、播放器、资源加载、控制台、环境。私人内容显示为 [private] 或灰块。",
		// 输出含整份检查结果，上限要大于 clientevents.MaxProbeResult，留出外层字段。
		MinRole: tool.RoleAdmin, Scope: tool.ScopeRead, ReadOnly: true, Untrusted: true, MaxOutputBytes: clientevents.MaxProbeResult + 16<<10,
		Input:  probeInput(),
		Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			var input struct {
				PageID string                   `json:"page_id"`
				Checks []string                 `json:"checks"`
				Fetch  *clientevents.ProbeFetch `json:"fetch"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return nil, err
			}
			result, err := pages.Probe(ctx, clientevents.ProbeRequest{PageID: input.PageID, Checks: input.Checks, Fetch: input.Fetch, RequestedBy: caller.User.ID, ConversationID: caller.ConversationID})
			if err != nil {
				return nil, probeError(ctx, err)
			}
			output := map[string]any{"probe_id": result.ProbeID, "page_id": result.PageID, "results": result.Results}
			if result.Screenshot != nil {
				attached := caller.Attach(tool.Attachment{MIME: "image/jpeg", Data: result.Screenshot, Label: "页面截图 " + result.PageID})
				output["screenshot"] = map[string]any{"bytes": len(result.Screenshot), "attached": attached}
			}
			return json.Marshal(output)
		},
	}
}

func probeError(ctx context.Context, err error) error {
	locale := i18n.FromContext(ctx)
	switch {
	case errors.Is(err, clientevents.ErrProbeInvalid):
		return &tool.Error{Code: "invalid_probe", Message: i18n.T("检查项或路径无效：fetch 需要本站路径，不能含 . 或 .. 段和编码的斜杠或点，也不能是管家对话与记忆接口。", "The checks or path are invalid: fetch needs a same-site path without . or .. segments or encoded slashes or dots, and cannot target steward conversation or memory endpoints.").In(locale)}
	case errors.Is(err, clientevents.ErrPageNotFound):
		return &tool.Error{Code: "page_not_found", Message: i18n.T("没有这个页面，先用 list_client_pages 查找。", "This page does not exist. Use list_client_pages first.").In(locale)}
	case errors.Is(err, clientevents.ErrPageOffline):
		return &tool.Error{Code: "page_offline", Message: i18n.T("页面不在线：已关闭，或断开了播放事件流（不播放的页面在后台隐藏一段时间后会断开）。请用户切回该页面后再试。", "The page is offline: it was closed or its playback event stream disconnected (a page that is not playing disconnects after staying hidden for a while). Ask the user to return to the page and try again.").In(locale)}
	case errors.Is(err, clientevents.ErrProbeTimeout):
		return &tool.Error{Code: "page_timeout", Message: i18n.T(fmt.Sprintf("页面 %d 秒内没有回应，可能已关闭或休眠。", probeSeconds), fmt.Sprintf("The page did not respond within %d seconds. It may be closed or asleep.", probeSeconds)).In(locale)}
	default:
		return &tool.Error{Code: "diagnostics_unavailable", Message: i18n.T("暂时无法检查页面。", "The page cannot be checked right now.").In(locale)}
	}
}
