# 艺人治理按需刷新与核对走索引

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/governance-ops.md` 与 backlog G2、G4、G9（同一外部艺人）、G10。

## 目标

艺人合并核对、改名、合并、拆分预览的代价随“涉及的名字与发行”增长，不再随全库署名（20 万张时约 260 万条曲目署名）增长；目录写锁内不再做整库扫描。各操作的结论、写入结果、错误码与接口返回不变。

## 现状（快照 0197dae7，路径省略 `backend/internal/`）

- `catalog/governance/artist_candidate_evidence.go:48-90` `CheckArtistSeparation`：`routed_keys` 整扫 `artist_name_keys`；`credits` 对全部 `track_artist` 署名做四路 `COALESCE(ta.artist_id, ra.artist_id, binding.artist_id, k.initial_artist_id)` 后才与成员连接，艺人条件用不上索引。调用处：
  - `curation/artist_merge.go:56`：自动合并，先取目录写锁再核对（`:176-198`）。
  - `curation/verification.go:333,521`：模型核对的规划与写入各一次。
  - `catalog/governance/artist_candidate_external.go:107`：收件箱当前页每个“同一外部艺人”候选各一次，一页最多 50 个。
- 改名：`artist_rename.go:32` 取 `affectedArtistReleases` 的全部发行交给 `g.refresh`（`artist_state.go:250`）。后者先 `artistgraph.Refresh` 重建这些发行的署名路由、事实与候选信号，再 `RefreshProfiles`。撤销改名 `artist_revert.go:424,475` 同理。别名增删只调 `RefreshProfiles`（`artist_alias.go:125`）。
- 合并：`artist_merge.go:82-90,137` 刷新保留方加来源方的全部发行；路由变化只来自来源方的名字键与重定向。
- 拆分：`artist_split_scope.go:99` `buildArtistSplitPlan` 以 `ORDER BY 1,2,3,4,5,6 LIMIT 1000001`（`:183`）读出全部署名，读完才检查上限（`:200`）；`maxArtistTracks = 100000`（`artist_requests.go:20`），`countArtistParticipants`（`artist_participation.go:27`）已存在。
- 可用索引（0026）：`artist_name_keys_initial_idx`、`artist_name_bindings_artist_idx`、`artist_assignment_artist_idx`、`artist_credits_name_idx`；`artist_names` 有 `UNIQUE(key_id, spelling_hash)`。

## 要求

### R1 合并核对按名字键走索引

- `CheckArtistSeparation` 的 `credits` 先由成员反查名字键：`artist_name_keys.initial_artist_id`、`artist_name_bindings.artist_id`、`artist_assignment_overrides.artist_id`（曲目级与发行级）三路 UNION；再经 `artist_names.key_id` 与 `artist_credits_name_idx` 只取这些名字的署名；最后保留原来的四路 `COALESCE` 复核，确认署名确实路由到成员。任何路由到成员的署名，其名字键必在这三路的并集里，所以不会漏。
- `routed_keys` 同样从成员反查名字键，再用原条件复核。
- 三个结论（`suppressed`、`manual`、`together`）与错误码和改前相同。

### R2 收件箱“同一外部艺人”批量核对

- `artist_candidate_external.go:107` 把当前页全部艺人对一次核对完（R1 的写法推广到多对），不逐对执行。每对结论与逐对调用 `CheckArtistSeparation` 相同。

### R3 改名与合并只刷新受影响的部分

- 改名及其撤销：只调用 `RefreshProfiles` 和原有的别名、解析刷新，不再对名下全部发行执行 `artistgraph.Refresh`。
- 合并及其撤销：`artistgraph.Refresh` 只对来源方的发行执行，再对双方 `RefreshProfiles`。`planArtistMerge` 里对双方的 `affectedArtistReleases` 可以保留作计数上限，不再作为刷新范围。
- 前提要由测试证明：缩小范围后，`artist_effective_credits`、艺人事实与候选信号、`artist_profiles` 及其搜索投影，与“按原范围刷新”逐行相同。某个操作证明不了时保持原范围，报告写明原因（AG-A1）。

### R4 拆分先查上限

- `buildArtistSplitPlan` 先用 `countArtistParticipants` 检查 10 万首上限，超限时直接返回原来的错误，不读明细；没超限时读取方式与指纹算法不变，预览令牌不变（AG-A3）。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| AG-A1 | 改名、合并的刷新范围缩小必须有“逐行相同”的测试证明，证明不了的操作保持原范围 | 父任务 A20；投影错了是数据错误，比慢更糟 |
| AG-A2 | 合并、撤销合并、拆分的 10 万首上限不放宽；改名与撤销改名不再受它约束（实现后修订） | 上限限制的是一次治理事务要重算的发行与曲目；改名不再刷新发行，只刷新艺人资料，与本来就不受上限的增删别名同类。20 万张规模下作曲家等大艺人会超过 10 万首，留着上限只会让他们无法改名。前端只按错误码显示提示，没有预先判断 |
| AG-A3 | 拆分的指纹不改为边读边哈希 | 改算法会让升级前打开的预览令牌失效；先查上限已经挡住了大读取 |
| AG-A4 | 判断合并会不会改变整名保护时，连接符的模式放在 `catalog/metadata`、紧挨拆分规则，治理包引用它；测试守住模式覆盖全部分隔符 | 规则一处：拆分规则以后增减分隔符时，模式就在旁边，不会漏改；模式只可多不可少，多了只是退回原刷新范围 |

## 验收

- R1：样本覆盖四种路由来源（初始归属、绑定、曲目级覆盖、发行级覆盖），以及“并列署名”“分开决定”“忽略的名字对”。测试里保留改前的 SQL 作参照，多组艺人对的结论新旧一致；小样本 `EXPLAIN` 里不再出现 `artist_credits`、`artist_name_keys` 的顺序扫描。
- R2：一页 50 个候选只执行一次核对查询（计数手段自定），每对结论与逐对相同。
- R3：改名、撤销改名、合并（含双方在同一发行上并列、来源方带重定向和多个名字键）、撤销合并：先按新范围执行，再按原范围全量刷新一次，投影表没有差异。
- R4：超限时不执行明细查询、错误码不变；没超限时预览令牌与改前相同。
- 现有艺人治理、收件箱、模型核对、自动合并相关用例通过。
- 规范：`artist-contracts.md` 或 `governance-contracts.md`（刷新范围），`inbox-contracts.md`（批量核对）。

## 不做

- 不改合并证据规则、自动合并选保留方的规则、收件箱候选的生成与排序。
- 不做存疑项：忽略名字对时的核对、共同署名排除。
