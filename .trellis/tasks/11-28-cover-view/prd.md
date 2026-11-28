# 管家查看封面

父任务：`11-28-steward-album-insight`。

## 目标

管家处理专辑时能“看到”图片：文件夹里的图片（封面、封底、小册子扫描）和音频文件的内嵌封面，用来判断版本、核对封面是否属于这张专辑。模型看不了图时，只给文字信息，不报错。

## 已确认的事实

- 内容块只有 text/tool_call/tool_result/opaque（`backend/internal/steward/provider/types.go:34-45`），`ToolResult.Content` 是字符串（`types.go:81-88`）；未知块类型在 `openai.go:122-123` 被拒，`responses.go` 会静默丢弃。
- 三种协议放图片的方式不同：Messages 的 tool_result 内容可以是数组、可放 image 块（`messages.go:45-47`）；Responses 与 Chat Completions 的工具结果只能是字符串（`responses.go:31-32`，`openai.go:18-26`），需要在工具结果后追加一条带图片的 user 消息。
- 工具处理器返回 `json.RawMessage`（`steward/tool/definition.go:75-77`），输出默认上限 64 KiB、超限截断（`tool/registry.go:14,146-169`）。
- 消息存在 `steward_messages.content` 与 `steward_tool_calls.output`（`migrations/0051_steward_runtime.sql:45-71`），SSE 事件带完整输出、事件日志上限 4 MiB（`runtime/supervisor.go:15`），历史压缩把工具结果截到 2000 字（`runtime/summary.go:18`），请求字数按 JSON 字符数估算（`provider/client.go:162-181`）。base64 进入这些地方都会出问题。
- 没有任何“模型能否看图”的设置或探测；测试连接的探测在 `provider/probe.go:64-167`（`ProbeResult` `:45-62`），已有同类的 `probeNativeSearch`（`:359`）可仿照。
- 内嵌封面由 `parser/artwork.go:4-15` `offerArtwork` 提取（上限 16 MiB）；`golang.org/x/image` 已在依赖里，`subsonic/httpapi/browse_cover.go:127-175` 有缩放到 JPEG 的现成逻辑（需抽成公共函数）。
- 前端工具过程 `features/steward/components/steps.tsx:11-32` 只显示摘要文字，不渲染原始输出。

## 需求

- R1 `read_library_file` 读图片文件、或读带内嵌封面的音频文件时，若当前模型能看图，就把图片（缩到长边不超过 1024 像素的 JPEG/PNG）随工具结果一起交给模型；工具的 JSON 输出仍只有文字信息（格式、尺寸、来源、内容哈希），不含图片字节。
- R2 模型看不了图（或还不知道）时，只返回文字信息，并在结果里写明“当前模型看不了图片”；不报错（qlqq 已定）。文字信息包括：来源（文件夹图片 / 某个文件内嵌）、尺寸、格式、内容哈希（管家可据此判断几个文件的内嵌封面是否相同）。
- R3 图片字节不写进数据库、事件流和历史：只在当轮请求里附带；之后重放历史时换成一句“（已查看图片：路径）”。
- R4 三种协议都能发图：Messages 放进 tool_result 内容；Responses 与 Chat Completions 在工具结果后追加一条带图的 user 消息。请求字数估算给图片计固定估值。
- R5 能否看图由“测试连接”自动探测（2026-11-28 qlqq 选择）：探测时多发一个极小的看图请求（内置的单色小图，让模型说出颜色），结果三态（能 / 不能 / 没测过）存进管家的探测结果并显示在 Agent 设置里；没测过按看不了处理。换模型后需要重新测试连接才更新。
- R6 管家对话的工具过程里，读过图片（文件夹图片或内嵌封面）的那一步显示一张小缩略图（2026-11-28 qlqq 要求）。为此新增一个只给管理员用的接口：按 `root_id` + 根内相对路径取图片文件、或音频文件的内嵌封面，缩到长边 256 像素返回；路径校验与排除文件夹规则与 `read_library_file` 相同（复用 `openBrowseFile`），响应 `Cache-Control: private`。工具的 JSON 输出带上取图所需的 `root_id`、`path`、`source`（folder/embedded）。

## 验收

- 测试连接对能看图的合成端点报“能”，对拒绝图片或答错颜色的报“不能”；Agent 设置显示这一项。
- 能看图的模型（合成端点）收到的请求里有图片，三种协议的请求体格式正确；看不了图时请求里没有图片、工具结果写明看不了。
- 数据库里的消息与工具输出不含 base64 图片；重放历史时图片换成文字。
- 内嵌封面与文件夹图片都能读；超大图片被缩小；损坏的图片返回 invalid_file。
- 缩略图接口：管理员能取到图片与内嵌封面的小图；非管理员 403；根外路径、排除文件夹里的文件、不存在的文件分别被拒；管家对话里读过图片的步骤显示缩略图，没有图片的步骤不显示。

## 不做

- 改封面、写封面、下载外部封面。
- 后台自动整理使用图片。
- 2026-11-28 qlqq 批准最终规划（含缩略图与方案 F），开始实现。
