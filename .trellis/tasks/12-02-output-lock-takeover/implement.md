# 实施计划

分支 `fix/output-lock-takeover`，从本地 `main`（2db01809）开出 Orca worktree。

| 步骤 | 执行者 | 内容 |
| --- | --- | --- |
| 1 实现 | 主代理（前端） | `device.ts` 类型、新增 `output-lock.ts`、`controller.ts` 接入；同步改 `.trellis/spec/frontend/playback-and-personal-state.md` 的输出权一条 |
| 2 测试 | Codex `gpt-6.2-sol`（high） | 新增 `output-lock.test.ts`（AC1–AC3，用假锁和假计时器），不改实现 |
| 3 验收 | 主代理 | 审阅越界改动，跑下面的验证 |

验证（只跑改动涉及的范围）：
- `cd frontend && mise exec -- npx tsc --noEmit -p .`
- `cd frontend && mise exec -- npx eslint src/features/player/zones`
- `cd frontend && mise exec -- npx vitest run src/features/player`
- 真实播放用例“两个标签页”（AC4）：`scripts/playback-e2e.sh e2e/real/playback-zones.real.ts --grep 两个标签页`。本机需要设置 `LD_LIBRARY_PATH` 和 `NO_PROXY`，见 docs/development-environment.md。

合入：在 main 上快进合入，提交前先通知共用工作区的会话。部署需要另行授权。
