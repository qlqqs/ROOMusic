# 专辑类型：存 MusicBrainz 发行组类型并显示，人工可改

## Goal

专辑页能看出一张专辑是录音室专辑、单曲、EP、现场专辑还是合辑等。类型沿用 MusicBrainz 发行组类型的英文写法。

## 决定（2026-11-28，用户逐项选定）

- 存 MusicBrainz 发行组的主类型和副类型，按英文原文显示。写法与 MusicBrainz 网站一致，主副类型用 ` + ` 连接，如 `Album`、`EP`、`Album + Live`（2026-11-28 用户改定，不用 ` · `）。
- 显示在专辑页右侧的“发行信息”/“此版本”里。
- 人工可以修改，从 MusicBrainz 类型表里选：
  - 主类型单选：Album、Single、EP、Broadcast、Other；
  - 副类型多选：Compilation、Soundtrack、Spokenword、Interview、Audiobook、Audio drama、Live、Remix、DJ-mix、Mixtape/Street、Demo、Field recording；
  - 表外写法不接受。
- 来源先后：
  - 没认到 MusicBrainz 时，用本地类型标签（`RELEASETYPE` 等）补缺，只收能对上类型表的值，按标准写法显示；
  - 认到之后以 MusicBrainz 为准；
  - 人工修改高于两者。

## 已查实的现状

- MusicBrainz 发行组的主类型、副类型已经读入 `sources.Group{PrimaryType, SecondaryTypes}`（`backend/internal/sources/musicbrainz/project.go:16`），但没有保存。只有两处用到：
  - `match_differences.go:15`，单曲收紧；
  - `model_hints.go:428`。
- 组级匹配只带回组名和首发日期（`match.go:29`）。首发日期缺时会补查发行组（`match_selection.go:208`、`release_route.go:157`）。
- 本地类型标签只用来判断 bootleg（`backend/internal/library/parser/scan_tags.go:82`）。
- 修正层抄出的 `album_type` 只供识别（ADR 0010 第 3 节）。
- 外部值经 `missingFields` 写成自动值（`backend/internal/curation/program/enrich.go:75`）。可修正字段登记在 `catalog.CorrectableFields`（`backend/internal/catalog/fields.go:27`）。
- 编辑对话框里，每个字段三选一：扫描值、自定义、留空（`frontend/src/features/governance/field-draft.ts`）。

## Requirements

- R1 存储：专辑类型是发行字段 `album_type`，取值为类型表元素的列表，至多一个主类型，按规范顺序存放。分三层，先后为：人工修正，然后自动值，然后扫描值。
- R2 扫描：从本地类型标签读出类型，不分大小写，对不上的词丢弃，原有 bootleg 判断保留。已扫描的曲库在升级后重新解析一次。
- R3 外部值：
  - 认到版本或认到组时，都写 MusicBrainz 的组类型；
  - 扫描值不挡外部值；
  - 人工修正不被覆盖；
  - 组类型缺时，沿用补查首发日期的同一次查询，不多发请求。
- R4 补齐：已经认到版本的发行，升级后在后台补一次类型，不改匹配结果。
  - 先用缓存；
  - 缓存里没有再查，同组只查一次，走现有额度。
- R5 人工修改：
  - 编辑发行信息里加“专辑类型”：主类型单选，可以选“无”；副类型多选；
  - 仍是扫描值、自定义、留空三选一；
  - 后端拒绝表外值和多个主类型；
  - 管家的发行字段工具同步支持。
- R6 显示：发行信息里加一行“类型”，值用 ` + ` 连接，同 MusicBrainz 网站，没有值时不显示这一行。人工改过或自动补的，照现有方式加标记。

## Acceptance Criteria

- [ ] A1 认到版本的发行，类型等于 MusicBrainz 组类型，规范顺序，例如 `["Album","Compilation","Live"]`。
- [ ] A2 认到组的发行同样写入类型；组类型缺时只多一次发行组查询，与首发日期共用。
- [ ] A3 本地标签 `album; live` 与 `Album/Live` 都读成 `["Album","Live"]`。`Mixtape/Street` 整体识别。`official`、`bootleg` 被丢弃，bootleg 判断不变。
- [ ] A4 标签写 `single`、MusicBrainz 是 `Album` 时，显示 `Album`；外部值撤销后回到 `Single`。
- [ ] A5 人工设成 `["EP"]` 后，再次匹配不覆盖；改回“扫描值”后显示下一层的值。
- [ ] A6 修正接口拒绝 `["Album","Single"]` 和表外值 `["Live Album"]`，用现有的字段校验错误返回。
- [ ] A7 已认到版本、没有类型的发行，补齐后有类型。
  - 缓存命中时不发请求；
  - 同组的两个发行只查一次；
  - 匹配结果不变。
- [ ] A8 发行信息显示“类型：Album + Live”，没有值时不出现这一行；自动值、人工值带现有标记。
- [ ] A9 编辑对话框能选主类型和副类型，提交出规范列表；能选“留空”和“扫描值”。
- [ ] A10 生产验收：
  - 重新解析和补齐都完成；
  - 抽查单曲、EP、现场专辑各一张，以及一张未匹配但带标签的专辑，显示正确；
  - 错连为 0。

## Out of Scope

- 艺人页按类型分栏，专辑列表按类型筛选（用户定为先不做）。
- 修正层抄出的 `album_type` 进显示层（ADR 0010 规定只供识别）。
- `ISSINGLE`、`LIVE`、`ISSOUNDTRACK`、`ISEXTENDEDPLAY` 这类标签，以及从标题后缀 `- Single`、`- EP` 推断类型。
- 版本对比表、页头、版本切换标签里显示类型。

## 规划决定记录

- **路线：** 人工选定。产品取舍由用户逐项在选择框里定；技术设计由主代理写在 `design.md`，执行计划写在 `implement.md`。
- **状态：** 用户于 2026-11-28 批准最终规划（显示写法改为 MusicBrainz 的 ` + ` 之后）。
