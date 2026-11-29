# 外部匹配：无版本标识的冲突不再隐藏，未匹配单列

父任务：`11-29-queue-coverage`。依赖：另一会话的 0137（`11-29-model-output-format`）合入 main 后再开始实现，因为两边都改管家接口工具清单与 `admin-queues.md`。

## Goal

外部匹配页列出全部未处理的冲突和未匹配的专辑，管家能逐张读到并处理（点名外部编号或确认不对应）。

## 背景与证据（2026-11-29 本机生产只读）

- 冲突 15 条：确认不对应 4 条，未处理 11 条，页面只显示 7 条。
- 隐藏的 4 条（13 Reasons Why、Grimgar、Paragon、Town of Windmill）本地没有条码、目录号、光盘编号或完整 CUE。
- `catalog.LocalEditionIdentifierSQL`（`backend/internal/catalog/curation_disc.go:66`）在三处做闸门：
  - 冲突列表 `backend/internal/curation/match_results.go:223`；
  - 进度的冲突计数 `backend/internal/curation/progress.go:74`，没过闸门的冲突算进“未匹配”；
  - 待办列表与计数 `PendingReviewItemSQL`（`backend/internal/curation/pending_items.go:81`），只挡 `release_match`、`recording_match`。
- 未匹配 14 张：`curation_release_match_results.status='unmatched'`，没有候选、没有原因。查询经过在 `curation_work_states.result`（方法、声纹是否走到）。外部匹配页没有这一类的列表，管家也没有读取工具。

## 决定（2026-11-29）

- 用户在选择框里选定：隐藏的冲突和未匹配都进外部匹配页，交管家处理。
- 以下由主代理按用户授权（“接下来你自己做决定直到任务完成”）定：
  - 未匹配单开一个标签页“未匹配”，排在“有冲突”之后；
  - 未匹配的处理方式只有两种：点名外部编号（沿用 `external-match`，不核对，见 `11-29-selection-no-check`），或确认不对应（沿用冲突的确认不对应，同一张表、同样可撤销）；
  - “稍后再试”“查询出错”是暂时状态，不进未匹配列表，仍只在进度里计数；
  - 侧栏“外部匹配”的数字仍只算冲突，未匹配的数字显示在标签上。

## Requirements

- R1 冲突列表、冲突计数、类别计数去掉 `LocalEditionIdentifierSQL` 闸门；进度里的冲突数与列表一致，未匹配数不再混入这类冲突。
- R2 `PendingReviewItemSQL` 去掉 `release_match`、`recording_match` 的同一闸门，待办列表和计数与冲突列表一致。
- R3 新增未匹配列表接口：
  - 范围：可见、有整理资格、当前规则版本下 `status='unmatched'` 的发行；
  - 状态 `open` / `dismissed`，确认不对应的进 `dismissed`；
  - 每项含专辑名、艺人、目录、曲数与分碟、本地版本标识（有就给）、查询经过（方法、声纹是否走到）、检查时间；
  - 分页与冲突列表一致。
- R4 确认不对应与撤销对未匹配同样可用，写同一张 `curation_active_match_dismissals`；确认之后不进未处理计数。
- R5 前端：
  - 外部匹配页加“未匹配”标签，左侧列表加右侧详情，布局沿用冲突页；
  - 详情给本地信息、查询经过、外部编号点名框和确认不对应；
  - 点名成功后这一张移出列表，结果用顶部提示，可撤销。
- R6 管家：
  - 接口工具清单加未匹配列表（只读）；
  - `admin-queues.md` 的外部匹配一节写明未匹配怎么处理：自己查 MusicBrainz，有把握就点名，查不到就确认不对应，拿不准留给用户。
- R7 规范：`curation-contracts.md` 里关于无版本标识冲突“不进冲突待处理和任何计数”的条文改写；接口样本录到新列表。

## Acceptance Criteria

- AC1 合成库：一张无版本标识的冲突出现在冲突列表、类别计数和进度冲突数里，未匹配数不含它。
- AC2 合成库：一张未匹配专辑出现在未匹配列表；确认不对应后进 `dismissed`，撤销后回到 `open`。
- AC3 未匹配专辑点名外部编号后写成 `release` 级对应，离开未匹配列表；撤销后回到列表。
- AC4 “稍后再试”“查询出错”的发行不出现在未匹配列表。
- AC5 管家的接口工具能读到未匹配列表，`find_api` 按页面“外部匹配”能找到。
- AC6 前端未匹配标签与详情的受影响测试、tsc、eslint 通过；后端改动包整包单测、依赖门禁、`go build ./...`、定向集成通过。

## Out of Scope

- 后台自动识别的规则与规则版本。
- 给未匹配专辑重新查询或换查询方法（已有的“重新查询”照旧可用）。
- 部署。
