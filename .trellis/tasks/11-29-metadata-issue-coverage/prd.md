# 元数据：识别不了、修正搁置、推断值、曲目艺人名单出待处理项

父任务：`11-29-queue-coverage`。依赖：另一会话的 0137（`11-29-model-output-format`，新增 `model_unverified`）合入 main 后再开始。本任务迁移从 0138 起，基于 0137 的 `catalog_refresh_attention` 重建。

## Goal

整理链发现的、还没解决的元数据问题都出现在“元数据”页，管家能读到并处理；正在搁置或识别不了的专辑不再让它已有的问题消失。

## 背景与证据（2026-11-29 代码调研）

- 关注项表 `catalog_attention_items`（`backend/migrations/0124_catalog_attention_items.sql:4`），投影函数 `catalog_refresh_attention` 最近在 0134 重建，0137 会再改。
- 就绪视图 `catalog_attention_release_state.ready`（`0124:20-37`）：
  - 只认 `matched`、`unmatched`、`conflict`、`query_error`；
  - 修正范围都 `done` 才算就绪（`:26`）。
- 不就绪的发行在刷新时会删掉已有的全部关注项（`0134:114`）。这样一来：
  - 识别不了（匹配程序结论 `insufficient_evidence`，存成 `curation_work_states.status='done'`，`release_route.go:227`）的专辑永远不就绪，没有任何问题项，在“元数据”页只算“还在整理中”；
  - 修正搁置（`curation_correction_scopes.status='shelved'`，`correction_scopes.go:325`）期间，专辑原有的问题项全被删掉。
- 推断值不出项：
  - 发行层 `release_field_decisions.reason='inferred_value'` 在投影里被滤掉（`0134:33`）；
  - 曲目层 `track_observations.inferred` 从不读取；
  - 规范 `issue-review-contracts.md:24` 写明不出项。
- 曲目艺人名单 `album_artist_track_roster`：
  - 模型给的专辑艺人是覆盖每首主艺人的名单时，核对接受但不写入（`fill_verify.go:460`，`correction_write.go:96`）；
  - 扫描端把它改写为 Various Artists（`ingest/compilation.go:31`，`rule_id='album_artist_roster_v1'`）；
  - 两边都不出项。

## 决定（2026-11-29）

- 用户在选择框里选定：识别不了、修正搁置、只能推断都进元数据。
- 以下由主代理按用户授权（“接下来你自己做决定直到任务完成”）定：
  - 就绪视图改为：匹配结论是 `done`（识别不了）也算就绪，修正 `shelved` 也算就绪。不就绪只剩“还在排队、正在跑”。
  - 新增两类关注项：
    - `unidentified`（识别不了）：发行级，依据带匹配方式与方法；
    - `correction_shelved`（修正搁置）：发行级，依据带目录键、最后一次错误、次数、模型。
  - 推断值用已有的 `uncertain`，原因 `inferred_value`：
    - 发行层与曲目层都出；
    - 只在推断值就是当前显示值时出，被人工或模型值盖住的不出。
  - 曲目艺人名单用 `uncertain`，原因 `album_artist_track_roster`，字段 `album_artist`。不另开类别，不与 0137 的 `model_unverified` 混用。

## Requirements

- R1 迁移 0138：
  - 改就绪视图；
  - 放宽 `kind` 与核对键两个 CHECK；
  - 按 0137 的函数重建 `catalog_refresh_attention`，加上上面四种来源；
  - 回填全库关注项。
- R2 读取与核对：
  - `issue_read.go` 的计数、筛选、列表；
  - `ReviewableIssue`（`issue_review.go:38`）；
  - `apicontract.IssueListCategories` 加两个新类别；
  - 核对、取消核对、撤销对新类别照常可用。
- R3 处理入口：
  - `correction_shelved` 的详情给“重新修正”，沿用按发行重试 `POST admin/curation/releases/{id}/correction`；
  - `unidentified` 给“重新查询”（单张重查放开到识别不了的发行）；外部编号点名由管家做，网页点名不在本任务范围（同期外部匹配任务在改同一入口）；
  - 推断值与名单项照现有 `uncertain` 的编辑与核对。
- R4 管家：
  - `list_release_issues` 的类别枚举与接口工具说明加两个新类别；
  - `admin-queues.md` 元数据一节写明各类怎么处理：
    - 识别不了：读本地文件找版本线索，有就补，没有就核对；
    - 搁置：看错误，换模型或重新修正；
    - 推断值：读文件核实后编辑或核对。
- R5 前端：
  - 元数据页两个新类别的图标、标签、筛选；
  - `decoders.ts` 的核对键正则；
  - “还在整理中”的说明按新的就绪含义改写；
  - 管家方案卡文案。
- R6 规范：`issue-review-contracts.md` 第 3 节、`curation-contracts.md` 关于 `insufficient_evidence` 与搁置的条文；接口样本录到新类别。

## Acceptance Criteria

- AC1 合成库：识别不了的专辑出 `unidentified`，它原有的 `missing`、`grouping` 项照常出现。
- AC2 合成库：修正搁置的专辑出 `correction_shelved`，原有项不消失；重新修正成功后搁置项消失。
- AC3 合成库：
  - 目录名推断出的专辑名或曲名是当前显示值时出 `uncertain/inferred_value`；
  - 人工改过之后不出。
- AC4 合成库：曲目艺人名单的专辑出 `uncertain/album_artist_track_roster`。
- AC5 新类别的核对、取消核对、撤销按合同生效；核对后依据不变则不再提醒。
- AC6 管家的 `list_release_issues` 能按新类别筛选。
- AC7 后端改动包整包单测、依赖门禁、`go build ./...`、定向集成（关注项投影、问题列表、核对）通过；前端受影响测试、tsc、eslint 通过。

## Out of Scope

- 0137 负责的模型修正格式错误、`album_type_unknown`、介质认不出（`model_unverified`）。
- 改变识别或修正本身的规则。
- 部署。
