# 整理与扫描小修：条码前导 0、ISRC 分散改走名字查询、未下完的文件、Load 卡住

## 目标

2026-11-28 只读分析生产实例（55 张专辑，规则 113）发现四个问题，用户选择全部处理（选择框）。都按小修做，不改结构。

## 背景与证据

### R1 条码前导 0
- 数字版标签常写 14 位条码（GTIN-14），如 `00888072093256`；MusicBrainz 存 12 位 `888072093256`。
- `backend/internal/curation/program/match_album.go:70` 的 `barcodeKey` 只给 13 位且首位为 0 的条码去一个 0，14 位不处理，`barcodeMismatch`（同文件约 :88）因此判为不符。
- 查询路径能按条码查到，比对路径记 `barcode_mismatch`。
- 生产受影响 4 张：Travis《12 Memories》《Everything at Once》《Live at Glastonbury ‘99》、邓丽君《复黑王: 甜蜜蜜》。
- 后两张 Travis 因此只认到组；MusicBrainz 上分别有条码一致的 Digital Media 版 `42045cc8…`（Everything at Once）和 `948025d1…`（16 首，Live at Glastonbury ’99）。

### R2 ISRC 分散
- `match_lookup.go:216-241` `isrcReleaseList`：各首 ISRC 找到的发行没有交集时记 `isrc_spread`，在 `match_search.go:211-221` 直接返回冲突。
- 规则 111 只让 `onlyListTruncated`（`match_search.go:282`）改走名字查询。
- 生产 4 张冲突：《Good Feeling》、《White Light/White Heat (Deluxe Edition)》、邓丽君《复黑王: 难忘的一天》《复黑王: 水上人》。
- 用公开接口按名字试查：只有《Good Feeling》有同名专辑，但都是 12 首 CD，本地 13 首，至多按"完整前缀"认到组。其余三张按名字查不到对应版本。

### R3 未下完的文件
- 《L.A. Times》16 个 m4a 中 6 个开头全是 0：qBittorrent 预分配了完整大小，开头的分片还没下到。这 6 个文件最后写入在 03:13–03:19，扫描在 03:28。
- `backend/internal/library/scan_pipeline.go:296-301` 把解析失败按 `ErrUnknownFormat` 记成"不支持的音频格式"，只扣下单个文件（`HeldFile`）；其余 10 首照常建成专辑并送去整理。
- 已有"等文件写完"的机制：`waitUntil`、`waitingDirs`、`observeHeld`（`scan_pipeline.go:273-285`）。

### R4 Metallica《Load》
- **碟号推断错误（根因已查明）：**
  - 文件 `2. 2 X 4.flac` 的标签只有 tracknumber=2，没有碟号。
  - `backend/internal/catalog/ingest/filename_numbers.go:23` 的 `filenameLeadingNumbers` 把 `2. 2` 读成碟 2、曲 2。分隔符里有 `.`，就被归为 `explicit_disc_track`（`:63-65`），跳过了目录多数保护（`:137`）。
  - 结果碟号来源是 `filename_fallback`。
- **本地辅助搁置：**
  - 模型提交碟 1，被 `backend/internal/curation/local_grouping.go:100-102` 当作"真实碟号冲突"拒绝。那一行只放行 `model_inferred` 和 `default_fallback`。
  - 3 次对话共 9 次被拒，最后搁置。
- **查询出错：**
  - 声纹这一步，外部源回复 200 但解码失败，记为 `invalid_response`（`backend/internal/sources/request.go:480-483`，`backend/internal/curation/program/pass.go:714-724`）。
  - 重试 3 次后状态为 `query_error`，不再排队。日志里没有出错的请求。
  - 原因未定，可能和这张专辑碟号错乱后的结构有关。

## 需求

- **R1** 比对条码时去掉全部前导 0 再比，查询路径不变。规则版本升到 114，触发升级重查。
- **R2** 专辑 ISRC 步骤唯一冲突码为 `isrc_spread`、名字齐全时，和截断一样进入名字查询。名字查询给出匹配或明确冲突时采用新结论；查不到时保留 `isrc_spread` 冲突和候选，不降为未匹配（用户 2026-11-28 选择框决定）。
- **R3** 识别"开头为空"的未下完文件，按"仍在写入"处理：
  - 整个目录先不收，不建专辑，也不更新专辑；
  - 诊断写明"文件不完整，可能还在下载"；
  - 文件补齐后，下次扫描正常收入；
  - 真正不支持的格式仍按原样报告。
- **R4a** 文件名推断碟号时，`N. M 标题` 这种"点加空格"的写法不算明确的碟曲写法，要经过目录多数保护。`1-02`、`1.02` 这类紧凑写法照旧。已入库的错误碟号要随升级改正。
- **R4b** 归组核对中，从文件名推断的碟号、曲号不算"真实值"，模型可以改。标签写明的仍然保护。
- **R4c** R4a 上线、《Load》重新识别后：
  - 仍然 `invalid_response` 就复现请求查明原因；
  - 修法属于小修就一并修；
  - 超出小修，回来问用户。

## 验收标准

- [ ] A1 单测：`00888072093256` 与 `888072093256`、`0602527095202` 与 `00602527095202` 判为相同条码；不同条码仍判为不符。
- [ ] A2 规则 114 上线后，生产上《Everything at Once》《Live at Glastonbury ‘99》认到确切的数字版（`42045cc8…`、`948025d1…`）；四张都不再记 `barcode_mismatch`；错连为 0。
- [ ] A3 单测或集成：开头为空的文件让所在目录整体暂缓，诊断文字正确；文件补齐后能收入；真正不支持的格式仍记 `unsupported_format`。
- [ ] A4 单测：`2. 2 X 4` 在多数为"曲号. 标题"的目录里推断为碟 1、曲 2；`1-02 标题`、`1.02 标题` 仍是碟 1、曲 2。
- [ ] A5 单测：碟号来源为 `filename_fallback` 时，归组可以改；来源为标签时，仍然拒绝。
- [ ] A2b 单测：`isrc_spread` 后名字查询命中时采用新结论；没有候选时仍是 `isrc_spread` 冲突，候选保留。生产记录 4 张的新结论。
- [ ] A6 生产：《Load》所有曲目都在碟 1；整理状态不再是 `query_error`，或者已查明原因并写明。
- [ ] 测试只跑改动包的单测、依赖门禁和新写的定向集成用例，不跑整套或整包集成。

## 不做

- 不改条码的查询路径和别的冲突码。
- 下载客户端不接入，不读 qBittorrent 的状态。
- 专辑类型任务（`11-28-album-type`）往后排。

## 决定记录

- 四项全做，第 2 项先试名字查询（选择框，2026-11-28）。
- 第 2 项试查后仍做，查不到就保持冲突（选择框，2026-11-28）。
- 第 3 项未下完的目录整体暂缓（第一次选择框的选项说明，用户已选）。
- 规划审定方式：人工选择；用户 2026-11-28 回复“批准”，认可最终规划摘要。
