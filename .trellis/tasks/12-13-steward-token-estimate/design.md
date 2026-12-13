# 设计

## 1. 估算（R1）

- 只改 `backend/internal/steward/provider/client.go` `RequestTokens` 的计数部分；编码请求体、去图片、每图 1600 不变。
- 按字符类累计后取整：ASCII 字母按每 4 个 1 个，数字每个 1 个，每段字母数字串另加约 0.2（覆盖分词边界），ASCII 标点 0.5，空格与换行 0.3，中日韩（含全角、中文标点）1，其余非 ASCII 1。长随机串（同一段内字母数字超过约 16 个且大小写/数字混杂）按每 2 个 1 个计。具体系数由实现方用 `research/calibration/fit2.py` 与 `rows.json` 复核后定，满足 PRD AC1 的上下界。
- 测试：把 `rows.json` 精简为测试夹具（`provider/testdata/token_calibration.json`：每条样本原文太大就只保留字符类计数，计数函数要能直接吃计数）——更简单的做法是把计数拆为 `countClasses(text) classes` 和 `classes.tokens()`，夹具存计数与各分词器最大值，测试只测 `tokens()` 的比例；另加几条原文短样本测 `countClasses`。
- 所有调用方不改；依赖精确估算值的现有测试按新值更新（`runtime/context_recovery_test.go`、`runtime/model_limits_test.go`、`app/fill_trial*_test.go`、`httpapi/fill_trial_integration_test.go` 用的是相对值，应不受影响，跑定向用例确认）。

## 2. 首轮容量不足（R2）

- `runtime/context_budget.go` `fitConversationBudget`：超限且 `outcome` 为 `no_range`（没有可精简历史）时，再算一次“只含系统说明、工具和当前用户输入”的请求大小 `base`（复用 `projectConversation` 或直接对 `request` 去掉历史后 `RequestTokens`）。`base > limit` 且 `ModelContextWindow > 0` 时返回 `RunEnd{Reason: EndContextTooSmall}`，说明：

  `模型上下文长度为 {窗口} token，管家至少需要约 {所需} token。请调大模型服务的上下文长度，或换用上下文更大的模型。`

  所需 = `base + min(8192, base/7)` 向上取整到 1024 的倍数（与预算公式反推一致：窗口 − 预留 ≥ base）。英文同义，走 `i18n.T`。
- 新结束原因 `context_too_small`：`runtime` 的 `EndReason` 常量、`apicontract` 若有枚举同步、前端 `decoders.ts` `endReasons`、`run-ended.tsx` 新标题“模型上下文不够”（英文 “Model context too small”）。不入库约束（迁移里没有 `context_limit` 约束）。
- 接口样本：新增 `steward/event-context-too-small.json`；`event-context-limit.json` 不变。

## 3. 首轮所需大小（R3）

- `runtime.Runner` 新增导出方法 `EstimateFirstTurn(ctx, p RunParams) (int64, error)`：与对话首步同一提示（`mainRequest(p, 对话模式, …)`、`modelTools(ListContext)`）、空白用户输入估算，返回按 §2 公式算出的“所需窗口”。
- `steward/httpapi/settings.go` `settingsResponse` 新增 `required_context`（整数，未配置协议时省略）：用 `h.runner` 按当前用户、保存的协议与端点计算。仅在 GET 设置和探测成功响应里返回。
- 前端 `probe-result.tsx`：`FactList` 增加“上下文长度”一行，值取 `probe_result.models` 中与 `settings.model` 同名项的 `context_length`（格式化为 `32,768 token`）；有值且小于 `required_context` 时该值标 `styles.bad`，下方 `styles.note`：“管家至少需要约 {所需} token 的上下文。请调大模型服务的上下文长度，或换用其他模型。”没有 `context_length` 时不显示该行。

## 4. 整理封顶（R4、R5、R6）

- 窗口来源：`steward/httpapi/background.go` 新增导出 `BackgroundContextWindow(ctx, actor, override) (int64, error)`，读开启者设置、`selectedBackgroundModel` 选出整理模型，查探测结果 `models` 中同名项的 `ContextLength`（协议不一致或缺失返回 0），复用 `events.go` `conversationModelCapabilities` 的查找逻辑（抽成共用函数，不复制）。
- 实际上限：`curation` 侧新增纯函数 `EffectiveRequestBudget(setting, window, replyLimit int64) (budget int64, capped bool)`：窗口为 0 → `setting`；否则 `min(setting, window − reply)`，`reply` = 单次最多回复，未设时 `min(8192, max(1, window/8))`。
- `curation/model/status.go` `modelConditions`：取得窗口后设置 `p.budget` 为实际上限，并记录 `p.window`。`ModelProgress` 新增 `context_window`（可空）与 `request_budget`（实际单次上限）。`ContextHint` 在封顶时改为：`模型上下文 {窗口} token，单次实际最多发送 {上限} token。`；未封顶保持原文。
- 后台诊断 `app/steward_diagnosis.go:116` 的 `RequestBudget` 同样走 `EffectiveRequestBudget`。
- 停项（R6）：`Writer.StopLongInputs(ctx, config, budget, items)` 的并发校验当前比较设置值（`max_request_tokens`），封顶后传入的是实际上限，二者不等会永远不停。改为传入快照 `{setting, window}`：事务内重读 `max_request_tokens` 与 `setting` 相同才停；窗口不进配置键（`background.go:87` 的 `configKey` 不含探测窗口），所以调用前由调度器在同一轮里重取窗口，与快照不同则放弃本次停项、下一轮按新上限重判。停项原因改为 `内容超过单次发送上限（{上限} token）` / `The content exceeds the per-request limit ({上限} tokens).`。
- 前端 `curation-model-section.tsx`：“上下文长度”一行的说明用后端 `context_hint`（已是此结构，无需新组件）；若要在数值处显示实际上限，用 `request_budget` 与“单次最多发送”输入框旁的单位行显示“实际 {上限}”。最终样式出截图给 qlqq 看。

## 5. 兼容

- 新字段都是新增可选字段，旧前端忽略；同一镜像前后端同步发布。
- 估算变小会让整理批次变大、历史摘要触发更晚；上界仍高于实测分词器，端点拒收时已有重试路径（`fitConversationAfterOverflow`、后台 `content_too_long` 停项）。
- 回滚：单独回退本任务提交即可，无迁移。
