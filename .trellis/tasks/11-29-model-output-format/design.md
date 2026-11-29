# 技术设计：模型修正输出格式保证

需求见同目录 `prd.md`，代码路径见 `research/format-path.md`。行号相对 `backend/internal/`，以 main `0c237112` 为准。

## R1 工具调用交答案

### 请求
- `FillTrialText`（`steward/httpapi/background.go:237`）新增一个变体，接收多轮消息和工具定义。原接口保留给试填报告。
- `curationConfig` 继续用 `needsTools=false`，不挡住不支持工具的配置。是否带工具，由配置的工具能力决定：
  - 支持时，请求带 `Tools:[submit_corrections]` 和 `ForceTool:"submit_corrections"`；
  - 不支持时，不带工具，走原文本路径。
- 收流：
  - 收到 `submit_corrections` 的调用时，取 `ToolCall.Arguments` 作为答案；名字不对或第二次调用，返回 `ErrFillToolReply`；
  - 跳过 `EventOpaque`；`FinishToolCalls`、`FinishNormal` 都接受；
  - 降级后模型若只给文本，把文本交给 `modelItemRows`。

### Schema
- 新函数 `fillAnswerSchema(items []fillModelInput) json.RawMessage`，放在 `app/fill_trial.go` 旁。
- 顶层是 `{"items": array of anyOf(每个 item 一支)}`。
- 每个 item 分支：
  - `item_id`、`digest` 用 `enum:[x]`；
  - `fields` 是 anyOf 普通行、角色行；
  - `hints` 只含 `release_id`、`origin`（枚举 local）、`title`、`artist`，后两个允许空串。
- 普通行：
  - `target` 枚举本 item 的 r、f、d 编号；
  - `field` 枚举 `curation` 已有的可填字段；
  - `value` 为字符串；
  - `source` 是五个独立分支：标签、旧编码标签、文件路径、CUE 路径、目录路径，各自只列必需键。
- 角色行：
  - `target` 枚举 f 编号；
  - `field` 枚举角色字段；
  - `parts`、`joins` 是字符串数组；
  - `source` 含 `file_id`、`tag`、`occurrence_index`、`quote`。
- 所有对象 `additionalProperties:false`，全部属性 `required`。只用本地校验器 `steward/tool/schema.go` 支持的关键字：不用 `const`、`$ref`、`pattern`、`type` 数组。
- 枚举只到编号和字段名，`tag`、`segment` 不枚举，由核对器管，以免 Schema 过大。Schema 计入请求体积，超了照旧走 `request_budget` 拆批。
- 本地先 `tool.ValidateInput`。不通过的行照旧走解码错误码，进入 R3。

### 严格模式
- `provider.ToolDefinition` 加 `Strict bool`（`json:"-"`）。三个编码器显式写出：
  - Responses：`strict`；
  - Chat：`function.strict`；
  - Messages：工具上的 `strict`。
- `compatibility.go` 仿照 `unsupportedEfforts` 新增运行期缓存 `unsupportedStrict`：`adjust` 识别严格模式被拒，或带严格模式的工具请求出现 400、422 时，去掉严格模式重试一次并记住。
  - 不把这类失败变成 `request_rejected`，否则整理会暂停（`curation/model/correction.go:66-71`）。
- 日志：首次判定严格模式可用或不可用时记一条事件（`curation.model.strict_schema`，带端点域名，不带密钥）。

## R2 提示词

- `fillTrialPrompt` 删去 JSON 结构与出处键的文字描述（第 26-27 行的格式部分、第 30 行角色行的键名示例），改为“调用 submit_corrections 提交，字段含义见参数说明”。
- 内容规则全部保留：可引用的来源、允许的删减、拆分连接词等。
- 文本路径（不支持工具时）仍需要格式描述，所以拆成两段常量：
  - 内容规则：两条路径共用；
  - 文本格式说明：只给文本路径。
- 测试 `TestFillTrialPromptMatchesCorrectionEvidenceRules` 跟着调整。

