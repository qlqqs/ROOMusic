# DFF 读取属性块内的 ID3 标签

## 目标

SACD Ripper 等工具把 ID3 标签写在 DFF 的 `PROP`（`SND `）块里，不在文件顶层。现在解析器只在顶层找 `ID3 ` 块（`library/parser/dff.go` 的 `readDFFTags`），这类文件一个标签都读不到，标题、艺人、音轨号只能从文件名推断。DST 与未压缩 DFF 都受影响。

## 背景

- 真实样本：生产曲库 `Unknown Artist - 似是故人來(梅艷芳).dff`（SACD Ripper 0.21，DST），`PROP` 内依次是 `FS  `、`CHNL`、`CMPR`、`ABSS`、`LSCO`、`ID3 `，ID3 含 TCON、TYER、TDAT、TRCK、TSSE。当前解析结果 RawTags 为空、track=1（文件名推断）。
- FFmpeg（`libavformat/iff.c` 的 `parse_dsd_prop`）读取的正是 `PROP` 内的 `ID3 `；DSDIFF 1.5 规范把 `ID3 ` 定义为顶层块。两种位置都存在于真实文件中。
- `dsdio.Probe` 遍历 `PROP` 时忽略不认识的子块，不受影响。

## 需求

- R1 `readDFFTags` 同时识别顶层和 `PROP`（类型为 `SND `）内的 `ID3 ` 块，复用现有 `readDSDID3`。
- R2 两处都有 ID3 时以顶层为准（规范位置），忽略 `PROP` 内的，不报错；同一位置出现两个 `ID3 ` 仍按现有规则报错。
- R3 DIIN 规则不变：ID3 字段优先，DIIN 只填空缺。
- R4 `.dff` 解析版本从 2 升到 3（解析结果变化，已入库 DFF 需重读标签）。升级后每个曲库根首次增量扫描会退回整根扫描，写进发版说明。

## 验收标准

- [ ] AC1 `PROP` 内带 ID3 的 DFF（未压缩与 DST 各一）解析出 ID3 中的标题、艺人、音轨号、年份、流派，RawTags 含对应帧。
- [ ] AC2 两处都有 ID3 时取顶层的值；只有顶层时行为不变。
- [ ] AC3 `PROP` 内重复 `ID3 ` 报错。
- [ ] AC4 `parser.CacheVersion(".dff")` 为 `c11.f3` 对应的版本；版本测试更新。
- [x] AC5 用生产样本只读复核：读出 TRCK=6、TYER=2013、TCON=Rap，与 ID3 一致（样本 ID3 无标题、艺人帧）。
- [ ] AC6 `dsd-contracts.md` 写明两种 ID3 位置与优先级。

## 不做的事

- 不改 DSF 标签读取；不改 Probe。

## 决定记录

| 日期 | 决定 | 依据 |
| --- | --- | --- |
| 2026-12-08 | 现在修，与 DST 一起推送 | qlqq 选择框选择“现在修”“修完标签一起推送” |
| 2026-12-08 | 两处都有 ID3 时取顶层 | 技术细节由主代理定：顶层是规范位置；交付时说明 |
| 2026-12-08 | 轻量任务，只有 PRD | 改动限于 parser 一个函数、版本号与测试；qlqq 在选择框中已确认范围 |
