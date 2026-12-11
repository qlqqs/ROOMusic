# 设计

## 数据

- 迁移 0186（0185 已被进行中的 local-scope-keys-index 任务占用）：`curation_settings` 加 `max_output_tokens bigint NULL CHECK (max_output_tokens BETWEEN 1 AND 1000000000000)`；NULL 表示不限。回退删列。存量为 NULL，行为不变。
- 同步诊断样本版本号与依赖门禁要求的样本（见合入规则）。

## 后端

- `curation.Settings` 增 `MaxOutputTokens *int64`（json `max_output_tokens`，可为 null）；`ModelSettingsPatch` 照 `SetDailyTokenLimit/DailyTokenLimit` 的写法加 `SetMaxOutputTokens/MaxOutputTokens`；HTTP PUT 照 `daily_token_limit` 解析（null 或 1–10¹²）。
- 重新打开搁置项放在 `UpdateModelSettings` 同一事务里：
  - 新 `max_request_tokens` 大于旧值时，现有 `content_too_long` 待定项重开之外，`curation_correction_scopes` 中 `status='shelved' AND last_error='request_budget'` 的行改为 `waiting`，清 `attempts`、`last_error`、`next_attempt_at`。
  - 新 `max_output_tokens` 大于旧值或改为 NULL 时，同样重开 `last_error='output_limit'` 的修正范围。
- 输出上限传递：
  - 调度器 `modelConditions` 读入 `MaxOutputTokens`，与 `budget` 一样随运行参数下发。
  - 修正：`CorrectionText` → `FillTrialRequest` 加 `MaxOutput`；`FillTrialMessages` 在日额度计算后与之取小（0 为不限）。试填 `FillTrialText` 同样。
  - 判断与诊断：`RunParams`/`BackgroundParams` 加 `RequestOutputLimit`；`prepareBackgroundRequest` 在 `DailyOutputBudget` 之后再取小。
- 超长拒收：`CorrectionText` 中 `fillCallError` 得到 `content_too_long` 时，把 `reply.Code` 设为 `request_budget`，复用现有对半拆与搁置逻辑；不再写模型失败。
- 管家工具 `update_curation_settings` 加可选 `max_output_tokens`（可为 null），预览标签“单次最多回复”。
- `context_hint` 文案改为“使用本机模型时，发送与回复之和不要超过模型服务实际加载的上下文长度。”

## 前端

- DTO、解码器（`d.nullable(d.integer({min:1,max:1e12}))`）、PUT 请求类型加字段。
- `curation-model-section.tsx` 的 `ModelForm` 用一张标题为“上下文长度”的卡片收纳“单次最多发送”和“单次最多回复”；回复一项的“不限”交互与每日上限一致；摘要描述 `curationModelSummary` 视需要带上回复上限。卡片的具体样式先出截图给 qlqq 看。
- 文案（中英）：卡片标题“上下文长度”，说明接后端的本机模型提示；“单次最多回复”说明“一次回复最多生成的 token 数。”

## 兼容与回滚

- 新列可空、默认不限，存量实例升级后请求不变；回退迁移删列，代码回滚即恢复原行为。
- R2 改变了修正遇上游超长拒收时的结果：从“整个模型停下”改为“拆批、单项搁置”，属缺陷修复。

## 合入前的连带登记（由测试代理完成）

- 新列名含 `token`：在 `steward_reader_integration_test.go` 放行表或 `steward_reader.go` 屏蔽表登记，跑 `^TestPostgreSQLStewardReader$`。
- `migrations_rollback_integration_test.go` 补 `rollbackFixtures[186]`，跑 `^TestPostgreSQLMigrationRollbackRoundTrip$`。
- 写死迁移号的样本：`grep -rln migration_version backend/internal/app/testdata/api-samples`，含 inbox 报告样本与 `system/backup-restore-preview-newer-version.json`（当前迁移号 + 1）。
- 设置响应样本加 `max_output_tokens`。
