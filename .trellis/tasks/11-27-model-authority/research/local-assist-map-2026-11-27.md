# 现有本地辅助的链路（2026-11-27，只读梳理）

为第 2 步修正层替换本地辅助而查。路径相对 `backend/`。

## 生产现状

本地辅助在生产上写入很少：

| 项 | 数 |
|---|---|
| 发行自动值 | 5 |
| 曲目自动值 | 15 |
| 拆分 | 18 |
| 归组 | 1 |
| 待定项 | 20，都已结清：输入变化 11、写入 7、无法判断 2 |

## 建项

- **入口：** `ProjectLocalItems`（`internal/curation/local_items.go`）。有三处调用：
  - 发行投影（`program/queue_projection.go`）每页都调，配没配模型都调；
  - 署名对不上时请求拆分（`RequestLocalCreditSplit`）；
  - 领取后过期项的重投影。
- **范围：** 同一非根目录、或同一非根父目录下兄弟目录里的可用发行，按目录、专辑键、艺人键连成分量（`localScopeKeys`）。
  - `DirectoryKey` 取根与目录的指纹。
  - 试填 `loadLocalScopes(explicit=true)` 用的是同一套划分。
- **受保护的发行：** 只允许拆分署名。以下几种算受保护：
  - 有外部编号或组级对应；
  - 被人合并或改组；
  - 经管家归组过。
- **建项理由：** 范围里任一发行有理由，或要求归组，才建项。
  - 发行级：`compound_title`、`missing_artist`、`filename_only`、`missing_position`、`missing_disc`、`legacy_encoding`、`artist_split`；
  - 范围级：`unknown_disc_directory`、`mixed_directory`。
- **项的内容：**
  - 每个范围一项，`rule_version = LocalRuleVersion`（4）；
  - `input_digest` 是整份范围 JSON 的指纹，`identity_digest` 是文件摘要；
  - 已有同版本、同文件摘要的结清项时不重建。

## 调用与校验

- **调度：**
  - 调度器的 `local` 类别排在识别和核对之前；
  - 同一 `directory_key` 的项整包领取，进同一个管家会话。
- **工具：** 只有 `submit_local_cleanup`。
- **校验**（`local_submit.go`）：
  - 领取摘要一致，重建范围后指纹一致，没有在扫描；
  - 文字值经标点归一后必须是某个片段的子串。片段来自路径段、观察值、注释和原始署名，按发行汇总；
  - 编码只能在程序给出的读法里选；
  - 拆分时部分加连接词必须拼回原文；
  - 归组用 `checkedGrouping` 校验。
- **写入**（`writer.go`）：
  - 级别是 1（`LevelModelLocal`），来源模式是 `local_cleanup`；
  - 任一字段有人工修正，整次写入失败（`manual_override`）；
  - 拆分写 `local_credit_parts`。
- **能写的字段：**
  - 发行：专辑名、专辑艺人；
  - 曲目：曲名、曲目艺人；
  - 署名拆分；
  - 文件归组，即每个文件的专辑、碟号、曲号。

## 归组（`local_grouping.go`）

- **校验：** 每个未受保护的文件恰好出现一次，碟号和曲号为正且在专辑内唯一，不与真实标签的编号矛盾。
- **写入：**
  - 写 `local_model_groupings`，操作类型 `local_model_grouping`；
  - 置 `curation_confirmed=false`，触发重扫。重扫时整理器按方案分桶，改动的位置标为 `model_inferred`。
- **撤销：** 删掉方案，恢复上一个方案，写入抑制，再重扫。
- **共用：** 管家工具 `regroup_local_files` 共用这张表和这套校验。

## 识别对本地辅助的等待

- **条件：** 发行队列的 `local_ready`（`program/queue_query.go`）。只要模型配置不是 `not_configured`，这张发行所在范围的本地辅助项在 `waiting_model`、`waiting_route`、`in_progress` 时，识别就等着。暂停、到了每日上限也照样等。
- **两处实现：**
  - `searchRelease` 另用同一段 SQL 检查，返回 `errWaitingForLocal`；
  - 队列置空闲，但不确认该项。
- **识别读取本地辅助值的方式：**
  - 发行和曲目的 `LocalTitle` / `LocalArtist` 来自级别 1、来源模式 `local_cleanup` 的自动值；
  - `LocalSearchEvidence` 用它们替换名字查询的标题和艺人；
  - 它们也计入识别摘要，所以本地值送达会让发行重新排队。

## 取值与优先级

- **存储：**
  - 人工修正：`release_corrections` 和 `track_corrections`；
  - 自动值：`release_auto_values` 和 `track_auto_values`，每个字段一个槽位，本地辅助、模型和外部写入共用，`writer_level` 1–4。
- **显示视图：** `release_effective` 和 `track_effective` 按人工修正、自动值、扫描值的顺序取第一个非空值。
- **写入时的规则：**
  - 人工修正优先于自动值；
  - 自动值之间级别高的优先；
  - 外部的“只填空”写入可以替换级别 1 的本地辅助值；
  - 外部值只在扫描值是占位、空值或推断值，或者已有本地值时才写，不替换标签真实值。
- **撤销外部写入：** 槽位恢复写入前的值，也就是本地辅助值，并写入值抑制。
- **没有显示层的字段：** 专辑类型、地区、介质、碟号曲号，以及专辑艺人、曲目艺人以外的角色署名。

## 界面与接口

- **进度接口：**
  - 待模型的计数包含本地辅助项；
  - 发行队列的就绪数不算正在等本地辅助的发行。
- **其他接口：** 搁置项、重试、批次撤销和操作接口都包含本地辅助的写入。撤销没有按来源模式划分的范围。
- **设置：** 没有本地辅助专用的设置。
- **前端问题（已修，`92f6335c`）：** 本地分类的 `versions` 解码要求后端早已删除的 `patrol_prompt`，“本地分类”一行一直不显示。

## 试填可复用的部分

- **输入**（`internal/curation/fill_input.go`）：
  - `LoadFillItems` 按范围组织输入；
  - 出处摘要只算原始标签、路径、CUE 和 CUE 标签；
  - 文件编号按根和源路径计，CUE 虚轨各自唯一。
- **调用**（`internal/app/fill_trial.go`）：
  - 用短编号 i、r、f、d 组织答案并还原；
  - `FillTrialText` 是零工具调用，复用整理模型的认证和出站，但不计每日用量，也不看暂停和额度；
  - 遇到输出上限或整批格式错就拆半，遇到请求上限就改成单个。
- **核对**（`internal/curation/fill_verify.go`）：`CheckFillFields` 是纯函数，不碰数据库。它检查三项：
  - 目标与出处一致；
  - 片段在来源里逐字存在；
  - 值能由片段经允许的变换得到，真实标签只接受删除式清理。
- **测试：** 以下测试保留：`fill_verify_test.go`、`app/fill_trial_test.go`、`cmd/roomusic/fill_trial_integration_test.go`。

## 改动影响较大的测试

- `internal/app/curation_local_assist_integration_test.go`、`curation_local_directory_integration_test.go`；
- `internal/curation/local_submit_test.go`；
- 整理的指标、版本、真机语料与接口样本集成测试；
- 固定样本 `app/testdata/curation_regression/`。
