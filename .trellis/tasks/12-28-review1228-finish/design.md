# 设计

## 1. 撤销对应时跳过已不存在的对象（R27）

扫描清掉替代过的旧曲目时，会一并删除它的外部对应（`catalog/ingest/replaced_sources.go:110-122`、`remove_root_references.go:30-32`）；专辑组清空时同样。艺人行不会删除，发行不在时撤销本来就返回冲突。所以只需要判断两类对象：曲目和专辑组。

在 `external_link_revert.go` 写一段 SQL 条件，三处共用：

> 对象是曲目而 `tracks` 里没有，或对象是专辑组而 `release_groups` 里没有。

- `Revert`：循环前先滤掉这些对应。滤完一项不剩时，普通撤销仍返回“外部对应已移除”；强制撤销和全库重做照旧继续。
- `Describe`：现在的查询只返回“归属不是本操作”的对象，读不到行就当作可以撤销。改成按操作汇总仍在的对象：全部仍归本操作，或只有艺人对应被 `artist_link` 改写，才可以撤销；一个对象都不剩时不可撤销。改写后 `d.Revertible` 的初值为 false，由查询结果置真。
- `PreviewRevert`：同样滤掉。
- 不为清掉的对象写忽略记录，也不计入 `skipped_artist_links`。

操作记录里的 `links` 保持写入时的原样，历史不改。

## 2. 换掉 MusicBrainz 编号时撤下旧的 Wikidata（R33）

`writeArtistLinks` 遇到新条目没有给出的来源就跳过，于是旧编号带来的 Wikidata 留了下来，图片和简介继续从那里取。

规则：**MusicBrainz 编号被换成另一个，新条目没有给出 Wikidata，且现有的 Wikidata 对应与被换掉的编号由同一个操作写入时，撤下它。** 用已有的 `RemoveLink`，只看这位艺人自己的行，不动并入方的对应。之后 `clearUnlinkedMedia` 按现有规则清掉失去依据的图片和简介，并存进前态。

只做这一个方向。反过来“换 Wikidata、撤 MusicBrainz”不能做：MusicBrainz 对了、它给的 Wikidata 错了时，用户会先填 MusicBrainz 再单独填 Wikidata；如果后一步撤下 MusicBrainz，这两个正确的编号就永远放不到一起。

**撤销**：`artistLinkKind.Revert` 现在只走 `after.Links`，被撤下的那条不在其中，不会恢复。循环之后补一步：前态里有、后态里没有的来源，写回原来的行。

- 沿用 `artistLinkWriterActive`：原写入操作已撤销的不恢复。
- 这期间又填了别的编号时保留后填的（`ON CONFLICT DO NOTHING`）。
- 写回的是整行，编号和操作编号不变，所以再撤销最初那次对应也能成立。
- `lockArtistLinkRestoreOperations` 已经锁住前态里全部原操作，不用改。`artistLinkRevertConflicts` 只核对本操作写入的行，也不用改。
- `removeArtistLinkMedia` 和图片、简介的恢复照旧。

`PreviewRevert` 同样补上这一条：`before` 为空、`after` 为要恢复的编号。

操作记录的摘要不加字段：现有文字已写明“同时移除 1 张图片、1 份简介”。

## 3. 合同（R37）

| 文件 | 改法 |
| --- | --- |
| `sources-contracts.md:38` | “MusicBrainz 固定首位”改成默认首位、可与插件一样移动，它的位置只影响外部字段的显示先后（与 `curation-artist-contracts.md:29` 一致） |
| `curation-identification-contracts.md:93` | `candidates_revoked` 的 `unmatched` 不按 90 天重查，只随本地变化、规则升级和手动重查；`ambiguous_editions` 的冲突仍按 90 天 |
| `curation-write-contracts.md` 第 3.2 节 | 补一句：扫描清掉曲目或专辑组时对应一起删除，撤销按仍在的对象进行 |
| `curation-artist-contracts.md` | 写明第 2 节的规则和撤销行为 |

## 风险

- `Describe` 一次处理整页操作，改写后仍须是一次查询。
- 强制撤销（全库重做方式二）走同一循环，滤掉的对象不能再写忽略记录，否则会留下指向不存在曲目的行。
