# 技术设计：模型修正逐格作答、冲突追问与沿用

## 1. 边界

| 层 | 文件 | 改动 |
| --- | --- | --- |
| 输入 | `backend/internal/curation/fill_input.go`、`correction_scopes.go`（`claimCorrection`） | `FillItem` 带上一轮的值（`Previous`），不进首轮模型输入 |
| 提示词与 Schema | `backend/internal/app/fill_trial.go`、`fill_trial_schema.go` | 新增答题卡 `status`，去掉“不确定的字段省略”；追问用的决定 Schema |
| 解码、修复、追问 | `backend/internal/app/fill_trial.go`（`bindFillRows`）、`fill_trial_repair.go` | 校验答题卡；修复与冲突追问合成一条后续消息 |
| 传递 | `backend/internal/curation/model/correction.go`（`CorrectionRow`） | 带出每格的最终处置 |
| 写入 | `backend/internal/curation/correction_write.go`（`CompleteCorrection`、`storeCheckedCorrection`） | 按处置把上一轮的答案并入本轮，再整体核对 |
| 复核 | `backend/internal/curation/correction_reverify.go` | `FillVerifyVersion=7`；从旧操作的修正值重建缺席格，补回 |
| 统计 | `correction_write.go`（`correctionWindow`）、日志 | 拒绝率不计沿用项；记录追问结果计数 |

不改数据库结构，不加迁移。沿用标记存在 `curation_correction_scopes.result` 的 JSON 里。

## 2. 格（slot）的定义

“格”是一次作答的最小单位，答题卡、上一轮的值、追问、沿用都按格对齐。

- 发行格：`(release_id, field)`，`field` 取 `fillAlbumFields` 的 12 个字段。
- 曲目格：`(file_id, field)`，`field` 取 `title`、`artist`、`isrc`。
- 角色格：`(file_id, role, tag, occurrence_index)`，与文件输入的 `role_credits` 条目一一对应。
- 附属行：
  - `alias` 跟随同目标的艺人格（发行目标对应 `album_artist`，文件目标对应 `artist`）；
  - `genre` 的多行属于同一个发行格；
  - 多行艺人属于同一个艺人格。
- 不入格：`hints`（名字查询线索，只用一次）、历史的 `group`。

## 3. 上一轮的值

- `claimCorrection` 领取时读本范围当前的 `result` 和 `operation_id`。
- 取 `Accepted || Unverified` 的检查项，按格分组，存入 `FillItem.Previous`。
- 剔除本范围当前操作名下已有 `withdrawn_by` 的值（被撤销或人工改过的）。
- `Previous` 不进首轮模型输入，也不进源摘要；只供追问和写入时使用。
- 试填（`fillTrial.run`）没有上一轮。

## 4. 首轮答题卡（盲答）

每项新增必填键 `status`，形如：

```json
{"r1": {"album": "none", "album_artist": "none", "...": "none"},
 "f1": {"title": "none", "artist": "new", "isrc": "none", "role_credits": {"0": "none", "1": "new"}}}
```

- 两种取值：
  - `new`：在 `fields` 里给出值；
  - `none`：按本地出处判断不需要修正。
- Schema 由 `fillItemSchema` 按本项的发行、文件和角色条目生成，每个键都必填。
  - 文件没有角色条目时不带 `role_credits` 键。
  - `fields` 仍是扁平列表，结构不变，核对器与修复分组照用。
- 提示词：
  - 删去“不确定的字段省略”，改为说明两种取值；
  - 角色署名从“仅报告多人列表”改为每条都给状态，单人条目答 `none`；
  - 文本格式说明（`fillTextFormat`）同步加 `status` 示例。

## 5. 一致性校验

`bindFillRows` 解码后，按格对照 `status` 与 `fields`：

| 情况 | 原因码 |
| --- | --- |
| 缺 `status`、缺某格的键或取值非法（文本入口可能出现） | `missing_status` |
| `new` 却没有对应的 `fields` 行 | `missing_value` |
| `none` 却给了 `fields` 行 | `status_conflict` |

这三类进修复（见第 6 节）。修复后仍不一致的格，一律按 `none` 处理，丢弃该格的 `fields` 行，在结果里记原因码。它们不计拒绝率，也不按“先写入、标待核实”处理。

## 6. 后续消息：修复与冲突追问合并

**冲突的判定**：首轮核对与一致性校验之后，若某格最终为 `none`（含不一致兜底）、而 `Previous` 有该格的值，就是冲突。

