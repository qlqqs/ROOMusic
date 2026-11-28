# 设计

分两条互不相交的改动线，分别在两个工作目录里实现，最后由主代理合入。

## 线 A：整理（`backend/internal/curation/`）

### R1 条码比对
- `program/match_album.go:70` `barcodeKey`：取数字后去掉全部前导 0。
  - 12 位 UPC、13 位 EAN、14 位 GTIN 补零后是同一个号，这样比对等价于按 GTIN-14 比。
  - 全 0 或空串返回空串，沿用"无条码不比"的现状。
- 只影响比对：`barcodeMismatch`，以及 `match_album.go:128`、`:545` 两处使用 `barcodeKey` 的地方。实现时逐一确认语义仍对。
- 查询键 `SearchBarcodes()` 不动。
- `MatchRuleVersion` 113 → 114（`program/worker.go:19`），沿用既有升级重查，不新增机制。
  - 升级重查覆盖认到组、版本存疑和冲突。
  - 《12 Memories》《甜蜜蜜》已是确切版本，只带"条码不符"标记：如果默认范围不重查它们，接受。验收以两张认到组的 Travis 为准，这两张会记在验收记录里。

### R2 ISRC 分散后的名字查询
- 专辑路径 `program/match_search.go:211-221`：`checkCandidates` 的结果唯一冲突码为 `isrc_spread`、且名字齐全时，和 `list_truncated` 一样置 `truncated = &m`，进入第 7 步名字查询。
- 合同第 63 行已有的取舍不变："名字查询给出匹配或明确冲突时采用新结论；没有候选时保留原步骤的结论、候选和快照"。用户选的"查不到就保持冲突"由这条落实。
- 断点恢复沿用截断的保存方式（`truncated` 与声纹状态）。
- 单曲路径不动：单曲 ISRC 走录音搜索，没有 `isrc_spread`。
- 判定函数可以改名为表达"可转名字查询"的意思，例如 `nameFallbackAllowed(m)`，代替 `onlyListTruncated` 在 ISRC 这一处的调用。声纹那一处（`:240`）仍只认 `list_truncated`。

### R4b 归组核对
- `curation/local_grouping.go:97-102`：真实曲号和碟号的判断放宽，`filename_fallback`、`vinyl_side` 等推断来源都允许改。
  - 推荐按 `Observations[...]` 的 inferred 标记判断，不再列来源白名单；实现时看清 `localTrack.Observations` 里有没有 inferred 字段，没有就扩白名单到 `filename_fallback`。
- 曲号同理。
- 这里不涉及 `LocalRuleVersion`：核对器放宽不改变触发条件。

## 线 B：扫描（`backend/internal/library/`、`backend/internal/catalog/ingest/`）

### R3 未下完的文件
- **判定：** 文件读出的开头一段全是 0，就判为"内容不完整"。
  - 开头长度在实现时取一个足以盖住文件头的值，例如 4 KiB。
  - 判定放在解析失败分支（`scan_pipeline.go:296`），只对 `ErrUnknownFormat` 做，不额外读文件。
- **处理：** 和"仍在写入"一样暂缓整个目录。
  - 复用 `waitingDirs` 和 `observeHeld` 与暂缓类型，例如新增 `ingest.HeldIncomplete`；能复用现有类型就不新增。
  - 诊断类型新增 `incomplete_file`，文字"文件不完整，可能还在下载"。
  - 目录里已入库的专辑保持旧状态，不新建，也不缩减曲目。
- **恢复：** 增量缓存不能把"开头为空"缓存成 unknown。`library-scan-incremental.md:21` 规定未知格式会缓存为 `c<CommonVersion>.unknown`。不缓存的话，文件补齐、mtime 一变就重新解析。
- **合同：** 改 `library-scan-pipeline.md`（第 13、28 行附近）和 `library-scan-contracts.md` 第 86 行的保底类别（是否加入 `incomplete_file`，按现有写法决定）。
- **前端：** 诊断类型如果有前端文案映射，交给主代理补；`backend/internal/library/scans.go:306` 也要看。

### R4a 文件名碟曲推断
- `catalog/ingest/filename_numbers.go:63-65`：只有两段数字紧挨着、分隔符中不含空白时（如 `1-02`、`1.02`、`1_02`），才记 `explicit_disc_track`。`2. 2 X 4` 这种分隔符含空白的，记 `disc_track`，经过目录多数保护（`:137-141`）。
- **升级：** `ingest.GroupingVersion` 10 → 11。`registerUpgradeScan`（`library/scans.go:567`）会自动补扫一次，《Load》因此改正。
- **合同：** `library-scan-grouping.md` 第 58、78 行附近，写明紧凑写法与带空白写法的区别，`GroupingVersion=11`。

## 兼容与回滚

- 没有迁移。
- 回滚就是回退镜像：规则版本回落后不会自动撤销新对应，与规则 113 一样。
- 部署前备份数据库，沿用部署流程。
- R3 改变的是未下完目录的入库时机，不影响已完整的目录。
