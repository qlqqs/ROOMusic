# 执行计划：看封面

1. 抽出公共缩放（从 `subsonic/httpapi/browse_cover.go`），subsonic 改用它，行为不变。
2. provider：`ToolResult.Images`（`json:"-"`）、三种协议编码、`validateMessage`、`RequestTokens` 固定估值；无图片时请求体逐字节不变。
3. provider 探测：`ProbeResult.Vision` 三态与 `probeVision`；确认 Probe 的存储方式（JSON 列则无迁移，否则加迁移）。
4. tool/runtime：`tool.Result` 附件、运行内暂存与下一次请求附图（vision=yes 才附）、持久化与事件不含字节。
5. library：`ReadLibraryFile` 对图片与内嵌封面产出文字信息（来源、格式、尺寸、sha256 前缀、attached、note）与附件。
6. library + httpapi：缩略图接口（管理员、路径校验、排除规则、256 长边、private 缓存）。
7. 前端（主代理）：Agent 设置的探测结果显示“看图片：能 / 不能 / 未测试”；管家工具过程对读过图片的步骤显示缩略图。
8. 测试（另一代理）：三协议请求体快照（有图、无图）、探测三态、持久化不含 base64、重放无图片、内嵌与文件夹图片、超大缩放、坏图 invalid_file、看不了图时的文字说明；缩略图接口的权限、路径与排除规则、无内嵌封面 404；前端缩略图显示与加载失败隐藏。

验证：`go test ./internal/steward/... ./internal/library/... ./internal/subsonic/...`（改动包整包），依赖门禁，`go build ./...`；前端 agent 设置相关 vitest。
风险文件：`steward/provider/{openai,responses,messages,client,probe}.go`、`steward/runtime/run_tools.go`、`run_content.go`。
