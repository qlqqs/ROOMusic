# 设计：介质家族、数字版选版、介质显示

## 1. 后端：介质家族（程序整理层，`backend/internal/curation/program`）

### 1.1 对照

新增 `match_media.go`，只放纯函数：

- `localMediaFamily(value string) mediaFamily`：本地值不区分大小写，去首尾空白后归一。
  - `web`、`web-dl`、`webdl`、`download`、`digital`、`digital media`：归为 `digital`；
  - `cd`、`compact disc`：归为 `cd`；
  - `vinyl`、`lp`：归为 `vinyl`；
  - `sacd`、`hybrid sacd`、`shm-sacd`：归为 `sacd`；
  - 其他：归为空，表示不在表里。
- `externalMediaFamily(format string) mediaFamily`：MusicBrainz 格式名。
  - `Digital Media`：归为 `digital`；
  - 含 `SACD`：归为 `sacd`，要先于 CD 判断；
  - 含 `CD`：归为 `cd`，包括 Enhanced CD、HDCD、SHM-CD、Blu-spec CD、CD-R、8cm CD；
  - 含 `Vinyl`：归为 `vinyl`，包括 7"、10"、12" Vinyl；
  - 其他：归为空。
- `releaseHasMedia(e, r) bool`：本地值在表里时按家族比；不在表里时退回原来的 `sameText`。

### 1.2 冲突（不变）

`match_album.go:165` 的 CD 判断保持原样：本地 CD、外部没有任何格式名含 CD 的介质才冲突。这样 Hybrid SACD 的 CD 层仍算有 CD，行为与 112 相同。

### 1.3 选版

`localVersionMatches(e, r)`（`match_differences.go:66`）拆成两部分：

- `localVersionMatchesWith(e, r, useMedia bool)`：版本词、扫描版本词照旧比对；介质条件改用 `releaseHasMedia`，`useMedia=false` 时跳过介质这一条。只剩介质一条而又被跳过时，返回 false，即没有版本线索。
- 用于一组候选的版本挑选 `versionCandidates(e, rows) []int`：
  1. 先按 `useMedia=true` 筛；
  2. 本地家族是 `digital`、第一步一个都没筛出来、并且候选里没有任何数字版时，改按 `useMedia=false` 再筛一次。

调用处：

- `match_album.go:478`：用 `versionCandidates` 算出 `versions`，其余逻辑不变：确切命中优先，否则唯一版本线索且不是只认到组的，选这一版。
- `match_snapshot.go:269`：摘要直接认组前数版本线索命中数，同样用 `versionCandidates` 的结果计数。命中 1 版时不走直接认组，进入详情核对，与现在一致。
- `model_editions.go:104`、`:119`：只读保留的模型线索换版。同样换成按家族比对，以免同一条规则两种行为。改动只是函数替换。

发行组搜索路径（`match_search_groups.go`，读够两版就停）不改：没读完全部版本时不能断定数字版唯一，仍只认到组。

### 1.4 规则版本

`worker.go:19` 的 `MatchRuleVersion` 从 112 升到 113。升级重查沿用 P2：组级与版本存疑的匹配每次升级都重查；`finishEditionUpgrade` 在同组认到确切版本时换版（P2b）。不需要迁移。

### 1.5 规范与 ADR

- `.trellis/spec/backend/curation-contracts.md:71` 补一句：介质按家族比对；本地数字版只缩小范围，候选里没有数字版时不作条件。同时登记规则版本 113。
- ADR 0010 第 7 节“版本线索暂不用于选版”注明：介质从规则 113 起参与选版，地区、版本词以外的线索仍未使用。

## 2. 前端：显示（`frontend/src/features/catalog`）

- `format.ts` 新增 `mediaText(value: string): string`：与后端相同的本地归一表。
  - 数字显示 `Digital Media`，`cd` 显示 `CD`，`vinyl` 显示 `Vinyl`，`sacd` 显示 `SACD`；
  - 不在表里的原样返回。
- **侧栏** `releaseFacts`：来源类型和介质类型都按 `mediaText` 显示。
  - 两者显示名相同时，只出一条，标签“介质”，`field` 取 `media_type`，保持治理入口；
  - 只有一个有值时，用各自原来的标签。
- **版本切换标签** `version-nav.tsx:33`：`kind` 经 `mediaText` 显示。
- **对比版本** `comparison.ts:78`：两行都经 `mediaText` 显示；每个版本两者显示名都相同时，去掉“来源类型”一行，“介质类型”一行改名为“介质”。
- 存储值、接口和解码器不变，只改显示。

## 3. 兼容与回滚

- 没有表结构变化。回滚就是部署回 112 的镜像。
  - 113 认到的确切版本保留，因为 112 不会主动撤；
  - 如需撤，按已有的规则升级撤回路径处理。
- 前端只改显示，没有接口变化。

## 4. 风险

- **数字版选错版本：** MusicBrainz 上一张专辑常有好几条数字版，按设计这时留在组级。只有一条数字版时才选它，它可能是某个地区的数字版。错选的后果是条码、厂牌补成那一版的，但组是对的。验收时逐张核对。
- **标签原文写得乱：** 不在表里的原文继续按文字比对，不会比现在更差。
