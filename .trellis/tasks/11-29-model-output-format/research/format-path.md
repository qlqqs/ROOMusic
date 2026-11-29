# 输出格式与修复回合：代码路径（2026-11-29 调研）

行号相对 `backend/internal/`，基线 main `0c237112`。

## 强制工具调用
- 三种协议已有 `ForceTool`：Chat `steward/provider/openai.go:103-106`、Responses `responses.go:83-86`、Messages `messages.go:133-135`（`ForceTool` 时不开 thinking）。
- 降级：上游拒绝强制选择时 `compatibility.go:150` 记入 `automaticTools`，`withAutomaticTool`（`:43-49`）改 `tool_choice:auto` 并在 system 末尾要求必须调用。
- 先例：`steward/runtime/review.go:365-430` 单次强制 `submit_review` + `tool.ValidateInput` 本地复核。
- `FillTrialText`（`steward/httpapi/background.go:237-296`）：`:239` `curationConfig(needsTools=false)`；`:287-288` 收到工具调用返回 `ErrFillToolReply`；要改成收指定工具的参数，跳过 `EventOpaque`，`FinishToolCalls` 与 `FinishNormal` 都接受。参数 `{"items":[...]}` 可直接交 `modelItemRows`（`app/curation_model.go:216-241`）。
- `strict`：Responses 写死 false（`responses.go:66`）；Chat 没有该键（`openai.go:89-97`）；Messages 编码 `ToolDefinition` 结构体（`messages.go:115-121`，`types.go:105` 无 strict）。可加 `Strict bool json:"-"`，三处显式写；仿照 `unsupportedEfforts`（`compatibility.go:18`）在 `adjust`（`:145-166`）加被拒降级。未识别的 400 会走 `request_rejected` → configuration，整理暂停（`curation/model/correction.go:66-71`）。
- 截断归 `FinishOutputLimit` → `ErrFillOutputLimit` → 批次减半（`openai.go:242`、`responses.go:158-169,213-219`、`messages.go:210-211,333-338`）。

## Schema
- 输入：`fillModelInput`（`app/fill_trial.go:47-52`）、`FillRelease`、`FillFile`（`curation/fill_input.go:18-54`）；短编号每个 item 内从 1 起（`fill_trial.go:183-208`）。
- 可按 item 生成 anyOf 分支，`item_id`、`digest` 单值 enum，target、field、file_id、directory_id 枚举；出处四种形式加角色出处各为独立分支（与 `FillCitation.Valid`，`curation/fill_verify.go:253-264` 一致）。
- 解码器遇出处键为 `null` 或 `""` 判 `invalid_source`（`fill_trial.go:396-398`），所以出处用不带可选键的独立分支。`hints` 用 `DisallowUnknownFields`（`:416-418`）。
- 本地校验器 `steward/tool/schema.go:24-140` 不支持 `const`、`$ref`、`pattern`、`type` 数组；单值写 `enum:[x]`，可空写 `anyOf`。
- Schema 计入请求体积（`steward/provider/client.go:162-185`），超了走 `request_budget`。上游 Schema 规模上限未确认。

## invalid_split 误归类
- 解码：`fill_trial.go:380-383`（parts/joins 类型错误）。核对：`curation/fill_verify.go:516-531`（`findArtistSplit` 失败或 `len(indices)!=count[key]`）、`fill_role_credits.go:68-70`（`validRoleSplit`）。
- `fillFormatError`（`fill_verify.go:312-318`）把五码都当格式错误；`acceptFillFormatErrors`（`:321-328`，调用点 `:309`、`fill_role_credits.go:74`）改为通过且无差异。
- 生产实例：Nelsons 的 `ALBUMARTIST` 是多值标签（44 个文件各两条值 `Wiener Philharmoniker`、`Andris Nelsons`），扫描显示连成 `Wiener Philharmoniker / Andris Nelsons`。模型两行出处相同文件、相同标签，各引一条值。`findArtistSplit`（`fill_verify.go:829-859`）要求一条值里包含全部引文，多值标签永远失败。

## 修复回合接入
- 现流程：`correctionBatch` → `CorrectionText`（`curation/model/correction.go:57`）→ 逐 item `CompleteCorrection`（`:95`）→ 写事务里 `CheckFillAnswers`（`correction_write.go:164`）→ `storeCheckedCorrection`（`:181-279`）；0136 的 `format_retried` 整范围重做在 `:254-258`。
- 建议在 `CorrectionText`（`app/fill_trial.go:608-660`）内：`bindFillAnswers` 后先核对一遍，收集出错行（艺人拆分按同一目标同一字段整组），第二轮消息为首轮输入、上一轮回答、错因；`FillTrialText` 需要接收多轮消息的变体。
- 预算：每次调用单独检查 `max_request_tokens`（`background.go:249-255`）；日余量只在首轮前算（`correction.go:53-56`），第二轮要减去首轮用量；`AddModelUsage`（`:58-61`）记两轮之和。

## 关注项
- 现行 `catalog_refresh_attention` 在 `migrations/0134_remove_mismatch_attention.sql`，`rejected` CTE（`:34-44`）按 `accepted='false'` 产出 `model_rejected`，SQL 不用改。
- 要改的位置：`fill_verify.go:312-318`、`:309`、`fill_role_credits.go:69,74`、`correction_write.go:70,254-258`、`correction_reverify.go:92`；相关测试 `curation/fill_verify_test.go:108,261`、`app/curation_correction_format_retry_integration_test.go`、`app/curation_correction_reverify_integration_test.go`、`app/curation_role_credits_integration_test.go:165`、`platform/postgres/correction_format_retry_migration_integration_test.go`。
