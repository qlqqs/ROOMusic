# 整理调度增量化

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。

## 目标

20 万张专辑时，用户或管家的一次修改不再触发 20–60 分钟的整轮投影、期间所有科目停止派发；领取候选不因任何一处变化就让所有科目重查整个科目；歌词项完成后不重投影整张发行。整理的结论、工作状态与领取顺序与改前一致，只改变“何时、以多大范围”重算。

## 现状（快照 0197dae7，路径省略 `backend/internal/curation/`）

- 整轮投影的触发：`program/queue_worker.go:66-129` `refreshChangedInRound` 在 `w.marker` 为空、距上次整轮超过 `FullPassInterval`（6 小时），或投影标记任一字段变化时走 `refreshQueueProjection`（`program/queue_projection.go:58-108`）。标记字段见 `work_states.go:29-64` `programProjectionFields`，其中 `OtherOperation` 是 `batch_id IS NULL`（排除 `model_correction` 与本地归组）的最新操作时间，以及非 program/model 批次的最新操作时间——任何一次用户或管家写入都会让它变化。整轮投影每 100 张一页，20 万张约 2000 页，再加 15 万艺人，估 20–60 分钟，与派发同一协程，期间不派发。规范 `curation-identification-contracts.md` 第 2.7 节写明“用户和管家的写入仍触发重建”。
- 模型批次已有增量路径：`settings.go:48-86` `runBatchOperation` 在提交后用 `affectedReleases`（操作目标里的发行，加目标艺人署名涉及的全部发行）登记到 `QueueReleaseProjection`，下一轮走 `refreshChangedReleases`。
- 候选缓存：`program/queue_query.go:140-180` 每科目缓存最多 100 个候选（`queueCandidateIDs`，对整个科目的待做行连接视图后排序取前 100）；`clear(w.candidates)` 在 `queue_worker.go:81`（手动请求）、`:113`（任何一次刷新）、`:271` 和 `queue_projection.go:59` 清空全部科目。每次领取已用 `checkQueueCandidate` 按主键复核，清空不是正确性需要。歌词、声纹各约 240 万待做行，重查一次估数秒到十几秒，期间不派发。
- 歌词、封面、简介项完成后 `refreshItem`（`queue_worker.go:416-435`）调用 `refreshRelease(..., mediaOnly=true)`，对整张发行重载证据并重投影全部曲目的媒体状态；12 首的专辑每张约多 12 倍，百首以上的套装是平方级。
- 发行科目项完成后 `refreshRelease`（`queue_projection.go:114-145`）对发行署名的全部艺人 `refreshArtists` 与 `refreshLinkPriorities`；“群星”这类艺人每次牵连几千张发行。

## 要求

### R1 用户与管家写入按操作目标增量投影

- `OtherOperation` 变化时不再走整轮：读取上次标记之后新增的、属于该字段口径的操作，收集其目标（`operations.target_type/target_id`、`operations_release_targets`、`operations_artist_targets`），映射成受影响的发行（发行目标本身；艺人目标取署名涉及的发行，沿用 `affectedReleases` 的写法；曲目、介质、发行组等目标映射到所属发行），交给现有的 `refreshChangedReleases`。
- 有任何一条操作的目标类型无法映射到发行时（实现时逐个列出现有操作类型与目标类型），这一轮仍走整轮投影，并在日志里记一次原因。
- `Settings`、`ArtistSettings`、`Sources`、`Suppression`、`Suppressions` 变化，进程首次、6 小时巡检照旧整轮。
- 一次增量涉及的发行很多时（例如改了一个署名几千张的艺人）照样增量，按现有分页处理，不设回退阈值。
- 规范第 2.7 节相应改写。

### R2 候选缓存合并，不清空

- 缓存的候选连同排序键一起保存（`rank`、`queue_gap`、`queue_artist_unlinked`、`queue_added_at`、`target_id`）。
- 增量刷新（扫描变化、模型批次、R1 的用户写入、确认）之后：对每个科目，只用受影响发行限定的候选查询（`queueCandidates` 加 `work.queue_release_id = ANY(...)` 或等价条件）取出这些发行的当前候选；先从缓存里去掉这些发行的旧项，再按排序键把新候选插入，只保留排在缓存末项之前的（缓存为空的科目保持为空，下次照常整科目重查）。结果必须与“清空后整科目重查”的前 N 项一致。
- 手动请求（`ManualRequest` 变化）：取上次标记之后新登记手动请求的工作项所属发行，同样做限定查询与合并。
- 整轮投影之后照旧清空全部科目。

### R3 歌词、声纹项完成后只更新本项

- 歌词项完成后只重投影该曲目的媒体状态与受它影响的发行级汇总，不重载整张发行全部曲目的证据；做不到局部更新的汇总，在本轮末按发行去重后统一投影一次。
- 前提：其他科目“何时到期、排序键”与改前一致。实现前先列出 `mediaOnly` 投影写了哪些列、哪些会影响其他科目的领取；若局部更新无法保证一致，本项保留现状并在报告里写明原因。

### R4 艺人链接刷新去重

- 发行项完成后对署名艺人的 `refreshArtists`/`refreshLinkPriorities`：同一轮内按艺人去重，攒到本轮末统一做；`refreshLinkPriorities` 的 UPDATE 加值没变就跳过的条件。
- 只在本轮确有发行投影变化涉及该艺人时才刷新。

## 不变量（测试代理按这些写对照）

1. 同一组输入，改后增量路径得到的 `curation_work_states`（各科目各列）与改前整轮投影得到的完全一致。
2. 领取序列：同样的初始状态与同样的变化序列，改后依次领取到的工作项序列与改前（每次清空后重查）一致。
3. 6 小时巡检、设置与来源变化仍整轮。

## 验收

- 单测或集成：R1——用户改发行字段、管家关闭列表项、改艺人资料、合并发行组等典型操作后只投影受影响发行，工作状态与整轮投影一致；目标无法映射的操作触发整轮。
- R2——构造多科目候选，模拟增量变化后合并缓存，与清空重查的前 N 项逐项一致；手动请求插队与改前一致。
- R3——歌词逐首完成后的媒体状态与整张重投影一致；其他科目到期时间不变。
- R4——同一轮多张发行涉及同一艺人只刷新一次；值没变不写。
- 现有 `backend/internal/curation/program` 单测与定向集成用例通过；`*explain*_test.go` 的规模门槛不回退。
- 规范：`curation-identification-contracts.md` 第 2.7 节、`curation-contracts.md` 里调度与投影的描述同步。

## 不做

- 不改匹配规则、领取排序规则、`FullPassInterval`。
- 不把整轮投影改成分片巡检（另议）。
- 不改进度计数与列表（归 `12-28-scale-curation-progress`）。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1–R4 实施，以不变量 1–3 为验收核心；R3 允许在无法保证一致时保留现状。
- 理由：管家模式下几乎每轮都会命中整轮投影，20 万张时整理会长期停滞；模型批次已经证明“按操作目标增量投影”可行，用户写入复用同一路径。
