# 执行计划

## 派活方式

四条线各自一个 Orca worktree，基线 `main`：

| 线 | 分支 | 实现代理 | 测试代理 |
| --- | --- | --- | --- |
| A 扫描 R2/R4/R6 | `fix/trial-scan` | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high |
| B 整理程序 R3/R5 | `fix/trial-program` | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high |
| C 模型运行 R1 | `fix/trial-model` | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high |
| D 署名显示 R7 | `fix/trial-display` | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high |

- 同一条线先实现、后测试；实现代理不写新测试，只修被改动行为弄过时的已有测试。
- 改动范围限定在 `design.md` 各线列出的目录与相关规格文件；不提交 Git。
- 测试代理用合成数据补单元测试和定向集成测试，覆盖 `prd.md` 对应验收项。

## 顺序

1. 四条线的实现代理并行开工。
2. 每条线实现完成后，主代理审阅 diff 与越界改动，再派该线测试代理。
3. 测试通过后按 A、B、C、D 顺序合入本地 `main`；同文件自动合并时只跑受影响用例。
4. 合入后跑依赖门禁与改动包整包单测。
5. 更新规格（各线已改的保留），写日志，本地提交，不推送。

## 验证命令（范围上限）

- A：`cd backend && mise exec -- go test ./internal/catalog/ingest/... ./internal/library/parser/... ./internal/catalog/metadata/...`
- B：`cd backend && mise exec -- go test ./internal/curation/program/...`，集成 `ROOMUSIC_TEST_RUN='<B 线新增或改动的用例名>' ./scripts/test-integration.sh`
- C：`cd backend && mise exec -- go test ./internal/curation/model/... ./internal/curation/`，集成按改动用例名收窄
- D：`cd backend && mise exec -- go test ./internal/catalog/`（按改动用例名收窄），集成按改动用例名收窄；前端若改动，`cd frontend && mise exec -- npm test -- <改动的测试文件>`
- 合入后：`cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`，以及四条线改动包整包单测

## 回滚点

每条线一个合入提交，可单独回退。
