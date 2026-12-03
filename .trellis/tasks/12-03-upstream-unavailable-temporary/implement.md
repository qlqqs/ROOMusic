# 执行计划

- 工作目录：Orca 新建，分支 `task/upstream-unavailable-temporary`，基线为本地 main。
- 分工：实现、测试分别由两个 Codex `gpt-6.2-sol`（high）完成，边界清楚的单点修复；子代理不提交 Git。

1. [ ] 实现：
   - 在 `provider.Error` 上标记“流内错误”：在 `stream.go:82`、`responses.go:173/175`、`messages.go:231` 处设置；
   - `BackgroundClass()` 在 `Class` 为空、`Kind` 不属于配置类时，对流内错误返回 `temporary`；
   - 同步 `curation-contracts.md`；
   - 自检：编译、vet、依赖门禁。
2. [ ] 测试：在 `internal/steward/provider` 补 AC1–AC3；AC4 用 `internal/app` 或 `internal/curation/model` 的替身用例；只跑新增和改动的用例。
3. [ ] 合入门禁（AC5）；部署前与其他会话打招呼。部署是否随下一次更新一起做，由用户定。

回退：只改分类函数，回退即丢弃提交。
