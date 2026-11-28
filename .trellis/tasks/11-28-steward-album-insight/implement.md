# 执行计划（父任务）

## 分工与顺序

用 Orca 编排（实现与测试分属不同代理，Codex 不提交 Git）。每个子任务一个独立工作目录与分支（`orca worktree create --base-branch main`）。

| 阶段 | 子任务 | 实现 | 测试 | 前端 |
|---|---|---|---|---|
| 1（并行） | raw-tags | Codex gpt-6.2-sol | Codex gpt-6.2-sol | 无 |
| 1（并行） | cover-view | Codex gpt-6.2-astra（跨 provider/runtime/library） | Codex gpt-6.2-sol | 主代理：Agent 设置显示“看图片” |
| 1（并行） | steward-tool-parity | Codex gpt-6.2-astra（路由、运行时确认、打码） | Codex gpt-6.2-sol | 主代理：方案卡对 call_api 的摘要与“需要你本人确认” |
| 2 | issue-handoff | 主代理（技能文本、四个入口） | Codex gpt-6.2-sol | 主代理 |

cover-view 与 steward-tool-parity 都改 `steward/runtime`，后合入的一方在合并前同步 main 并只跑受影响的包。

## 合入门禁（每个子任务）

- `cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
- `cd backend && mise exec -- go build ./...`
- 改动包整包单测（各子任务 implement.md 列出）。
- 前端改动：`npx tsc -b --noEmit`、改动文件的 eslint、相关 vitest 与 e2e spec。
- 协议样本或接口样本有变化时重录到包含异常、暂停状态的样本。

## 收尾

- 规范更新：`steward-runtime-contracts.md`、`steward-config-contracts.md`、`steward-web-contracts.md`、`library-folder-contracts.md`、`library-scan-tags.md`、前端 `steward-guidelines.md`。
- 部署前问 qlqq；真实模型试用按需。
