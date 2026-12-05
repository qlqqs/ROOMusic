# 新版本提示：执行计划

工作目录：`orca worktree create` 建 `feat/update-notice`（基线 main）。后端由 Codex 实现（gpt-6.2-astra high，含迁移与装配），测试另派 Codex（gpt-6.2-sol high），前端由主代理实现。

## 步骤

1. 后端实现（Codex A）：迁移 0160、`internal/updatecheck`（服务、调度、比较、httpapi）、配置变量、`app` 装配、upstreammock 加 `github` 服务、compose 变量、API 样本、诊断样本迁移号。不写新测试。
2. 后端测试（Codex B，依赖 1）：比较函数单测；服务对 mock 的集成测试（更高/相同/更低/预发布 tag/非法 html_url/403/开发构建不出站/强制关闭 409/关闭开关后不报告）。
3. 前端（主代理，可与 1 并行，按样本合同写）：hooks、侧栏圆点、关于页新版本行与开关、文案、单测；先做交互稿给 qlqq 确认圆点样子。
4. 文档：ADR 0014、spec 合同、部署说明。
5. 合入前：依赖门禁、`go test ./internal/updatecheck/... ./internal/platform/config/...` 等改动包、前端改动文件单测与 typecheck、契约测试（动了样本）。

## 验证命令（范围上限）

- `go test ./internal/updatecheck/... ./internal/platform/config/... ./internal/upstreammock/...`
- 集成用例按 `ROOMUSIC_TEST_RUN` 收窄到 updatecheck
- 依赖门禁（见 `docs/development-environment.md`）
- 前端：改动文件的 vitest、`npm run typecheck`、API 样本契约测试

## 风险

- 国内直连 GitHub 不稳定：失败只记错误，界面不报警，可配全局代理。
- 未登录 GitHub API 每 IP 每小时 60 次：每实例每天一次，远低于上限。
