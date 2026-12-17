# 歌曲页实施计划

## 工作目录与分工

- 分支 `feat/songs-page`，独立工作目录（Orca 建：`orca worktree create --repo path:<主仓库> --name songs-page --branch feat/songs-page --base-branch main --setup skip`）。
- 用 Orca 编排（≥2 个子代理）。Codex 是完全访问，改动范围写进任务说明，验收时查越界。子代理不提交 Git。
- 任务说明开头：`Active task: .trellis/tasks/12-17-songs-page`，再加“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”。

| 任务 | 执行 | 模型 | 允许修改 | 依赖 |
| --- | --- | --- | --- | --- |
| T1 后端实现 | Codex | gpt-6.3-astra high | `backend/internal/catalog/**`（不含 `_test.go`）、`backend/internal/catalog/httpapi/**`（不含 `_test.go`）、`backend/internal/steward/apitools/`（登记只读工具或排除项） | — |
| T2 后端测试 + 样本 | Codex | gpt-6.2-sol high | `backend/**/*_test.go`、`backend/internal/app/testdata/api-samples/**`、`backend/internal/steward/apitools/routes.json` | T1 |
| T3 前端实现 | 主代理（Claude） | — | `frontend/src/**`（不含新测试） | 契约按 design.md，可与 T1 并行 |
| T4 前端测试 | Codex | gpt-6.2-sol high | `frontend/src/**/*.test.ts(x)`、`frontend/src/test/**` | T2（样本）、T3 |

## 有序清单

1. [ ] 建工作目录与 Orca Run，建 T1–T4 并写明依赖。
2. [ ] T1：存储层 `library_tracks.go`（候选集、三排序、count、队列）→ HTTP 处理与注册 → 管家接口工具登记（照 `/artists/{id}/tracks` 的处理方式）。
   - 验证：`cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/catalog/...`
3. [ ] T3（与 2 并行）：song-search、api/解码、hook、SongListView、SongFilters、LibrarySwitch、共用播放逻辑抽取、songs-page、路由、导航、标签栏、文案。
   - 验证：`cd frontend && npm run lint && npm run typecheck`
4. [ ] T2：
   - 存储集成测试：两版本都列、缺失不列、发行级命中展开、三排序稳定、越末页 total、legacy 与 normalized 一致、未投影曲目处理；队列 10,001 → 10,000 截断、random 覆盖全集。
   - HTTP 测试：401 优先、各类 400。
   - EXPLAIN 测试（10 万曲目夹具）按 design.md 门槛，输出耗时。
   - 样本：新增 tracks 列表与队列样本；`routes_test.go` 加行；重生成 `routes.json`。
   - 验证（只跑本次相关）：
     - `ROOMUSIC_TEST_RUN='LibraryTracks|LibraryQueue|TracksAPI' ./scripts/test-integration.sh`
     - `ROOMUSIC_UPDATE_API_SAMPLES=1 ROOMUSIC_TEST_RUN='<新样本用例名>' ./scripts/test-integration.sh`
     - `ROOMUSIC_UPDATE_API_ROUTES=1 go test ./internal/app -run '^TestStewardAPIRouteCoverage$'`，再不带环境变量跑一次
     - `ROOMUSIC_CATALOG_EXPLAIN_OUTPUT=1 ROOMUSIC_TEST_RUN='<EXPLAIN 用例名>' ./scripts/test-integration.sh`
5. [ ] 审阅 T1/T2：越界检查（`git status`、`git diff --stat`）、EXPLAIN 耗时是否过门槛。
6. [ ] T4：歌曲页测试（加载、空库、筛选无结果、排序/筛选写地址、越界页、版本标签、播放全部/随机提示、窄屏切换存在）、导航与 `tabAt` 测试、契约测试条目、解码测试。
   - 验证：`npx vitest run <新增与改动的测试文件> src/test/api-contract.test.ts src/app/shell/nav-items.test.ts src/app/shell/tab-bar.test.tsx`，`npm run typecheck`
   - 用 `grep -rln "\"/albums\"\|navItems" frontend/src --include=*.test.*` 找写死导航期望的测试，一起改。
7. [ ] 真实页面截图（e2e 模拟接口，构建到临时目录、自起端口）：宽屏浅/深色、窄屏，给 qlqq 看，确认后再合。
8. [ ] 合入门禁（在合并结果上）：
   - `cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
   - 改动包整包单测：`go test ./internal/catalog/... ./internal/steward/apitools/...`
   - 前端：`npm run lint && npm run typecheck`，契约测试
9. [ ] 规范更新：`catalog-rest-contracts.md`（端点列表与规则）、`frontend/.../component-catalog.md` 或 `interface-layout-guidelines.md`（窄屏切换）。
10. [ ] 提交、合入 main（合入前与共用主仓库的其他会话打招呼）、清理分支与工作目录、归档任务。

## 回滚点

- 每个任务的改动在提交前分开审阅；后端与前端各自一个提交，问题可单独回退。
- EXPLAIN 超门槛：停在步骤 5，回到规划讨论加索引（需迁移）。
