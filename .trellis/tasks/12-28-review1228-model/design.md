# 设计

路径省略 `backend/internal/`。本部分没有迁移。

## 1. 修正范围怎么划（R7、R23）

现在修正和归组问题共用一套连通规则：同目录、同父目录下的同名专辑标签、同父目录下的同一位首轨艺人。第三条把一位艺人的所有专辑连成一个修正范围，范围编号是目录集合的指纹，于是：

- 模型补上艺人，两张连成一个范围，编号变化，修正作废（R7）。
- 加、删、移一张，整位艺人的编号变化，全部作废（R23）。

出处规则要求引文来自本专辑自己的文件和目录（`checkFillFields` 按发行核对），同艺人的其他专辑在请求里用不上。所以**修正范围不再按艺人连通**，只看同目录和同名专辑标签。平铺目录仍整体送，因为相邻文件名能帮助判断“艺人 - 曲名”的次序。归组问题照旧用三条规则。

做法：

- `indexedLocalGroups` 仍按全部键求连通，但返回 `发行 → 键`；`readLocalScopeData` 由它算两组：`groups`（全部键）、`correctionGroups`（去掉 `artist/` 键）。键的写法和 `localScopeKeyRuleVersion` 不变，索引不重建。
- `localScopeData.scopes(ids, explicit)` 用 `groups`，供归组问题和管家重新归组；新增 `correctionScopes(ids)` 用 `correctionGroups`，供 `loadFillScopes`、`ProjectReleaseScopes`。`loadLocalScopes` 的 `explicit` 参数随之去掉。

## 2. 范围编号变化时带上旧结果（R23）

放进新文件 `curation/correction_carry.go`，由 `projectCorrectionItems` 在写入前调用。

**先把牵动的旧范围找全。** 现在只查成员含本页发行的旧范围；新专辑并入别人的范围时，旧范围不在其中。改成：算出范围后，再查成员与这些范围重叠的旧范围，把它们的成员加进来重算，直到不再增加。平时第二次查询没有新成员，不重算。`ProjectReleaseScopes` 与 `ProjectCorrectionScopes` 共用这一步。

**再决定每个新编号的初始状态。** 来源是与它重叠、编号已不在当前结果里的旧范围：

| 情况 | 新范围 |
| --- | --- |
| 只有一个来源，来源没有在途请求，来源成员的文件指纹和它存的一致，新范围成员都在来源里 | 原样带走：状态、次数、模型、操作编号、完成时间、复核版本、重做标记照抄，结果按目标筛到本范围；搁置的改回等待并清零次数，因为范围变小可能就能问成 |
| 其他情况，来源里有带操作的结果 | 按“文字变了”处理：合并各来源里仍有目标的答案，状态 `done`、`verify_version=0`，由本地复核决定 |
| 其余 | `waiting`，和现在一样 |

- “文件指纹一致”用来源成员在当前结果里的文件重算，算法与 `fillItemsForScopes` 相同，抽成一个函数。成员少了或文件变了都算不一致。
- 值行同时改编号：`curation_correction_values.directory_key` 改成新编号；原样带走时，属于当前操作的行把 `source_digest` 也改成新的。这样值不中断显示，“已核实”和历史也跟着走。
- 首条结果里的 `slot_fields`（问过哪些格）按新范围的目标拆开或合并。
- 原样带走的范围不进 `owners` 和 `changed`：显示值没有变化，不刷新字段、不让识别重新排队。
- 目标对不上任何一张的结果（现在归在范围的第一张名下）跟着原范围的第一张走。
- 旧范围在带走之后再删除。

一个操作编号从此可以对应几个范围。受影响的两处改为只看本范围：

- `compareCorrectionRedoValues` 两边都加 `directory_key` 条件，署名拆分按本范围的发行和曲目筛；
- “值没变、只更新摘要”的 `UPDATE … WHERE operation_id=$1` 加 `directory_key` 条件。

撤销按操作编号找仍有归属的值，不用改。

## 3. 复核时保留仍然成立的答案（R23、R34）

`reverifyCorrection` 遇到文字变化（`verify_version=0`）时，现在只要有新格子或任何一条没通过，就把整个范围清空重问。改成：

- 逐条对比：核对通过，或者结果和存的一样（原来没通过、现在同样没通过），沿用；变差的丢掉。`CheckFillAnswers` 的返回和输入逐位对应。
- 没有新格子、也没有丢掉的：范围完成，不问模型。
- 否则写入沿用的部分，状态记为 `waiting`、次数归零、**保留操作编号和结果**，由正常的等待队列再问一次。单张手动重试现在就是这样留着旧值等待的，领取、旧答案（`previousCorrection`）、三次失败后搁置、列表里的重试都不用改。
- `resetChangedCorrection` 删除。

`slot_fields` 的意思固定为“已经问过的格”。没问完的范围只写仍存在、且答案没被丢掉的旧格，不能写入当前全部格子，否则下一次文字变化会误以为新曲目已经问过。`hasNewCorrectionSlots` 改成返回已问过的格，旧结果没有 `slot_fields` 时沿用现在的推断。

