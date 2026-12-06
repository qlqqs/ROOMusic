# 执行计划

## 分工与分支

- 任务分支 `feat/missing-cover-steward`，从本地 main 建 Orca 工作目录（带 `--name`、`--base-branch main`）。
- 后端实现：Codex `gpt-6.2-astra`（high）。这次涉及跨模块的迁移、对账函数、操作和管家接口。
- 后端测试：另派 Codex `gpt-6.2-sol`（high），在实现完成后进行。实现代理不写新测试。
- 前端、管家技能和工具描述：主代理负责。
- 用 Orca 编排：实现 → 测试，前端与后端测试并行（前端依赖接口契约，等实现代理录好样本后开始）。

## 步骤

1. 后端实现（Codex）
   - 迁移 0162：两类 kind、问题键约束、`catalog_refresh_attention` 两段、`curation_work_states` 触发对 artwork subject 放行；编写 down 迁移。
   - artwork 存储引用计数加入 `release_corrections`。
   - 人工层 artwork 校验改为“存储里已存在的键”（D7），报错指向设封面工具。
   - 人工封面服务：附件、上传、外部三种来源；清除；操作记录与撤销；`artwork_retained`。
   - 接口：attachments 列表、PUT/DELETE artwork、artwork/upload（multipart，登记为管家排除项）、external-cover 预取；管家接口目录登记与 `SupportsReviewEvidence`。
   - 新 kind 的后端同步清单（design.md 第 2 节）。
   - 重录受影响的 API 样本，包括出现新 kind 的待处理样本，以及诊断样本的 `migration_version`。
2. 后端测试（Codex）
   - 对账：有附图、无附图、外部补齐未结束、有人工封面、核对后附件变化重新出现。
   - 人工封面：附件路径越界或不属于该专辑时拒绝；上传非图片或超过 16MB 时拒绝，上传后音乐文件夹不变；重扫后人工封面保留且文件不被删；撤销恢复旧封面；清除后回到扫描封面。
   - 无效引用：PATCH corrections 写网址、`{root_id,path}`、不存在的键都被拒绝；写已存在的键仍然通过。
   - external：用 upstreammock 的 coverartarchive 和插件图片。
3. 主代理：管家技能 `admin-queues.md` 与工具描述；前端按已确认的预览实现（原型代码在 `temp/cover-preview/wt`，移植时去掉 localStorage 与事件这些预览用的写法，改接真实接口）；实装后再给用户看截图。
4. 审阅合入：检查改动是否越出范围；跑合入门禁；在生产上用 Jaws 2 验收（部署需用户授权）。

## 验证命令（范围上限）

- `cd backend && mise exec -- go test ./internal/catalog/... ./internal/curation/... ./internal/steward/... ./internal/inbox/... ./internal/library/... -count=1`（改动包整包单测）
- `ROOMUSIC_TEST_RUN='<新增集成用例名前缀>|^TestPostgreSQL.*Attention|^TestPostgreSQL.*Artwork' ./scripts/test-integration.sh`（定向集成）
- `cd backend && mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestStewardAPIRouteCoverage|TestAPISamples.*)$' -count=1`
- 迁移往返：仓库现有的迁移 up/down 用例按名字定向运行
- 前端：`npx vitest run src/test/api-contract.test.ts` 加改动组件的测试，`grep -rln missing_tracks frontend/src` 找出写死期望的测试一起跑；`npm run typecheck`、`npm run lint`

## 风险与回滚点

- `catalog_refresh_attention` 是整体替换的大函数，必须基于 0152 的最新版本修改，不能丢掉其他段。
- 触发器放行 artwork subject 后，对账次数会增加；对账只针对单个发行，可以接受。
- 回滚点：迁移 0162 的 down 迁移；人工封面通过撤销操作回退。
