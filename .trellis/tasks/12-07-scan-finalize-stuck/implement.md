# 执行计划

## 分工

1. Codex 实现（gpt-6.2-sol，high）：R1–R3，以及 R4 的排查和修正。不写新测试，可以修改因行为变化而失败的已有测试。
2. Codex 测试（gpt-6.2-sol，high）：A2–A4 的集成测试。
3. 主代理：审查后端改动和 R4 结论，然后合入。

工作目录：Orca worktree，分支 `fix/scan-finalize-stuck`，基线本地 `main`。

## 顺序

1. 抽出 `markScansInterrupted`，`recoverScanRows` 改用它（A4 保持通过）。
2. `runScan` 补写终态和日志；期限改成 120 分钟，可在测试里改短。
3. 排查 `runScan`、`StartScan` 的其他出口（R4），结论写进 `research/exit-audit.md`。
4. 测试代理补 A2、A3。

## 验证命令（只跑改动涉及的部分）

- `cd backend && go build ./... && go vet ./internal/library/`
- 集成测试按用例名收窄，具体方式按 `docs/development-environment.md`
- 合入前按依赖门禁记忆：依赖门禁加改动包整包单测

## 审查要点

- 补写只改本次扫描、仍是 `running` 的行。
- 超时后协调锁确实释放：A2 里能马上启动新的扫描。
- 有没有越界改动（只允许 `backend/internal/library/` 及其测试，以及本任务目录）。
