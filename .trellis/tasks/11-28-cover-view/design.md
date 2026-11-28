# 设计：管家查看封面

## 边界

- `library`：`ReadLibraryFile` 对图片文件与带内嵌封面的音频文件，产出文字信息与一份“附件图片”（缩放后的字节），附件不进 JSON 输出。
- 公共缩放：把 `subsonic/httpapi/browse_cover.go:127-175` 的解码像素预算检查与 CatmullRom 缩放抽成一个无依赖方向问题的小包（例如 `internal/platform/imagefit` 或现有合适位置，遵守依赖方向门禁），subsonic 与 library 共用；长边上限参数化（管家用 1024）。
- `steward/tool`：`tool.Result` 加只在内存里的附件（`Attachments []Attachment{MIME string; Data []byte; Label string}`，不序列化）。处理器经一个可选的扩展返回附件，不改现有 Handler 签名。
- `steward/runtime`：执行完工具后，把附件按调用 ID 暂存在本次运行的内存里；下一次组模型请求时，只在“当前模型能看图”且这是附件产生后的第一次请求时附上，之后丢弃。持久化的消息、`steward_tool_calls.output`、SSE 事件只含 JSON 文字。
- `steward/provider`：`ToolResult` 加 `Images []Image{MediaType string; Data []byte}`（`json:"-"`）。编码：
  - Messages：tool_result 的 content 改成数组 `[{type:text,text},{type:image,source:{type:base64,media_type,data}}…]`；没有图片时保持字符串，现有请求体不变。
  - Responses：`function_call_output` 照旧；紧跟一条 `{role:user, content:[{type:input_text,text:"（工具结果附带的图片：label）"},{type:input_image,image_url:"data:<mime>;base64,…"}]}`。
  - Chat Completions：tool 消息照旧；紧跟一条 `{role:user, content:[{type:text,text:…},{type:image_url,image_url:{url:"data:…"}}]}`。连续多个工具结果的图片合并到同一条 user 消息里，放在全部 tool 消息之后（OpenAI 要求 tool 消息紧跟 assistant 调用）。
  - `validateMessage` 放行；`RequestTokens` 估算时图片按固定值（每张 1600 token）计，不按 base64 长度。
- 能否看图：`provider.ProbeResult` 加 `Vision` 三态（`unknown`/`yes`/`no`），`Probe` 末尾加 `probeVision`：发一张内置 8×8 纯红 PNG，问颜色，回答含“红/red”判 yes，请求被拒（4xx 提示不支持图片）或答错判 no，网络等瞬时错误保持 unknown。结果随现有探测结果保存（`runtime/settings.go` 的 Probe），不需要迁移（若 Probe 是 JSON 列；若不是则加迁移，实施时确认）。Agent 设置显示“看图片：能 / 不能 / 未测试”。

## 数据流

`read_library_file` → library 返回 `{…文字信息, image: {root_id, path, source, format, width, height, sha256, attached: bool}}` 与附件 → registry 输出 JSON（无字节）→ runtime 暂存附件 → 组下一次请求时若 vision=yes 附上图片 → provider 按协议编码。vision≠yes 时不附图，`attached:false` 且 `note:"当前模型看不了图片"`。

## 缩略图（R6）

- 新接口（管理员）：`GET /api/v1/library-roots/{id}/image?path=<根内相对路径>`，图片文件返回其缩略图，音频文件返回内嵌封面缩略图（没有则 404）。实现放在 `library`：复用 `openBrowseFile` 的路径校验与排除规则，用公共缩放缩到长边 256，JPEG（有透明时 PNG）；`Cache-Control: private, max-age=300`。登记进通用接口清单的排除表（非 JSON）。
- 前端：`features/steward/components/steps.tsx` 的 `StepRow` 对 `read_library_file` 的结果，若输出里有 `image`（含 `root_id`、`path`），在摘要旁显示 48px 缩略图（`<img>` 指向新接口，`alt` 写文件名，加载失败时隐藏）。

## 兼容

- 没有图片时三种协议的请求体与现在逐字节一致（已有协议样本测试必须不变）。
- 历史重放只有 JSON 文字，旧对话不受影响。
- 后台整理模型（curation）同用 provider，但不产生附件，不受影响。
- MCP 入口只输出文字。

## 取舍

- 不存图片：避免数据库、事件流、压缩、字数估算被 base64 拖垮；代价是之后的轮次模型不能再看同一张图，需要时重新调用工具。
- 探测多花一次极小的请求；没测过一律当看不了，保守。
