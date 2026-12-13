# 输入估算校准实测（2026-12-13）

## 来由

另一部署用本地模型（端点报告的上下文约 32k）时，管家第一句话“你是谁？”就报“对话过长，本次回答未完成 / 当前请求超过管家的输入预算”。

## 现状

- 估算函数：`backend/internal/steward/provider/client.go:181` `RequestTokens`。规则：连续 ASCII 字母数字按 4 个算 1 个；其余每个字符按 `(UTF-8 字节数+1)/2` 算，即 ASCII 标点和空格各算 1 个，中文每字算 2 个；图片每张按 1600 算。
- 对话预算：`backend/internal/steward/runtime/run_types.go:108`，窗口已知时为 `窗口 - min(8192, 窗口/8)`，上限 272000；窗口来自探测结果里该模型的 `context_length / max_model_len / max_input_tokens`（`provider/probe.go:330`）。
- 拦截与报错：`backend/internal/steward/runtime/context_budget.go:158` `fitConversationBudget`；首轮没有可精简的历史时走 `default` 分支，文案“当前问题和最近一步需要保留，暂时没有可再精简的历史。”
- 估算还用在：后台整理单次上限与批次（`runtime/run.go:620,644`、`curation/model/scheduler.go:453` `batchFits`）、历史摘要（`runtime/summary.go:114`）、试填（`steward/httpapi/fill_trial.go:89`）。

## 实测方法

- 用 `go test -overlay` 临时挂入测试，按真实 `registerStewardTools` 装配的对话工具表，导出首轮请求体（三种协议 × 管理员/普通成员）和系统提示。
- 另从 `backend/internal/app/testdata/api-samples` 随机取约 300 个接口样本（代表工具结果 JSON）。
- 分词器：tiktoken `o200k_base`，HF `tokenizer.json`：Qwen3、DeepSeek-V3、GLM-4.5、Llama 3.2、Gemma 3、Mistral Small 3.1。Claude 分词器拿不到，未测。
- 脚本与逐样本数据：`research/calibration/measure.py`、`fit2.py`、`rows.json`（字段：现估算、各字符类计数、各分词器 token 数）。

## 结果

首轮请求（估算 / 实际）：

| 请求 | 现估算 | o200k | Qwen3 | Mistral（最大） |
|---|---|---|---|---|
| 管理员 openai，98 个工具 | 54414 | 23564 | 23627 | 27415 |
| 普通成员 openai，47 个工具 | 32428 | 14046 | 14172 | 16278 |

本机生产（gpt-6.2-sol，responses）近 7 天对话首步实际输入 19688～30712，中位 21296，与上表一致。

现估算相对“各分词器最大值”：p50 1.24、最大 2.10，但最小 0.40（数字、长串字母多的样本低估）。

候选规则（相对各分词器最大值的比例）：

| 规则 | min | p1 | p5 | p50 | max | 总量 |
|---|---|---|---|---|---|---|
| 现估算 | 0.40 | 0.67 | 0.84 | 1.24 | 2.10 | 1.54 |
| 字母/4 + 数字×1 + 标点×0.5 + 空白×0.3 + 中日韩×1 + 其他×1 | 0.48 | 0.96 | 0.98 | 1.05 | 1.19 | 1.09 |
| 同上 + 每段字母数字 +0.2 | 0.48 | 1.01 | 1.04 | 1.12 | 1.26 | 1.15 |
| 字母/3 + 数字×1 + 标点×0.5 + 空白×0.3 + 中日韩×1 + 其他×1 | 0.57 | 1.01 | 1.04 | 1.15 | 1.36 | 1.20 |

最低的几个样本是长随机字母串（如外部封面地址、哈希），Mistral 切得很碎。

## 工具占用

管理员 98 个工具约 2.3 万 token（o200k）；`search_library` 与 `list_albums` 各带一份 1 万多字符的 `where` 筛选结构，两项合计约占工具的 29%；仅管理员可见的工具约 1.2 万。

## 整理实际用量

本机生产近 14 天整理每步实际输入中位 15878、p90 17798、最大 51801；`curation_settings.max_request_tokens` 为默认 272000。
