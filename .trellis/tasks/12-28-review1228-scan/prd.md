# 扫描输入、读不了的文件与全库重做

## 目标

一个异常标签、一个读不了的文件，只影响它自己；同目录、同专辑和全库其余内容照常入库、整理和重做。

编号对应 `temp/curation-review-20261228/report.md`（在主仓库目录下，不入 Git）。证据见同目录 `reports/main.md`。路径省略 `backend/internal/`。

## 已定

专辑里有文件读不了时，**先整理能读的**（2026-12-28 用户选定）：其余歌曲照常识别、补封面和歌词，坏文件修好后自动重认。修好之前可能先对到一个少一首的版本。正在下载、大小还在变的文件不受影响，继续等。

## 要求

| 编号 | 级别 | 要做到 | 主要位置 |
| --- | --- | --- | --- |
| R5（报告 5） | 高 | 标签里的总曲数、总碟数超出 32 位整数时按没有处理；库里已经存下的坏值也不再让整理的第一步报错 | `library/parser/scan_tags.go:120-132`、`curation/fill_input.go:120` |
| R6（报告 6） | 高 | 曲号、碟号超出范围按没有处理；艺人标签里的零字节按多值分隔；仍然存不进去的，只暂缓这一个文件，扫描照常完整 | `library/parser/tags.go:35-38`、`library/parser/artist_evidence.go`、`library/scan_pipeline.go` 的 `stage`、`catalog/ingest/staging.go:38-92` |
| R12（报告 12） | 中 | 署名标签编码错误、超过 4096 字节或一首超过 100 项时，只处理出问题的那一条，歌照常入库 | `catalog/metadata/artist_evidence.go:22-32`、`library/parser/artist_evidence.go:33-38`、`library/parser/cue.go:363`、`catalog/ingest/organizer.go:995`、`catalog/ingest/persist_children.go:49`、`library/scanner.go:982` |
| R13（报告 13） | 中 | 按上面的决定：读不了的文件、有错的 CUE、读不了的子目录不再挡住专辑确认 | `library/curation_observations.go`、`library/scan_pipeline.go`、`catalog/ingest/confirmation_scan.go` |
| R10（报告 10） | 高 | 全库重做的每一步只等能处理的专辑；个别文件或目录失败不让重做失败 | `curation/redo_stages.go:191-215,264-273,319-337`、`curation/unlisted.go:118` |
| R32（报告 32） | 低 | 成功但只覆盖专辑一部分目录的扫描，不清掉未确认专辑的重试时间 | `catalog/ingest/confirmation_scan.go:138` |

## 不做

- 不改「先撤旧对应再扫描」的次序（[ADR 0013](../../../docs/architecture/adr/0013-library-fresh-redo.md)）。
- 不改缺失对账、目录签名和增量跳过的条件。
- 不提高每首 100 项、每项 4096 字节的上限。
- 不升 `parser.CommonVersion`：升级后全库重读对大曲库代价太大，只重读存过坏值的文件。
- 不在专辑页提示有文件读不了（用户 2026-12-28 选定），扫描报告照旧列出。

## 验收

- [x] 总曲数写成 `1/99999999999` 的文件和正常专辑同库：两张都有待办、都能整理；库里预先存着这个坏值时也一样。
- [x] 曲号、碟号超大的文件正常入库，曲号按没有处理；同目录已删除的文件照常标为缺失。
- [x] 艺人标签带零字节、GBK 字节、5000 字节、120 位演奏者的文件都入库，主艺人保留，扫描状态 `succeeded`，一起扫描的正常专辑照常确认。
- [x] 解析缓存里存着超大曲号时，升级后的增量扫描重新解析那个文件，不重读其他文件。
- [x] 12 首里 1 首读不了：专辑按 11 首确认并进入整理；文件修好后重新扫描，专辑重新进入识别。
- [x] 整轨加有错的 CUE：按一首歌的专辑整理，CUE 修好后变成分轨专辑。
- [x] 文件大小还在变、刚写入不久、内容全零的专辑仍不确认。
- [x] 库里有读不了的文件时，“已定的保留”“已定的也重来”都能走完，走完后可以手工修改。
- [x] 库里有内容全零的文件，或某个根目录已停用且专辑未确认时，重做也能走完，那张专辑之后由日常整理处理。
- [x] 重做期间有一张专辑保存失败，重做继续；根目录不可用时仍然失败。
- [x] 合同同步：`curation-contracts.md` 第 4.2 节、`curation-redo-contracts.md` 第 6 节、`library-scan-pipeline.md`、`library-scan-tags.md`、`artist-contracts.md` 第 3 节。
