# 实施

1. 后端实现（Codex，gpt-6.2-astra）：迁移 0157 与 down；`source_order.go`；`plugin_projection.go`、`plugin_route.go`、`plugin_write.go`；同步诊断样本里的迁移版本号；改已有测试里依赖旧行为的断言前不写新测试。
   - 验证：`go build ./...`、`go vet ./internal/curation/...`、`go test ./internal/curation/...`、依赖门禁。
2. 后端测试（Codex，gpt-6.2-sol，另一个代理）：
   - 更新：`TestPostgreSQLPluginFileIDMusicBrainzFirst`（编号查空后照常名字查）及其他断言“MB 认出不按名字查”“移动 MB 返回 400”的用例。
   - 新增：MB 已认出时插件按名字认出并只补空；MB 移到插件之后字段显示取插件值；升级摘要（names 旧值为 false 的行重排、为 true 的不重排且复用快照）；全新重做时插件不等 MB。
   - 只跑新增和修改的用例。
3. 前端（主代理）：解码、组件、测试；`npm run typecheck`、相关 vitest 用例、前端契约测试（如样本变化）。
4. 录样本：source-order 相关样本含 `locked` 的重录（录前通知共用工作区会话）。
5. 文档：ADR 0012、curation-contracts。
6. 合入前：依赖门禁、改动包整包单测。
