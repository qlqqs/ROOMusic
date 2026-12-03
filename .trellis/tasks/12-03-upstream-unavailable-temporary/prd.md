# 上游临时不可用不再暂停整理模型

## Goal

上游模型服务在流式输出中途出错时，后台整理按临时错误退避后自动恢复，不再当成配置错误、暂停整个模型段等人工点“重试”。

## 背景

- 12-03 两次抽样重新修正（各 20 个范围），模型段各被暂停一次：
  - `curation_model_state` 记为 `pause_kind=configuration`，`reason_detail="Upstream service temporarily unavailable"`，`retry_at` 为空；
  - 只能在界面点“重试”（`POST /api/v1/admin/curation/model/retry`）恢复，恢复后正常跑完。
- 链路：
  - 上游先返回 HTTP 200 开始 SSE 流，失败时在流里发错误帧：`error` 事件、带 `error` 的数据帧，或 Responses 的 `response.failed`。
  - 这几处都调 `responseFailure`，状态码为 200 或 0：
    - `backend/internal/steward/provider/stream.go:82`
    - `responses.go:173`、`responses.go:175`
    - `messages.go:231`
  - `responseFailure` 只认一份已知错误码清单，作临时错误（`errors.go:156`：`overloaded_error`、`server_error` 等）。
  - 不在清单里的，`BackgroundClass()` 落到 `request_rejected`（`errors.go:187-194`）。`backend/internal/app/fill_trial.go:255` 只对 5xx 的 `request_rejected` 当临时处理。
  - 修正调度再把 `request_rejected` 改记为 `configuration`（`backend/internal/curation/model/correction.go:71`），整个模型段停住，不设重试时间。
- `temporary` 的现有处置：暂停模型段，带退避时间（`retry_at`），到点自动恢复。
- `provider` 包管家也在用；`BackgroundClass()` 只影响后台调度的处置，不影响管家前台对话的报错展示。

## Requirements

- R1 SSE 流内的错误帧，在 `responseFailure` 未判出类别时，`BackgroundClass()` 返回 `temporary`。
  - 涉及位置：`stream.go:82`、`responses.go:173/175`、`messages.go:231`。
  - 不变的部分：已判出的类别照旧，包括额度不足 `provider_quota`、输入过长 `content_too_long`、鉴权或模型不存在 `configuration`，以及已有的临时错误码；`Kind` 已判为鉴权或模型不存在的，也仍按配置错误。
- R2 不改的路径：
  - 非流式的错误响应，按 HTTP 状态和错误码分类；
  - HTTP 200 但正文是裸 JSON 错误页、不是 SSE 的情况（`stream.go:152`）；
  - 修正调度里 `request_rejected` 转配置错误的规则。
- R3 规范同步：`.trellis/spec/backend/curation-contracts.md` 中模型错误分类一段补一句：流内错误按临时处理。

## Acceptance Criteria

- [ ] AC1（R1）单测：Responses 的 `error` 事件、`response.failed`、带 `error` 的数据帧，以及 Messages 的 `error` 事件，内容为 `{"message":"Upstream service temporarily unavailable","code":"upstream_error"}` 或未知错误码时，`BackgroundClass()` 都是 `temporary`。
- [ ] AC2（R1）单测：流内错误帧为额度不足、输入过长、鉴权错误、模型不存在时，类别保持原样，不被改成 `temporary`。
- [ ] AC3（R2）既有分类单测不变：非流式 400 未知错误仍为 `request_rejected`；HTTP 200 的裸 JSON 错误页行为不变。
- [ ] AC4 后台修正链路：模型替身在流内返回上述错误后，模型段暂停类型为 `temporary` 且带 `retry_at`，不是 `configuration`。用单测或定向集成用例覆盖。
- [ ] AC5 合入门禁：依赖门禁、`go build ./...`，以及 `internal/steward/provider`、`internal/app`、`internal/curation/model` 的整包单测通过。

## Out of Scope

- 不改修正写入、填空作答等整理逻辑。
- 不改界面，不改管家前台的错误展示。
- 不改退避时长和重试上限。

## 决策记录

- 2026-12-03，路线：人工选择；选择人：用户（qlqq）。流内错误帧在未判出类别时一律按临时错误处理（推荐项）。
- 2026-12-03 用户批准规划，进入实现。
- 主代理决定：HTTP 200 但正文是裸 JSON 错误页、不是 SSE 的情况不在本次范围内。这类可能是代理层的请求错误，保持现状更稳妥。
