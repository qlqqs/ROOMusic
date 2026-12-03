# 设计：插件识别接入整理链

主体见父任务 [design.md](../12-03-plugin-source-curation/design.md) 第 3 节。本文补实现边界。

## 迁移（号取 main 当前值加一，带回退 SQL）

- `external_links.source` 的检查约束放开为 `^[a-z0-9._-]{1,64}$` 或 `^plugin:[a-z0-9-]{3,40}$`。
  - 回退时先删掉 `plugin:` 来源的对应，再恢复约束。
- `curation_work_states.subject` 的检查约束加 `plugin_release`。回退时删掉这一主题的行。
- 同步诊断样本的 `migration_version`。

## 队列

- `curation.ProgramQueueSubjects` 加 `plugin_release`；进度结构随数组长度自动多一项，前端进度行与文字同步加。
- 投影：在 `queue_projection.go` 为满足父任务设计 3.1 条件的发行写 `plugin_release` 行。
  - 输入摘要取：发行识别摘要、启用识别插件的“编号 + SHA-256”有序列表、`PluginMatchRuleVersion`。
  - MB 的 `release` 状态变化时触发重新投影：MB 后来认出时，`plugin_release` 行置为完成。
- 领取与处理：`processQueueItem` 分派到新文件 `plugin_route.go`。
  - 游标存在 `result` 里：当前插件、当前路、已用调用数、各插件的出错状态。
  - 中断后从游标接着做，已完成的请求走缓存。
- 来源暂停：插件请求返回稍后再试时，沿用现有来源退避；整项记稍后重试，`result.retry.source` 为该插件。

## 三条路的实现

- 新文件 `backend/internal/curation/program/plugin_match.go`。输入 `catalog.CurationEvidence`、插件的 `AlbumFinder` 或 `TrackFinder`，输出 `MatchResult`，`Source` 为 `plugin:<id>`。
- **专辑名查专辑**：
  - 查询词用 MB 名字查询的同一组有效文字（人工、修正、扫描），去版本后缀的放宽规则与 MB 一致；
  - 摘要先按碟数、曲数在本地筛，再按候选顺序读至多 3 张。
- **曲名反查**：
  - 从真实曲名中取前两首有时长的；
  - 两次 `track_search` 的候选取共同 `album_id`，没有共同的就停（未匹配）。
- **散曲**：沿用 MB 散曲的筛选口径（标题、艺人、时长在严格线内），恰好一个通过才建曲目级对应。
- **结构判定**：
  - 从 `match.go` 等处抽出与来源无关的判定函数，输入 `sources.Release`；
  - MB 调用处改为调用抽出后的函数；
  - 用现有 MB 规则测试对照行为不变：不新增 MB 用例，只跑现有的相关包单测。
- **调用计数**：每个插件每张发行一个计数器，用 `album_search`、`track_search`、`album_tracks` 的实际调用数累计（缓存命中不计）。

## 写入

- 新文件 `backend/internal/curation/program/plugin_write.go`。
  - 生成 `curation.LinkRequest{ExternalSource: "plugin:<id>"}`：专辑级 `release` 链接、曲目级 `track` 链接（按碟号、曲序对位）。
  - 字段意图复用 MB 已有的字段推导：从 `sources.Release` 推导 D3 字段集，经 `curation.Writer` 写入，`WriterLevel: LevelProgramExternal`。
  - 部分覆盖或版本存疑只写封面所需的对应和年份。
- **快照**：`album_tracks` 规范化后的 JSON 存 `external_snapshots(source, 'release', album_id, 'album_tracks')`；字段行带快照编号，对应撤下时随之撤下。
- **结论**：`curation_release_match_results(release_id, 'plugin:<id>')`，字段与 MB 的一致：状态、原因、冲突、候选、快照编号、版本存疑。
- **不做**：不调 `identifyArtists`、`planGroup`、整张并入、`curation_match_names`。

## 来源审计（I6）

按父任务设计 3.4 的清单逐处修改或注明。在 `.trellis/spec/backend/curation-contracts.md` 加一节，列出每处读 `external_links` 的来源范围。规则：MB 专有的必须带 `source='musicbrainz'`；与来源无关的写明理由。

## 列表

- `backend/internal/curation/unmatched.go` 与有冲突列表的查询加 `NOT EXISTS (… status='matched')`（任何来源），计数同步改。
- 专辑详情的匹配结论接口已按来源出行，补插件显示名（从来源声明取）。

## 规则版本

- `PluginMatchRuleVersion` 从 1 起，独立于 MB 的 `MatchRuleVersion`。
- 重判：插件版本或规则版本变化时，对未匹配、有冲突项先用 `external_snapshots` 里该插件的快照重新判定，结论会变的才重新请求。