## R3 定向修复一次

- 位置：`backgroundLauncher.CorrectionText`（`app/fill_trial.go:608-660`）。首轮 `bindFillAnswers` 后，对每个 item 调用 `curation.CheckFillAnswers`，收集不通过的行：
  - 格式错误码；
  - 核对拒绝（含新码 `split_mismatch`）；
  - 艺人拆分按同一目标同一字段整组收集。
- 有待修行，且请求与日余量足够时，发第二轮：
  - 消息依次是首轮用户输入、首轮回答（工具调用加工具结果，或助手文本）、错因说明；
  - 错因说明列出每行的 target、field、原值和原因码对应的中文解释，要求只重交这些行，改不了就省略；
  - 第二轮用同一 Schema 与工具。
- 合并：第二轮返回的行替换对应的待修行（整组替换），没返回的待修行保留首轮结果。最终在写事务里仍由 `CheckFillAnswers` 复核，这是权威结果。
- 预算：第二轮前用首轮实际用量更新日余量；`reply.Input`、`reply.Output` 记两轮之和。
- 结果里标记“已经过修复轮”：范围结果每行加 `repaired: true|false`，或范围加一列，由实现选择。重新核对靠它判断要不要请求重做。

## R4 修后仍错先写入、标待核实（覆盖原设计）

- 修复轮后仍不通过、且能解出 target、field、value 的行：`correctionWrites` 照常产出写入，结果行带 `unverified:true` 与原拒绝原因。
- 写入的修正值行记 `unverified`（`curation_correction_values` 新列，迁移 0137 一并加），识别证据构造（`catalog/curation_evidence.go` 读模型层处）跳过 `unverified` 的值；管家确认后清除标记。
- 关注项：`catalog_refresh_attention` 新增 `model_unverified` 种类（迁移 0137 重建函数），basis 带原拒绝原因与引文；前端 `governance/labels.ts`、`issue-text.ts` 加文案；管家 `admin-queues.md` 与 `apitools/preview.go` 加类别，处理动作复用现有的字段改正与修正撤回。
- 解不出值的行仍 `accepted=false` 进 `model_rejected`。

### 原 R4 中仍保留的部分

- 删除 `acceptFillFormatErrors`。格式错误和核对拒绝一样是 `accepted=false`，`0134` 的 `rejected` CTE 自然产出 `model_rejected`。
- `correction_write.go:254-258` 的格式重做触发去掉。`format_retried` 列由迁移 0137 删除（带 down，恢复列与默认值）。
- `correction_reverify.go:92` 恢复 `DecodeError` 的条件改为原因码属于解码错误。
- 重新核对：已存结果含格式错误、且未经过修复轮的范围，请求一次重做（沿用 `redo_requested_at`），由模型工作者走首轮加修复轮；其余照旧只核对、不调用模型。

## R5 拆开误归类

- `fill_verify.go:516-531` 与 `fill_role_credits.go:68-70` 的核对阶段失败改为 `split_mismatch`。
- `fillFormatError` 只保留解码阶段的码。前端 `governance/labels.ts` 与 `issue-text.ts` 为 `split_mismatch` 加中文说明（主代理做）。

## R6 多值标签拆分

- `findArtistSplit`（`fill_verify.go:829-859`）：当 `raw` 有多条值、每行引文各等于其中一整条、行数等于值数且顺序一致时，返回一个连接词为空的拆分。
  - 写入时按多值署名处理，与扫描已存的多人按集合比较 `Different`。
- 复用现有 `scannedFillArtists` 的集合比较，不新增写入路径。

## 版本与部署

- `FillVerifyVersion` 4 → 5（在匹配误判任务之后）。迁移 0137 删除 `format_retried`。
- 部署后：重新核对时，带格式错误、没经过修复轮的范围各重做一次（各调用一次模型）。其余范围只重新核对。
- 回滚：0137 带 down；镜像回到上一版。
