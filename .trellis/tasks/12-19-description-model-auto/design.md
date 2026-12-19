# 模型补全改为自动运行：技术设计

文件锚点以 2026-12-19 main（c204fabf）为准。实现前先读：
- `.trellis/spec/backend/curation-contracts.md`：6.5 节，以及模型调度相关的第 6 章；
- `.trellis/spec/backend/database-guidelines.md`；
- `.trellis/spec/backend/steward-web-contracts.md`。

## 1. 数据：直接改 0190

0190 只在 main 上，没进任何 `vX.Y.Z` 标签（database-guidelines 第 6 条允许修改）。
- **0190 up：**
  - 删掉 `curation_web_generation_seq` 和 `curation_description_model_queue` 的建表、setval 与初始行。
  - 待定项 kind 约束里的 `release_description` / `artist_description` 保留。
- **0190 down：** 同步删掉对应的 DROP。
- **认人队列（`artist_web_queue.go:111`）恢复 0190 之前的代次分配：** 没有待处理项时 `gen++`。查询里已加的 `kind='artist_identity'` 过滤保留。
- 已在开发库上应用过旧 0190 的，需要重建库；迁移执行器不校验内容。

## 2. 待定项：自动通道

模型补全项走和识别、核对一样的自动通道，不再借用 `artist_web_*` 列。
- `artist_web_generation`、`artist_web_priority`、`artist_web_actor`、`artist_web_suspended` 对 description kind 一律为空或默认值。凡是按这些列区分模型补全的 SQL 和 Go 代码，都改成按 kind 判断。
- **调度：**
  - `model/queue.go` 的 `NextModelKind` 顺序改为：本地、识别、核对、修正、模型补全、重判。
  - `status.go` 的 `allows(DescriptionModel)` 改为三条同时满足：
    - `CorrectionEnabled && !CorrectionPaused`；
    - 联网搜索源可用；
    - 与 Correction 相同的总条件。
  - 每个会话只领一项，与现在相同。BatchSize 对 DescriptionModel 固定为 1。
- **actor：**
  - 与其他自动任务一样，用 `settings.EnabledBy`；`BeforeModelKind` 走自动分支，不再走 web 分支。
  - `ReadyWebActor` 恢复为只处理认人队列；手动路径（`ArtistWebActor`）只处理 ArtistWeb。
- **写入核对：** `model_run.go` 的 `checkClaimedTarget` 去掉 description kind 对 `artist_web_actor` 的要求，按普通自动项核对领取关系。
- **`modelKindSQL` 与 `modelQueueFromSQL`：**
  - description kind 直接归为 `description_model`；
  - 就绪条件不再查队列表，只要求目标仍在（发行可见、艺人存在）；
  - 不要求 `curation_stable_releases`，因为候选本身已要求程序队列 done。
- **`pending_items.go` 的排序：** description 不再用 `artist_web_priority`。发行先于艺人，组内按 `created_at`、`id`。

## 3. 自动登记

候选判定沿用 `descriptionPage`（`description_model_candidates.go`）。
- **触发点：** 程序队列把 `album_description` 或 `artist_media` 工作状态写成 `done` 且 `NOT needs_work` 时，在同一事务里对该目标调用 `descriptionPage`；有候选就 `UpsertPendingItem`，状态 `waiting_model`。
  - 已有同 digest 的 shelved 项不重开；
  - 已有 open 项且 digest 变化时，按 `UpsertPendingItem` 现有规则处理。
- **补登存量：** 调度器启动后、整理可用时，分页补登已有 done 状态、还没有 open 或 shelved 项的目标，每页 200。用一个进程内标志，只跑一次；`ON CONFLICT` 或已有项检查保证幂等。
  - 也可以选择每次程序队列空闲时补登。实现者二选一，在报告里说明选了哪个、为什么。
  - 不加新表，不加迁移。
- **不再符合候选时：**
  - 领取前的 `CheckDescriptionInput` 已会把项标成 `input_changed` 结清，保留。
  - 介绍被别的来源写入、被屏蔽等情况都走这条。

## 4. 额度

- **删除常量：**
  - `DescriptionModelCallLimit`、`DescriptionModelTokenLimit`、`DescriptionModelRunCallLimit`、`DescriptionModelRunTokenLimit`；
  - `webLimits` 里的 description 分支；
  - `DescriptionBudget`、`StopDescriptionAtLimit`、`runLimitReached`；
  - `addWebUsage` 对队列表的累计。
