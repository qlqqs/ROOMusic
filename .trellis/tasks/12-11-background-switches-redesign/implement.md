# 实施计划

- 工作目录：用 Orca 新建 worktree，分支 `feat/background-switches`。本地 main 有没推送的提交，所以基线用本地 main，创建时加 `--base-branch main`。
- 协同：两个以上子代理，用 Orca 编排（Run、任务和依赖）。
- 步骤 1 和 3 可以并行。前端先按 design §2.5 的接口形状写，等样本出来后再对齐。

## 步骤

1. **后端实现**：Codex `gpt-6.2-astra` high。涉及迁移、调度闸门，并跨 curation、app、steward。
   - 迁移 0184 和 down；诊断样本的 `migration_version` 同步改成 184。
   - 设置字段、PUT 请求体、开层时清暂停（design §2.1）。
   - `schedulingConditions.allows` 加分层闸门（§2.2）。
   - 全库重扫的跳过与等待（§2.3）。
   - 队列汇总接口：模型三层的计数和最近一小时预计时间、状态优先级（§2.5）。
   - 管家工具参数（§2.6）。
   - 不写新测试；只改 backend 和样本，不碰前端。
2. **后端测试**：另一个 Codex `gpt-6.2-sol` high。
   - 迁移：全新库四列为 false；`enabled_at` 不为空的库两层为 true；往返。
   - 调度：修正关闭或暂停时不取 `correction`；判断关闭或暂停时不取 `select`/`verify`/`rejudge`；`local` 不受影响；手动单项操作不受影响。
   - 设置接口：四个字段读写；开层清暂停；总开关从关到开时不改层值。
   - 全库重扫：层关闭时跳过并写原因；层暂停时等待。
   - 队列接口：状态优先级逐条覆盖；最近一小时无完成时预计为 null；新增样本。样本要录到异常状态，包括自动暂停、未配置、层关闭、启用者不可用。
   - 管家路由覆盖测试。
3. **前端**：主代理自己做，design §3。
   - 新页、组件改造、路由和旧地址转向、删旧组件与引用。
   - 中英文案、契约测试样本对齐。
4. **预览**：用 e2e 接口模拟截图。覆盖宽屏和窄屏、浅色和深色，以及新装、运行中、未配置模型、修正自动暂停、启用者不可用五个场景。交给 qlqq 确认后再合入。
5. **文档**（主代理）：
   - `curation-contracts` / `curation-redo-contracts` 规范补分层开关和队列接口。
   - `frontend/DESIGN-components.md` 设置页布局更新。
   - 发版说明待记（下次发版写）：「后台处理」页、新装默认关闭模型两层、推荐设置并入。

## 验证命令（范围上限）

- `cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
- `go test ./internal/app -run '^TestStewardAPIRouteCoverage$'`
- 改动包整包单测：`go test ./internal/curation/... ./internal/steward/apitools/...`。app 包只跑相关用例和 APISamples 定向用例。
- 定向集成用例（按用例名收窄）：迁移往返、模型调度分层、全库重扫跳过与等待、队列接口。
- 前端：
  - `npx vitest run src/test/api-contract.test.ts`
  - background、curation、library、recommendations 相关测试文件
  - `npm run typecheck`

## 风险与回滚点

- **调度闸门**：只能加在 `allows`。修正走 `ReadyCorrections` 那条路径时，也要经过同一判断，不能另写一处。
- **`correctionsOnly` 模式**：在这个模式下关掉修正，调度器要能正常空闲，不能报错或忙等。
- **队列接口的计数**：要用已有索引（`correction_scope_recent`、待处理项的状态索引），不能整表扫描。
- **删旧组件**：前端删“自动整理”标签页的组件时，`curation-flow-steps` 等处的链接要一起改，否则旧地址失效；用 `rg 'tab: "curation"'` 确认清零。
- **回滚**：迁移 0184 可独立回退。
- **合入前**：跑依赖门禁，并和共用主仓库的其他会话打招呼，0185 是对方的。