`projectCorrectionItems` 里“先换新摘要、保留旧答案”的条件去掉 `status='done'`，凡有操作编号和结果的都走这条，状态置为 `done` 等复核。否则等待中的范围第二次变化时旧值会丢。

`ReverifyCorrections` 改为一直处理到没有需要复核的为止，每个范围仍是独立事务，按 `ctx` 停止。

拒绝率窗口从最近 20 个完成范围改为 100 个：范围从“一位艺人”变成“一张专辑”，20 个往往凑不够 100 个字段，闸门就不会动作。

## 4. 并入队列（R19）

`previewMergePairs` 里“这一对已有结论”的条件改为 `resolution IN ('suggestion_recorded','kept','undetermined')` 且摘要相同。`superseded` 是程序自己换下的，不算结论。

## 5. 停用 MusicBrainz 时的名字核对（R21）

- `modelQueueFromSQL` 加一条：`verify_name` 要求 MusicBrainz 已启用（`requeryMBEnabledSQL`）。领取、能否开工和队列计数都用这段 SQL，一处生效。
- 重做的核对阶段计剩余时，同样排除停用期间的 `verify_name`。两个分支（全部重来、重判）都要加，条件写成一个常量供两处用。
- `model/item.go` 放行 `source_disabled` 的写法留着，只在领取之后才停用的瞬间会走到。

## 6. 撤销过的艺人对应（R22）

- `readCreditPremise` 在确认没有现有对应之后，用已有的 `LinkSuppressed` 查忽略记录，命中则按依据失效处理。清扫、人工判定、模型提交都走这里。
- `CloseSupersededCreditItems` 的初筛加上“存在这位艺人与该编号的忽略记录”，等待中的同类项下一轮清掉。
- `SaveArtistCreditProposals` 建提案前先查，命中就不建，避免每张专辑先建十几项再清掉。
- `submitVerification`：写入返回 `suppressed` 时与依据失效同样处理；返回 `nothing_to_apply`（例如撤销过的错字更正）时按拿不准结案，原因附上说明，和预检阶段的处理一致。

## 7. 新旧两份归组方案（R24）

`AlignModelStagingScopes` 的 `invalid` 再加一类：方案里有文件被**更新的方案**覆盖。新旧按操作的创建时间、编号比较。

- 不看新方案自己是否仍有效。否则用户重新归组之后只要改动一个文件，被替换的旧方案就会复活。
- 不删旧方案的行：已经存在的重叠也一并修好；撤销新方案时行被删除，旧方案自然恢复，不需要另存前态。
- 扫描范围和目录签名也读方案的目录，多读几个目录没有副作用，不改。

## 8. 其余

- **R31**：`normalizedName` 改用任务“识别”第 7 节放在 `textnorm` 的取键函数：比较键为空时退到 `MatchText` 后的原文。两个任务并行时，由“识别”先落这个函数；本任务合入前以它为准。已有的否定对不受影响，名字能取到键时结果不变。
- **R35**：`FailCorrection` 的次数改成 `least(3,attempts+1)`；复核要求重做（`requestRedo`）时次数归零，和手动重做一致，否则一次失败就放弃。
- **R36**：修正请求拿到模型的正常答复后，把 `backoff_seconds` 清零。只清等待时间，不动连续失败的计数，那是按待定项统计的。放在 `correctionBatch` 判定没有服务商错误之后，一次请求一次。

## 9. 合同

- `curation-correction-contracts.md`：范围划分、换编号时的带走规则、复核保留、窗口 100。
- `docs/architecture/adr/0010-model-correction-program-curation.md` 第 3 节“单位”“重填”加 2026-12-28 修订，写明原因。
- `database-guidelines.md` 本地整理范围一条：修正不用艺人键。
- `curation-write-contracts.md` 第 3.6 节清扫条件与复核表、第 3.7 节排队。
- `curation-redo-contracts.md` 核对阶段的剩余数。
- `curation-model-contracts.md` 派发条件与等待时间清零。
- `library-scan-pipeline.md` 归组方案对齐：该文件离 32,768 字节上限不到 1 KB，新增内容写进 `library-scan-grouping.md` 并互相链接。

## 10. 风险

- **升级第一轮**：所有按艺人合并的范围要拆开。每页一个事务，写入量是范围数加值行数，不调用模型、不重新识别。测试代理用 300 张规模跑一次，记录耗时。
- **请求变碎**：一次最多 8 个范围，标签齐全的大曲库首次修正的请求数会增加，单次变小，总输入多出的主要是每次约 6,600 字的固定说明（有缓存）。换来的是一张失败不拖累整位艺人。
- **触发器**：0177 在范围表上有按语句刷新关注项的触发器。带走时批量写，不逐行写。
- 降级到旧版本后，旧代码会按艺人重新合并范围并重问，数据不损坏。
