# 专辑类型：技术设计

## 1. 值的形状

- 字段名 `album_type`，列表值，与流派同类：元素取自 MusicBrainz 类型表，大小写按下表。
  - 主类型：`Album`、`Single`、`EP`、`Broadcast`、`Other`。
  - 副类型：`Compilation`、`Soundtrack`、`Spokenword`、`Interview`、`Audiobook`、`Audio drama`、`Live`、`Remix`、`DJ-mix`、`Mixtape/Street`、`Demo`、`Field recording`。
- 两张表没有重名，所以一个列表就能分出主副：
  - 至多一个主类型，可以没有（MusicBrainz 有只带副类型的组）；
  - 副类型不重复。
- 规范顺序：主类型在前，副类型按上表顺序。写入口统一规范化，比较和显示都用规范形式。
- 显示：同 MusicBrainz 网站，用 ` + ` 连接，如 `Album + Compilation + Live`。
- 类型表放在 `catalog` 包，写成一处常量。前端抄一份，用于选择框和解码校验。
  - 接口不下发类型表，两边各自维护；
  - 合同测试核对两份一致。

## 2. 存储（新迁移 0115）

- `releases.album_types TEXT[] NOT NULL DEFAULT '{}'` 存扫描值，来自本地标签。
- `release_corrections`、`release_auto_values`：
  - 字段 CHECK 加 `'album_type'`；
  - 值 CHECK 让 `album_type` 与 `genre` 一样走 `list_value`，基数 1–13（1 个主类型加 12 个副类型），不含 NULL。
- `release_effective` 视图加 `album_types` 列。取值先后与流派相同：人工修正，然后自动值，然后扫描值；`null` 修正得空数组。
- 写 down 迁移。
- 词表校验只在 Go 里做，库里只约束形状。

## 3. 三层来源

### 3.1 扫描（标签补缺）

- 读 `RELEASETYPE`、`RELEASE_TYPE`、`MUSICBRAINZ ALBUM TYPE`、`MUSICBRAINZ_ALBUMTYPE` 这几个键，`scan_tags.go:82` 现有的 bootleg 判断保留。
- 解析：
  - 多值标签逐值读；
  - 单值按 `;`、`,`、`/` 切分，但先整体认 `Mixtape/Street`；
  - 不分大小写，对到类型表后转成规范写法；
  - 对不上的词丢弃，如 `official`、`bootleg`、`promotion`。
- 一张专辑各曲目的值不一致时，沿用其他发行字段在 ingest 里的合并与判定方式，`edition` 和 `media_type` 怎么做就怎么做。
- 提高 `parser.CommonVersion`，让已扫描的曲库重新解析一次，读出类型标签。
- 不读 `ISSINGLE`、`LIVE`、`ISSOUNDTRACK`、`ISEXTENDEDPLAY`，也不从标题后缀（`- Single`、`- EP`）推断。

### 3.2 外部值（MusicBrainz 优先）

- 认到版本时，取 `sources.Release.Group.PrimaryType` 与 `SecondaryTypes`。
- 认到组时：
  - `MatchResult` 新增组类型两项，在 `match_album.go:610` 附近与 `GroupTitle` 一起取 `rows[0].Group`；
  - 组类型缺时，沿用 `match_selection.go:208`、`release_route.go:157` 补查首发日期的那次发行组查询。把它扩成返回首发日期加类型，不多发请求。
- 在 `missingFields` 里写 `album_type`：
  - 不看扫描层有没有值，扫描值来自标签，MusicBrainz 优先；
  - 只要没有人工修正、没有更高级的自动值就写；
  - 规范化后为空不写；
  - 沿用 suppression 检查。
- 外部值撤销后回到扫描值，这是现有自动层行为，不另做。
- 部分覆盖（`partial_subset`/`partial_superset`）目前只写年份。类型属于发行组，这两种情况也写。

### 3.3 人工修正

- `catalog.CorrectableFields` 加 `{Name: "album_type", Label: "专辑类型"}`，标成列表字段：
  - 如果现在靠字段名是不是 `genre` 判断列表，改成字段上的标记；
  - 流派的元素上限和合并规则不变。
- 校验：元素必须在类型表里，至多一个主类型，去重后按规范顺序存。违反时用现有的字段校验错误返回，错误码不新增。
- 管家的发行字段工具（`governance/stewardtools/tools.go:59` 的字段表）同步加上 `album_type`。修正记录、撤销、操作历史走现有通用路径。

## 4. 已匹配发行的补齐

- 规则升级重查只覆盖未匹配、冲突和组级匹配。已认到版本的发行要单独补一次。
- 做法：程序整理里加一个带版本号的一次性补齐项。
  - 补齐对象：有 MusicBrainz 发行组关联、没有 `album_type` 自动值、也没有人工修正的发行。
  - 取值先后：
    1. 先用已缓存的发行数据（`CachedReleaseCredits`，`release_state.go:80`）里的组类型；
    2. 缓存里没有，再按组编号查一次发行组，走现有队列和额度；同组的多个发行只查一次。
  - 结果写成外部自动值，来源说明写“MusicBrainz 发行组类型”。
  - 完成后记版本，不重复跑。
- 补齐不改匹配结果，不触发重新匹配。

## 5. 接口与前端

- 发行详情和版本列表里各个 release DTO 加 `album_types: string[]`，上限 13。`corrected_fields`、`auto_fields` 可以含 `album_type`。
- 修正接口的字段列表多一项 `album_type`，值为字符串列表，同流派。
- 前端：
  - `CORRECTABLE_FIELDS` 加 `album_type`；
  - `releaseFacts` 加一行“类型”，`field: "album_type"`，值用 ` + ` 连接，空时不显示，标记沿用 FieldMarkTag；
  - 编辑对话框：主类型单选下拉，可选“无”；副类型多选标签；仍是“扫描值 / 自定义 / 留空”三选一。
- 不改版本对比表、页头、版本切换标签、艺人页、专辑列表。

## 6. 不动的部分

- 修正层的 `album_type`（`fill_verify.go`）仍只供识别，不写显示层。
- `match_differences.go:15` 的单曲收紧继续读 `r.Group.PrimaryType`，不读存下的值。
- 不提高 `MatchRuleVersion`，匹配规则没有变化。

## 7. 上线与回退

- 上线时：迁移 0115 加列，触发一次全量重新解析，并在后台补齐已匹配的发行。
- 回退：down 迁移去掉列和 CHECK 项，删掉 `album_type` 的修正与自动值行，恢复视图。
