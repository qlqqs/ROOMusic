# 单次回复上限与小上下文模型的修正分批

## Goal

让上下文较小的本地模型（llama.cpp、Ollama、vLLM 等，输入和输出共用一个上下文）也能稳定跑后台整理。设置页加一张“上下文长度”卡片，里面填两项：单次最多发送（输入，含义与存量值不变）和新增的单次最多回复（输出）。用户把两项之和控制在模型实际加载的上下文以内。同时修两处缺陷：模型修正遇到上游以超长拒收时拆小批次，而不是让整个模型停下；调高上限后，因太长搁置的修正自动回到队列。

## 背景与现状（2026-12-11 查证）

- 设置 › 后台处理 › 模型里的“单次最多发送”即 `curation_settings.max_request_tokens`，默认 272000，只计输入；每次请求的输出不设上限，只在有日额度或本项额度时按余量收窄（`.trellis/spec/backend/curation-contracts.md:462`）。界面已有本机模型提示 `context_hint`（`backend/internal/curation/model/status.go:106`）。
- 模型修正每轮最多 8 个范围。发送前本地估算超过上限时返回 `request_budget`，按 8→4→2→1 对半拆，不浪费调用；回复截断（`output_limit`）或格式不对也对半拆；单个仍超则搁置（`backend/internal/curation/model/correction.go:96`、`backend/internal/curation/correction_scopes.go:499`）。
- 输出上限的现有落点：修正与试填在 `backend/internal/steward/httpapi/fill_trial.go:100`，判断与诊断在 `backend/internal/steward/runtime/run.go:647` 的 `prepareBackgroundRequest`。
- 生产实测（只读，近十天）：模型判断单次请求输入最小 15,777、中位 15,880、P90 18,654；模型修正的系统提示粗估约 7 千 token，加本批专辑内容和一个提交工具。

## Requirements

- R1 新增设置“单次最多回复”（`max_output_tokens`），默认不限，取值 1–10¹²。设置后，模型修正、模型判断、管家诊断、只读试填的每次后台请求最大输出取它与日额度余量、本项额度余量中的最小者。`max_request_tokens`（单次最多发送）含义和存量值不变。不设单独的上下文数值。
- R2 模型修正请求被上游以超长拒收（`content_too_long`）时，按 `request_budget` 处理：对半拆批，单个范围仍被拒收时只搁置该范围，模型不进入不可用状态。现状是走默认分支记为模型失败（`backend/internal/app/fill_trial.go:641`），`SetModelFailure` 让整个模型不可用、需手动重试（`backend/internal/curation/model_failures.go:152`、`backend/internal/curation/model/status.go:194`）。判断路径已按项失败处理（`backend/internal/curation/model/scheduler.go:731`），不在本任务改动范围。
- R3 调高 `max_request_tokens` 时，因 `request_budget`（含 R2 归入的超长拒收）搁置的修正范围回到等待（现有 `content_too_long` 待定项照旧重开）；调高或清除 `max_output_tokens` 时，因 `output_limit` 搁置的修正范围回到等待。现状只重开 `curation_pending_items` 里 `content_too_long` 的项（`backend/internal/curation/settings.go:223`）。
- R4 界面：设置页模型区用一张标题为“上下文长度”的卡片收纳“单次最多发送”和“单次最多回复”两项；回复一项带“不限”开关，沿用每日上限的交互；本机模型提示改为“使用本机模型时，发送与回复之和不要超过模型服务实际加载的上下文长度”。管家设置工具和契约文档同步新增字段。

## Acceptance Criteria

- [ ] `max_output_tokens` 为 N 时，修正、判断、诊断、试填发出的请求最大输出不超过 N；为空时与现在一致。（R1）
- [ ] 修正批次被上游以超长拒收时拆成两半重试；单个范围仍被拒收时只该范围搁置，模型状态保持可用。（R2）
- [ ] 调高单次最多发送后 `request_budget` 搁置的修正范围回到等待，调高或清除单次最多回复后 `output_limit` 搁置的修正范围回到等待，都会被重新领取。（R3）
- [ ] 设置页“上下文长度”卡片内可设置单次最多发送、设置和清除单次最多回复，校验范围与每日上限一致，提示文字更新；接口与管家工具能读写新字段。（R4）
- [ ] 迁移升级与回退往返通过，存量实例升级后行为不变。

## Out of Scope

- 压低模型判断约 1.6 万 token 的固定开销：本任务只记录测量结果，另行决定。
- 模型判断批次遇上游拒收时的拆批（现已按项失败处理）。
- 用端点探测到的上下文长度自动推算上限。
- Ollama 等服务端自身的上下文设置。

## Decisions

- 2026-12-11 qlqq：三处都修；272000 仍作为输入长度；“上下文长度”只是卡片标题，卡片内填单次最多发送和单次最多回复两项。
- 决定方式：人工选择；2026-12-11 qlqq 确认最终方案，开始实施。
