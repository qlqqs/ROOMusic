# 设计：选定的外部对应不再核对

## 边界

- 只改点名路径：`prepareSelected` 及其调用方 `SelectMatch`（`match_selection.go`）、`planExternal`（`match_external.go`）。
- 后台的 `decideAlbum`、`classifyDifferences`、`checkHintCandidate` 在后台路径上照旧使用。

## 数据流

1. 前置条件不变：
   - `SelectMatch`：串行锁、结果与快照一致、候选在列表里；
   - `planExternal`：资格、已有对应、不再提出、冲突状态。
2. 读详情：
   - 发行：`ReleaseFinder.ReleaseByID(selected.ExternalID)`；
   - 录音：`RecordingFinder` 读录音。
   读不到时照旧返回 `sources.ErrUnavailable` 或 `not_found`。这是读取失败，不是核对。
3. 构造 `MatchResult`：
   - `Status=matched`、`Mode=album|single`、`Level=release|recording`、`Method` 沿用候选方法（外部编号为 `model`）；
   - `Release`、`GroupID=Release.Group.ID`；
   - `Rule="selected"`；
   - `Candidates=[selected]`，`Pairs` 按下面的配对规则算。
4. `supplementGroup` 补组资料（沿用），`planMatch` 生成写入计划（沿用）。
5. `links.RequireAll`：
   - 现在为 true 时要求全部曲目配上；
   - 改为只要求“计划里列出的对应全部写成功”，不要求每首本地曲目都有录音对应。
   - 实现时先读 `curation/external_link.go:230` 的语义：若它要求每首曲目都有 pair，就对选定路径关掉；若只是全部写入成功，就保留。
6. 写入来源：
   - `Basis` 按执行者写“人工选定”或“管家选定”；
   - 管家的判断依据沿用 `curation.WithManualSourceActor` 和现有 actor 区分。

## 曲目配对 `selectedPairs(e, r)`

- 用 `orderedMatchMedia(r, len(discs))` 去掉视频碟，取音频碟。
- 碟数相同、每碟曲数相同：按 `(碟序, 曲序)` 一一配对。
- 碟数相同、某碟曲数不同：
  - 该碟按 `partialTitleKey` 求最长公共子序列，回溯得到配对；
  - 其他碟仍按位置配。
- 碟数不同：两边按全局顺序拉平，整体求最长公共子序列。
- 占位曲名（`TitlePlaceholder`）不参与曲名配对。拉平按位置时可以配，只在“碟数、曲数都相同”分支里按位置配。
- 外部曲目缺 `RecordingID` 的位置跳过。

## 删除的代码

- 点名专用的核对函数在点名路径上不再调用：
  - `checkSelectedAlbum`、`checkSelectedEdition`、`selectedIdentifierMatch`；
  - `selectedSubsetMatch`；
  - `selectedMismatch`、`partialMismatch` 等。
- 没有别的调用方就删除，连带删掉专测这些函数的用例。
- 有别的调用方（例如 `ResumeConfirmation`、模型线索）则保留。
- `insufficient_corroboration` 在点名路径上不再出现。前端去掉对应提示，后端若无其他来源就从错误码清单里移除。

## 兼容

- 已写入的点名对应不变。
- `MatchRuleVersion` 不升，后台结论不变，不触发全库重判。
- 前端只删提示，不改接口形状。

## 回滚

- 单独提交，回退提交即恢复核对。
- 无迁移。