**后续消息的发送**：只要有修复项或冲突，就发一条后续消息，最多一次调用，沿用 `repairFillAnswers` 的对话续接方式。
- 修复部分：沿用现有反馈，追加第 5 节的三种原因码文案。
- 追问部分：逐格列出：
  - 上一轮的值，包括拆分段与连接词；
  - 上一轮的出处与引文；
  - 本轮的回答（`none`）。

  问题是：保留上一轮还是撤回？

**后续消息的 Schema**：
- 有修复项时带 `items`，与首轮同结构，未列出的格按首轮处理。
- 有冲突时带 `decisions`：按冲突格编号必填，取值 `keep` 或 `scan`。
- 本轮没有的部分不带。

**兜底**：追问没答、答复格式错，或当天额度已用尽、未发出后续消息，冲突格一律按 `keep` 处理。

**每格最终处置**：`new`、`none`、`keep`、`scan`，经 `model.CorrectionRow` 交给写入。

**计数**：每个范围记一条结构化日志 `curation.correction.reconcile`，含：
- `same`：首轮新值与旧值相同；
- `changed`：首轮新值不同；
- `kept`：追问后保留；
- `reverted`：追问后撤回；
- `defaulted`：未答，按保留处理。

## 7. 写入时沿用

`Writer.CompleteCorrection(..., answers, slots)` 在锁内、核对之前：

1. 读本范围当前的 `result`。这在 `UPDATE` 之前，所以就是上一轮。
2. 对处置为 `keep` 的格，取上一轮该格的检查项（含附属行），按第 3 节同样排除已撤销的，标 `Carried=true` 并入 `answers`。
3. `new` 只用本轮的行；`none`、`scan` 不并入。
4. `CheckFillAnswers(item, answers)` 整体核对。对沿用项：
   - 通过：照常写入，由本轮新操作持有；
   - 未通过，且上一轮就是待核实：保持待核实，带原 `review_basis`；
   - 未通过，且上一轮是通过的：说明本地依据已变，直接丢弃，不记拒绝、不标待核实。
5. 其余沿用现有逻辑：整轮替换、重做的同值比较（`compareCorrectionRedoValues`）、抑制检查（撤销写下的抑制照样挡住沿用值）。

`FillCheck` 增加 `Carried bool json:"carried,omitempty"`；`correctionWindow` 统计拒绝率时排除沿用项。

## 8. 复核补回（`FillVerifyVersion=7`）

旧格式的答复没有答题卡，缺席的格按 `keep` 处理，不调用模型。`reverifyCorrection` 在已有流程上加一步：

1. 用当前 `result` 算出已作答的格。
2. 对缺席的格，在同一 `directory_key` 下找最近一次（按 `operations.created_at`）持有该格值的旧操作。条件：
   - 不是本范围的当前操作；
   - 值的 `withdrawn_by IS NULL`；
   - 不含 `group`。
3. 由这些值重建检查项：
   - 待核实值：直接取 `review_basis`。
   - 普通字段：`value` 加 `sources[0]`；`genre` 每行一条。
   - 艺人格：
     - 姓名按同操作、同目标的 `local_credit_parts.parts` 顺序，与 `sources[i]` 逐行配对；
     - 没有拆分记录的多值艺人，按 `value` 的 ` / ` 段配对；
     - 同目标的 `alias` 行一并带上。
   - 角色格：`local_credit_parts` 的 `parts/joins`，加对应值的出处（含 `occurrence_index`）。
   - 段数与出处数不符、缺出处的格直接跳过。
4. 重建项标 `Carried=true`，按第 7 节第 4 步核对并写入。`operationKey` 沿用 `fill-verify-v7/<key>` 的派生规则。

只在升级时走一遍；之后每轮的 `result` 已含沿用项。

## 9. 兼容与回退

- 不加迁移。回退到旧版本时：
  - `result` 里的 `carried` 键会被忽略；
  - 旧代码下次整轮写入时恢复原行为（缺席即失效）。
- 全部重新修正：重做轮同样盲答加冲突追问。撤回靠追问里的 `scan`，同值比较照旧避免空操作。
- 撤销（含强制撤销）：沿用值由新操作持有，撤销新操作即撤销其中的沿用值，并写入抑制，以后不会再沿用回来。

## 10. 风险

- **Schema 体量**：每个文件多 3 到 4 个枚举键。超大范围已有 `request_budget` 搁置兜底。加单测确认 Schema 随文件数线性增长，没有多余的嵌套层级。
- **追问里倾向保留**：最坏情况等同于“沿用上一轮”，不会丢值。日志计数可以看出模型是否一律选保留。
- **多一轮对话**：只在有冲突的范围发生，与修复合并，每范围最多一次后续调用。真实模型只按需在少量样本上试，试前先问用户。
- **重建精度**：只用于一次性补回；不完整就跳过，宁缺不错。
