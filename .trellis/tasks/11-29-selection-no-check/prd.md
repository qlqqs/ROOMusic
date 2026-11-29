# 选定的外部对应不再核对

父任务：`11-29-queue-coverage`。

## Goal

管家（聊天、MCP）或人工在界面上明确选定的 MusicBrainz 候选，直接写成对应，不再被程序的名字或结构规则拒绝。

## 背景与证据

- Liszt《The Complete Music for Solo Piano, Vol 24 - Beethoven and Hummel Septets》（生产，规则 119）：
  - `curation_work_states.result` 为 `method=catalog_number`、`fingerprint=not_reached`；
  - 按有效值目录号 CDA66761/2、厂牌 Hyperion 查到唯一候选 507c43c7（两碟 12+13 首）；
  - 结论 `conflict [title_artist_mismatch]`；
  - 管家核实 25 首逐首吻合、时长差都不到 1 秒，点名关联仍被拒。
- 规则 120（8794084f，已合入 main 未部署）只在声纹或 ISRC 方法下放宽名字，覆盖不到这张。
- 两条点名路径都重跑后台的整套分类，之后再做版本、子集、文件标签核对，不通过就拒绝：
  - 冲突候选里选：`SelectMatch`（`backend/internal/curation/program/match_selection.go:20`）；
  - 给外部编号（管家 `match_release_external`、外部匹配页点名）：`planExternal`（`match_external.go:39`）。
  - 两者都调 `prepareSelected`（`match_selection.go:162`），其中依次是：
    - `checkHintCandidate`（`:190`，含 `classifyDifferences` 的名字规则）；
    - `checkSelectedAlbum`（`:232`）、`checkSelectedEdition`；
    - `selectedSubsetMatch`；
    - 文件标签不同组时拒绝（`:261` 起）；
    - `selectedMismatch`。
- 单轨散曲的录音点名也核对曲名、艺人、时长和本地编号（`curation-contracts.md:183`）。
- 前端冲突候选“选这一版”在被拒时显示“这一版的曲目结构和本地对不上，没有写入。”（`frontend/src/features/curation/components/match-candidates.tsx:65`）。

## 决定（2026-11-29，选择框）

- 名字、结构都不核对（“连结构也不查”）。只针对明确选定；后台自动识别、模型线索查证不变。
- 写到所选版本：选的是发行就认到该发行，不因编号不同退到组。
- 曲目对应：
  - 曲数和分碟相同时按位置配；
  - 不同时按歌名和先后顺序找；
  - 找不到的本地曲目不写录音对应，只属于这张专辑的对应。

## Requirements

- R1 不核对：冲突候选选择、外部编号点名（管家聊天、MCP、外部匹配页）都不再调用名字与结构核对。不再因以下原因拒绝：
  - 曲数、分碟、时长、ISRC、声纹、名字；
  - 文件里的发行或发行组编号不同；
  - 子集覆盖不足。
- R2 写到所选级别：
  - 点名发行写 `release` 级对应，发行组字段随之写入；
  - 点名录音（单轨散曲）写到该曲目。
  - 外部版本字段（条码、厂牌、目录号等）照现有规则只补空。
- R3 曲目配对：
  - 本地每碟曲数与外部对应碟相同时，按碟号、曲序配；
  - 否则逐碟按放宽曲名求最长公共子序列配对，复用 `alignedTrackCount`（`match_alignment.go:97`）的比较键；
  - 本地与外部碟数不同时，两边都按全局顺序拉平后再配；
  - 配不上的本地曲目不写录音对应。
- R4 保留的前置条件（不是对应核对）：
  - 参数合法；
  - 结果未过期（文件摘要、候选快照一致）；
  - 未“确认不对应”；
  - 有整理资格；
  - 本地没有已存在的对应；
  - 不在“不再提出”里；
  - MusicBrainz 来源开关与扫描闸门；
  - 并发选择串行化。
- R5 写入来源说明改为“人工选定”或“管家选定”，按执行者区分，不再写“通过 MusicBrainz 结构核对”。撤销照旧恢复原冲突。
- R6 前端：去掉 `insufficient_corroboration` 的专门提示和注释里“会重新做结构核对”的说法。
- R7 规范与管家说明：
  - `curation-contracts.md` 第 2.6 节（`:159`、`:174`、`:181`、`:183`）按新行为改写；
  - 管家技能里“被匹配规则挡住就保留冲突”的说法改为直接点名。技能文件 `backend/internal/steward/skills/admin-queues.md` 另一会话的 0137 任务也在改，只改相关句子，合入时按文本合并。
- R8 规则版本不升：后台识别的结论不变。

## Acceptance Criteria

- AC1 Liszt 写法（目录号方法、标题与艺人写法不同、25 首）在冲突候选选择和外部编号点名下都写成 `release` 级对应，25 首都配上录音。
- AC2 本地 3 首、外部 46 首，其中 2 首曲名能在外部找到：写 `release` 级对应，这 2 首配上录音，第 3 首不写录音对应。
- AC3 本地 13 首单碟、外部 2 碟共 12 首：按全局顺序与曲名配对，多出的一首不写录音对应。
- AC4 文件标签里的发行编号与所选发行不同组：照写对应。
- AC5 单轨散曲点名录音，名字和时长都不同：照写到曲目。
- AC6 前置条件照旧拒绝：过期快照、已确认不对应、本地已有对应、不再提出。
- AC7 回归：后台自动识别对同一输入的结论不变；撤销选定恢复冲突。
- AC8 改动包整包单测、依赖门禁、`go build ./...` 通过；定向集成通过；前端受影响测试通过。

## Out of Scope

- 后台自动识别的名字和结构规则。
- 模型线索查证（`model` 方法的后台路径）。
- 选定写入后的版本存疑标记：不再计算，选定的对应不进“放宽规则匹配”列表。

## 规划决定记录

- 路线：人工选择。选择人：用户。结果：2026-11-29 在选择框里选“批准并实现”。依据：三个取舍（不核对、写到所选版本、按歌名配对）都由用户定了，设计与执行计划齐全。部署需另行授权。