- `runBatch` 里 description 不再设置 `RemainingItemBudget`、`ChargeEstimatedUsage`、`OnToolCalls` 的额度判断。用量照常经 `RecordItemUsage` 记入每日用量。`item_tokens` 和 `item_tool_calls` 可以继续累计作为记录，但不参与判断。
- **`kind.Web()`：** 现在用来同时表示“需要联网工具”和“有单项额度”，拆成两个含义：
  - 联网工具集：ArtistWeb 和 DescriptionModel 都有；
  - 单项额度：只有 ArtistWeb。
- **首条消息：** `model_question.go:39` 去掉 `remaining`。提示词由主代理修改，实现者不改 `descriptionModelPrompt`。
- **防失控：** 只保留 StepLimit 25。

## 5. 接口、管家与后台队列

- **删除：**
  - `httpapi/description_model.go` 和它的路由；
  - `DescriptionModelStatus`、`DescriptionModelQueueStatus`、`StartDescriptionModel`、`StopDescriptionModel`、`FinishDescriptionModel`、`DescriptionModelQueue`、`DescriptionModel`、`ReadyWebActor` 里的 description 部分；
  - `model/status.go` 的 `DescriptionModelQueue`；
  - `redo_sweep.go:71` 的队列表重置；
  - `steward/apitools/endpoints.go:151-157` 的 7 个工具。
- **管家参照数据：** `stewardtools` 里给模型用的 `submit_description` 保留；管家用的后台工具清单相应更新。
- **后台队列表（`app/background_queues.go`）：** `description_model` 行改用 `modelQueue("description_model", settings, status, counts.Description, settings.CorrectionEnabled, settings.CorrectionPaused, counts.CorrectionPause)`，形式与 correction 行相同。
  - `counts.Description` 是 description kind 的 open 项数，在现有计数查询里加一列。
  - 也删掉 `webQueue` 辅助函数里只为 description 存在的部分；艺人行恢复原来的写法，或保留 `webQueue`，选更清楚的那个。
- **接口样本：**
  - 删除 `api-samples/description-model/`；
  - 重录 `api-samples/background/queues-*.json`；
  - 同步改 `background_page.go` 和诊断样本。

## 6. 前端（主代理负责）

- **删除：**
  - `shared/ui/media-text/model-fill-action.*`；
  - `shared/lib/use-description-model.*`；
  - artists 和 governance 的 description-model 端点、query key 和 hook 里的接入；
  - curation 的 `use-description-model-queue.ts`、decoder、端点，以及 `curation-model-section.tsx` 里的“模型补全”行与文案。
- **保留：** 后台队列表的 `description_model` 行与文案。说明里写明它跟随模型修正。
- **契约测试：** 同步 `api-contract.test.ts` 和 `artist-media-controls.ts`。

## 7. 合同与文档

- `curation-contracts.md` 6.5 节按本设计重写。
- `artist-guidelines.md` 87 行改为“模型补全随模型修正自动运行，页面没有入口”。
- README 中英两处改写：开启模型修正后自动补，不再写“手动启动”。

## 8. 风险

- **自动登记的量：** 大曲库首次补登可能有数千项，靠每日预算控制。用户不想要时，关闭模型修正即可。
- **actor 变化：** 开启者变更时，已领取项按现有自动项规则释放。

## 9. 纠正（2026-12-19）：模型补全自带开关

第 2 节“allows 跟随模型修正”作废，改为模型补全自己的开关：
- **数据：** 0190 给 `curation_settings` 加 `description_enabled boolean NOT NULL DEFAULT false` 和 `description_paused boolean NOT NULL DEFAULT false`，down 同步删除。新装和升级都默认关闭。
- **设置：** `Settings`、`SettingsPatch`、`PUT /admin/curation/settings` 的请求和响应都加这两项。从关闭改为开启时清除暂停，规则与 correction 写在同一处。管家的 `update_curation_settings` 预览标签加上这两项。
- **调度：** `allows(DescriptionModel)` 改为三条同时满足：
  - `DescriptionEnabled && !DescriptionPaused`；
  - `web_search` 可用；
  - 与其他自动任务相同的总条件。
  - 不再看 correction 的开关和 `correctionAutoPaused`。
- **后台队列行：** 改为 `modelQueue("description_model", settings, status, counts.Description, settings.DescriptionEnabled, settings.DescriptionPaused, nil)`。
- **前端：**
  - `LayerRow` 支持 `description`，放在 judgement 之后；
  - 说明写清楚“为没有介绍的艺人和专辑联网写带引用的介绍，需要管家的网页搜索”；
  - 修正层的说明恢复原文。
