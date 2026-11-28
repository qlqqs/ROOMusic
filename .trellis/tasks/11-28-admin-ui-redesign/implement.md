# 实现计划：管理页与曲库设置重设计

合同与结构见 `design.md`，需求与验收见 `prd.md`。三个子任务：A 后端只读补充、B 外部匹配页与曲库合并、C 三个管理页重做。

## 测试范围约定（适用于全部子任务与派活说明）

- 不跑整套：前端不跑 `npm run test` 全套、不跑全部 e2e；后端不跑 `./internal/...` 整树单测、不跑整套或整包集成。
- 只跑：改动包的单测（不连库）、改动文件对应的 vitest 文件、按名字收窄的集成用例（`ROOMUSIC_TEST_RUN`）、相关 e2e spec（`npx playwright test <spec>`）。
- 已通过且相关代码没改过的不再重跑；返工只重跑失败的、被改的和直接受影响的。
- 合入 main 前（每个子任务）：`cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`；改动的 Go 包各跑一次整包单测（不连库）。

## A 后端只读补充（Codex：实现 gpt-6.2-astra，测试 gpt-6.2-sol）

工作目录：Orca worktree，分支 `task/admin-ui-backend`，基线 `main`。允许修改：`backend/`、`.trellis/spec/backend/`、`frontend/src/features/{curation,governance,library}/api/decoders.ts` 与其测试、`frontend/src/test/api-contract.test.ts`、`frontend/src/test/` 下相关假数据。不提交 Git。

1. [x] 2.1 catalog 导出 `ReleaseArtworks` 批量函数；curation `Writer` 注入小接口；app 组装处传入。
2. [x] 2.2 冲突类别映射（新文件）、`category` 参数、`artist`/`artwork`/`categories` 字段、`summary`。
3. [x] 2.3 迁移 0118（`candidate_track_counts`）、`chooseValue` 产出曲目数、`persist.go` 写入、`FieldIssue` 读出。
4. [x] 2.4 目录列表 `track_count`。
5. [x] 2.5 修正列表 `state` 参数与 `summary`；放宽匹配与修正补 `artwork`。
6. [x] 规范更新（design 2.6 列出的四份）。
7. [x] 测试代理（不同于实现代理）：2.6 的单测与集成用例；重录受影响的接口样本（`ROOMUSIC_UPDATE_API_SAMPLES=1`，`ROOMUSIC_TEST_RUN` 收窄到样本测试与新增用例）；同步前端解码器与 `api-contract.test.ts`。

验证（测试代理执行，主代理不重复）：

```bash
cd backend && mise exec -- go test ./internal/curation/... ./internal/catalog/governance ./internal/catalog/ingest ./internal/library -count=1   # 只含改动包，按实际改动收窄
ROOMUSIC_TEST_RUN='TestPostgreSQL(ReleaseIssuesDetail|CurationRelaxedMatches|CorrectionManagement|CurationConflictCategories|LibraryRoots.*)' ./scripts/test-integration.sh
ROOMUSIC_UPDATE_API_SAMPLES=1 ROOMUSIC_TEST_RUN='TestPostgreSQLAPIResponseSamples' ./scripts/test-integration.sh
cd frontend && mise exec -- npx vitest run src/test/api-contract.test.ts src/features/curation/api src/features/governance/api src/features/library/api
```

审阅点：越界改动（git status）、依赖方向、样本里有带/不带封面、`candidate_track_counts` 为 null 与有值、`summary` 非零。回退点：迁移 0118 可 down。

## C 三个管理页重做（主代理）

分支 `task/admin-ui-governance`（独立 worktree），基线 `main`；R2.3 分布条在 A 合入后接上真实字段，之前按 design 2.3 的合同写解码器与假数据。

1. [x] `shared/ui`：`QueueLayout`、`QueueItem`、`useQueueKeys`、`useStickyHandled`；`FilterChip` 图标变体。
2. [x] 元数据：`issues-view` 改队列；`release-issues-detail` 账簿行与 `ValueDistribution`；核对按钮文案；`edit-release-dialog` 的 `focusField`/`flaggedFields`。
3. [x] 待认领：`claims-view` 改队列；推荐单选卡片与就地搜索；预览图标列；空状态。
4. [x] 重复艺人：卡片网格、头像、理由高亮、卡片内忽略/恢复、合并对话框头像单选、分段计数。
5. [x] 侧栏：`useCachedTodoCounts` 增加 `artistCandidates`。

验证：

```bash
cd frontend && mise exec -- npm run lint && mise exec -- npm run typecheck
mise exec -- npx vitest run src/app/issues*.test.tsx src/app/claim-flow.test.tsx src/app/artist-candidates.test.tsx src/app/artist-governance-step5.test.tsx src/shared/ui/<新组件>.test.tsx
mise exec -- npx playwright test e2e/issues.spec.ts e2e/claims.spec.ts e2e/artists-governance.spec.ts
```

## B 外部匹配页与曲库合并（主代理）

分支 `task/admin-ui-matches`，基线为 C 合入后的 `main`（复用队列组件）；A 合入后联调。

1. [x] 路由 `/matches` 与查询参数；页面与三个标签页。
2. [x] 有冲突：队列列表（封面、艺人、类别图标、候选数）、类别筛选带数、本地卡片、候选分组与差异标记、悬停联动、选定的进行中/通过/失败状态、通过后收起其余候选、重新查询。
3. [x] 放宽匹配表格与“更多操作”整批撤销；模型修正分块、出处浮层、生效筛选、搬来的“重试搁置目录”“撤销全部”菜单。
4. [x] 设置：栏目改名与删除；`/settings/library` 标签页与 `LibraryFlow`；现有分区按标签重组；模型设置改成表单，未改动时“保存”停用。（实现时补：冲突列表加 `group_id`、`directory`；扫描行就地停止、开始扫描不再跳详情。）
5. [x] `/settings/curation` 重定向与参数映射；站内旧链接全部替换（`rg '/settings/curation'` 为零，测试与重定向路由除外）。
6. [x] 侧栏“外部匹配”与 `conflicts` 计数。

验证：

```bash
cd frontend && mise exec -- npm run lint && mise exec -- npm run typecheck
mise exec -- npx vitest run src/app/curation-settings.test.tsx src/app/library-*.test.tsx src/app/settings.test.tsx src/app/routes/settings-sections.test.ts src/app/plugins-settings.test.tsx src/app/<新的 matches 测试>.test.tsx
mise exec -- npx playwright test e2e/curation.spec.ts e2e/library.spec.ts e2e/plugins.spec.ts e2e/responsive.spec.ts e2e/a11y.spec.ts
```

## 收尾（父任务）

1. [ ] 真机验收（生产只读或合入后部署）：按 AC1–AC11 逐页核对截图，宽屏 1440 与窄屏 800；数据用真实目录（见验收记忆）。
2. [x] `frontend/DESIGN.md`、`DESIGN-components.md`、`.trellis/spec/frontend` 更新（design 第 5 节）。
3. [ ] 发布说明写明“部署后做一次完整重扫，字段问题才会显示各值曲目数”。
4. [ ] 合并后清理任务分支与 worktree。
