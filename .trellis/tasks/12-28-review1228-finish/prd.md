# 收尾：撤销、艺人对应与过时合同

## 目标

清掉旧曲目后，专辑的 MusicBrainz 对应仍能撤销；艺人改到正确条目后，不再留着原来那个人的 Wikidata 资料；三处与代码不符的合同改正。

编号对应 `temp/curation-review-20261228/report.md`（在主仓库目录下，不入 Git）。证据见同目录 `reports/write.md`、`reports/id.md`。路径省略 `backend/internal/`。

## 要求

| 编号 | 级别 | 要做到 | 主要位置 |
| --- | --- | --- | --- |
| R27（报告 27） | 低 | 对应里的曲目或专辑组已被扫描清掉时，撤销其余仍在的对应；操作记录里照常显示可以撤销，预览不列已清掉的 | `curation/external_link_revert.go:46-51,239-258,262-305` |
| R33（报告 33） | 低 | 艺人的 MusicBrainz 编号换成另一个，而新条目没有 Wikidata 时，撤下和旧编号同一次写入的 Wikidata 对应，连同它带来的图片和简介；撤销这次更正时一并恢复 | `curation/artist_link.go:171-233`、`curation/artist_link_revert.go:159-265` |
| R37（报告 37） | 低 | 过时合同改成与代码一致 | `sources-contracts.md:38`、`curation-identification-contracts.md:93`（`sources-adapters-contracts.md:32` 随“识别”任务的 R3 改） |

## 不做

- 不改曲目移动、重扫、认领时保留对应的规则。
- 换掉 Wikidata 条目时不动 MusicBrainz 编号，原因见 design 第 2 节。
- 不清理已经留下的错误 Wikidata 对应：分不清是误留还是用户选定，用户再更正一次或撤销即可。

## 验收

- [ ] 3 首的专辑，对应写入后有 1 首被扫描清掉：操作记录显示可撤销，预览不列那一首，撤销后发行、专辑组和其余曲目的对应都去掉，也不为清掉的曲目写忽略记录。
- [ ] 对应里的对象全部清掉、发行还在时，操作不可撤销，原因与现在相同。
- [ ] 对应被别的操作改过时，仍返回 `409 revert_conflict`。
- [ ] 艺人从条目 X（带 Wikidata）改到条目 Y（没有 Wikidata）：X 的 Wikidata 对应、图片和简介都撤下；撤销后全部恢复，再撤销最初那次对应也成功。
- [ ] Wikidata 是后来单独填写的，改 MusicBrainz 编号时保留。
- [ ] 只换 Wikidata 条目时，MusicBrainz 编号保留。
- [ ] 撤销更正之前又填了别的 Wikidata 时，保留后填的，不报错。
- [ ] 两处过时合同与代码一致，`curation-write-contracts.md` 第 3.2 节、`curation-artist-contracts.md` 写明上面两条新规则。
