# 实施计划

工作目录：Orca 新建 worktree，分支 `feat/sonic-analysis-toggle`，基线 main。

## 步骤

1. 后端实现（Codex `gpt-6.2-astra` high，跨 app/playback/similar/recommend 与迁移）
   - 迁移 0182 与 down；`diagnostics/admin.json` 样本的 `migration_version` 同步。
   - 运行时设置对象、`similar` 可用性判断、自动续播装配、启动自检时机（design §2）。
   - 工作者按当前首数派发、候选模式切换与唤醒（design §3）。
   - 音频分析设置接口、409、管家排除表；推荐调度在开启后唤醒（design §5）。
   - 不写新测试；只改 backend 与上列样本，不碰前端。
2. 后端测试（另一个 Codex `gpt-6.2-sol` high）
   - 迁移：全新库关闭、有曲目库开启、往返。
   - 工作者：运行中开关切换时候选是否带向量、缓存页丢弃、唤醒、关闭时不开始新向量分析。
   - 工作者并发：运行中调大立即多派、调小不打断在途。
   - 设置接口：四种 `sonic_status`、首数回落环境变量与网页优先、PUT 校验与 409、关闭声音分析不改每日推荐开关。
   - 新增 audio-analysis 设置样本（enabled、disabled、deployment_off、unavailable、首数来自环境变量）。
3. 前端（主代理自己做）：音频分析设置 API 与组件（开关、进度、首数）、推荐页组合、每日推荐说明联动、文案中英、契约测试样本对齐。
4. 预览：e2e 接口模拟截图各状态与首数控件，交 qlqq 确认后再合。
5. 文档与合同（主代理）：design §7 所列文件。

## 验证命令（范围上限）

- `cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
- `go test ./internal/app -run '^TestStewardAPIRouteCoverage$'`
- 改动包整包单测：`go test ./internal/playback/... ./internal/similar/... ./internal/recommend/... ./internal/app/...`（app 只跑相关用例与 `TestStewardAPIRouteCoverage`、APISamples 定向用例）
- 定向集成用例：迁移往返、分析工作者声音向量、推荐设置（按用例名收窄）
- 前端：`npx vitest run src/test/api-contract.test.ts` 与 recommendations、library 相关测试文件；`npm run typecheck`

## 风险与回滚点

- `analysis_worker.go` 调度循环改动是主要风险点：缓存页与 `exhausted` 状态要随模式切换重置，否则开启后可能一直不分析。测试必须覆盖“全部响度已完成、exhausted 后开启”。
- 工作者并发改为可变后，`done` 通道容量与 `inflight` 预分配要按上限 16 设，避免调大后阻塞。
- 迁移 0182 可独立回退。
- 合入前跑依赖门禁；与共用主仓库的其他会话先打招呼。
