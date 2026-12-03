# 整理模型修正请求加提示缓存键并记录命中

## 目标

让模型修正请求能用上上游的提示缓存，并把命中缓存的 token 数记进日志。部署后实测命中情况，再决定要不要改后续消息的结构（用户 2026-12-03 选“先加键并记录命中再定”）。

## 背景（已查实）

- 结果层已有复用：范围按目录记 `source_digest` 与成员发行，摘要和成员都没变时不重调模型（`backend/internal/curation/correction_scopes.go:62`）。本任务不改这层。
- 修正请求不带缓存键：`backend/internal/steward/httpapi/background.go:296` 构造 `provider.Request` 时没有设置 `PromptCacheKey`。规范 `steward-runtime-contracts.md:865` 写明“后台单次调用不带”。
- 后续消息会改系统提示词：`backend/internal/app/fill_trial_repair.go:114-115` 给 `System` 追加“首轮已结束……”，并换掉 `TextFormat`；工具 Schema 也换成后续 Schema（`:111-113`）。所以首轮输入接不上缓存，只有开头约 2K token 的固定提示词（`fillTrialPrompt` 3818 字节）可复用。
- 生产整理模型走 Responses 协议、`gpt-6.2-astra`。对 Responses 和 Chat 协议来说，缓存键只是路由提示，不额外收费。对 Messages 协议，带键会给最后一条消息加 `cache_control`，写入按 1.25 倍计价（`provider/messages.go:129`）；而后续消息换了工具定义，这份缓存读不到。
- 用量只累计输入和输出（`app/fill_trial.go:688`、`curation/model/correction.go:62`），不记缓存读取；provider 已解析 `CachedInputTokens`（Responses `cached_tokens`、Chat `prompt_tokens_details.cached_tokens`、Messages `cache_read_input_tokens`）。

## 需求

- R1：首轮和后续修正请求在 Responses 与 Chat Completions 协议下带固定缓存键 `curation-correction`。Messages 协议不带键（避免 1.25 倍写入费用），`system` 仍按现有规则标记。只读试填报告（`FillTrialText`）不带键。上游拒绝该参数时，沿用现有的去字段重试与记忆。
- R2：后续消息的系统提示词和文本格式说明与首轮保持一致。“首轮已结束，仅提交最后一条消息要求的部分”以及后续答复的格式说明，改放进最后一条用户消息的开头。工具 Schema 仍按后续需要替换（结构改动留待实测后再定）。
- R3：每批修正结束时记一条结构化日志 `curation.correction.usage`，字段包括：`calls`（实际发出的调用次数：1 或 2）、`input_tokens`、`output_tokens`、`cached_input_tokens`、`cache_write_tokens`、`items`（范围数）。缓存读写数，端点没给就记 0。日额度和用量统计口径不变。
- R4：同步规范 `steward-runtime-contracts.md` 的提示缓存段，以及 `curation-contracts.md` 的修正段（缓存键、后续说明的位置、用量日志）。

## 验收

- AC1：单测验证以下几点。
  - Responses / Chat 协议下，首轮和后续请求体都带 `prompt_cache_key=curation-correction`；Messages 协议下不带键，最后一条消息不加 `cache_control`；试填报告不带键。
  - 后续请求的 `System` 与首轮相同。
  - “首轮已结束”的说明出现在最后一条用户消息里。
- AC2：单测验证 `curation.correction.usage` 日志会把两次调用的缓存读取累加起来；端点没给用量时缓存读写记 0。
- AC3：合入前跑依赖门禁，以及改动包的整包单测。
- AC4（部署后，需用户届时授权）：对约 5 个范围手动“重试修正”，从日志读出首轮和后续请求的 `cached_input_tokens`，汇报给用户，用来决定要不要改结构。

## 不做

- 不改后续消息的工具 Schema 结构，不改为文字 JSON 作答。
- 不改结果层的摘要复用，不加数据库迁移，不改日额度口径，不改前端。

## 决定记录

- 路线：用户选择（AskUserQuestion，2026-12-03）——“先加键并记录命中再定”。
- 缓存键用固定值：修正批次受并发槽位（`ModelConcurrency`）限制，每批以分钟计，固定键能让各批共享固定提示词前缀，不会超过上游单键速率。
- 计划批准：用户 2026-12-03 选择“批准，开始实现”。

## 实测结果（AC4，2026-12-03 11:42–11:44，生产 local-9a92ee30，Responses / gpt-6.2-astra）

对 5 个单发行范围手动重试修正，`curation.correction.usage` 如下：

| 时间 | 调用 | 输入 | 输出 | 命中缓存 |
|---|---|---|---|---|
| 11:42:09 | 1 | 10807 | 508 | 0 |
| 11:42:20 | 1 | 20304 | 894 | 0 |
| 11:42:44 | 1 | 4759 | 993 | 0 |
| 11:43:14 | 1 | 14633 | 2724 | 0 |
| 11:44:29 | 2 | 49531 | 7321 | 22528 |

- 带后续消息的那批：两轮合计输入 49531，其中 22528 命中缓存。按首轮输入约 2.25 万估算，后续消息基本复用了首轮的全部输入，换答复格式没有挡住缓存。所以不需要再改后续消息的结构。
- 只调一次的批次：命中 0，各批之间没有复用开头的固定提示词，与预期一致（每批的 Schema 不同）。
