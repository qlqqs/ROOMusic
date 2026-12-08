# DFF 支持 DST 压缩

## 目标

DST 是 SACD 使用的无损压缩，常见于 SACD 抓轨得到的 DFF。现在这类文件扫描时报“不支持的音频格式”，不能入库或播放。本任务用 Go 内置的 DST 解码器解出 DSD 数据，接到现有的 DFF 处理流程上，让 DST 文件和未压缩 DFF 一样能扫描入库、播放、跳转、做 CUE 分轨和后台分析。

## 背景与已确认的事实

- 现状：`playback/dsdio/dff.go:97`、`:164` 遇到 `DST ` 块或 `CMPR=DST ` 时返回 `UnsupportedEncodingError`。扫描把它映射为 `unsupported_format`（`library/scan_pipeline.go:286`、`:439`），渲染映射为不可渲染（`playback/render_source.go:146`）。合同见 `.trellis/spec/backend/dsd-contracts.md` 第 1 节和第 75、77、89 行。
- DSD 数据经 `dsdio.Reader` 读出后，由 `dsdpcm` 转成 PCM 供播放（`render/decoder_dsd.go`）、后台分析（`playback/analysis_dsd.go`）和指纹（`playback/fingerprints.go`）使用。现在所有 DSD 都转成 PCM 输出，设备能力里的 DoP/原生 DSD 还没有实现（`devices/output.go:63` 固定为 `none`）。
- 文件身份指纹（`parser/fingerprint_dsd.go`）是对音频负载做 SHA-256，不解码。
- 解码算法参照 FFmpeg 7.1.1 的 `libavcodec/dstdec.c`（LGPL-2.1-or-later，作者 Peter Ross），容器参照 `libavformat/iff.c`。LGPL-2.1 允许改按 GPL 发布，可以并入本项目（AGPL-3.0）。参考源码已下载到 `temp/dst-research/`。
- FFmpeg 解码器不支持 DST 标准里的三类可选特性：非统一分段（Not Same Segmentation）、各声道分段不同、非声道末尾分段。用到这些特性的帧，FFmpeg 也解不了。
- 本机曲库（含 `/qbittorrent` 根）里没有任何 `.dff` 文件，没有真实的 DST 样本可用于验收。

## 需求

- R1 DST 解码：新增纯 Go 的 DST 帧解码器，覆盖 FFmpeg 解码器支持的全部特性：未压缩帧、映射（相同或分开的滤波器/概率表映射）、半概率、滤波系数和概率表的直接编码与 Rice 预测编码、算术解码。按 ISO/IEC 14496-3 允许的范围支持最多 6 声道，采样率支持 DSD64、DSD128、DSD256。
- R2 容器：DFF 的 `CMPR` 为 `DST ` 时，Probe 接受文件，从 `DST ` 块里的 `FRTE` 得到帧数和帧率（帧率必须为 75），算出有效样本数和时长。只解析头部，不读取整个负载。其他未知压缩类型仍返回 `UnsupportedEncodingError`。
- R3 读取与跳转：`dsdio.Reader` 对 DST 文件提供和未压缩 DFF 一样的接口和输出（MSB 在前、声道顺序一致），调用方不用区分编码。可以跳到任意字节帧。文件带 `DSTI` 索引且索引可用时，用它定位；否则按顺序遍历 `DSTF` 块，结果缓存在 Reader 内。
- R4 扫描入库：DST 文件能正常入库，时长、采样率、声道、标签（ID3 与 DIIN）和未压缩 DFF 规则一致。码率按文件大小和时长估算，与 FLAC 相同（`parser/flac.go:68`）。文件身份指纹对 DST 负载做哈希，用新的指纹类型 `dff-dst-v1`。
- R5 已有文件补扫：升级后的下一次扫描，要读到以前因 DST 被标为不支持、所在目录也没有变化的文件。核实结果：旧的不支持文件不写解析缓存、诊断不进目录签名，本来就会被重读，`.dff` 解析版本保持 2 不变。
- R6 播放、分析和 CUE：播放、跳转、交叉淡化、CUE 分轨和后台分析都能用于 DST 文件，同样的 DSD 数据，输出的 PCM 和未压缩 DFF 逐样本相同。
- R7 解码错误：遇到损坏的帧或解码器不支持的特性时，按现有来源读取错误处理：播放报来源错误，分析记失败，不输出静音或杂音。扫描阶段不解码，不因此拒收文件。
- R8 性能：在本机单核上，立体声 DSD64 的解码速度至少是实时的 5 倍，6 声道 DSD64 至少是实时的 2 倍，用基准测试记录。
- R9 文档与许可：更新 `dsd-contracts.md` 里关于 DST 的条目、README 中英文的格式列表和 `THIRD-PARTY-NOTICES.md`。移植自 FFmpeg 的源文件保留原作者版权和 LGPL 来源说明。

## 验收标准

- [ ] AC1（R1）合成 DSD 数据经测试用 DST 编码器编码后再解码，结果与原数据逐字节相同。覆盖未压缩帧、相同映射和分开映射、半概率、直接编码和预测编码的表、1/2/6 声道、DSD64/128/256。
- [ ] AC2（R1）设置了 `ROOMUSIC_TEST_FFMPEG` 时，用 FFmpeg 分别解码测试编码器生成的 DST DFF 和同一 DSD 数据的未压缩 DFF，两者的 PCM 完全相同。这一步用独立实现确认测试编码器生成的是合规的 DST 流，避免编码器和解码器犯同样的错。
- [ ] AC3（R2、R3）`dsdio` 测试覆盖：DST 文件的 Probe 结果、顺序读取、向前和向后跳转、有可用 DSTI、DSTI 不可用时回退遍历、截断的帧、不支持特性的帧报错、未知压缩类型仍报不支持。
- [ ] AC4（R4）解析器测试：DST DFF 返回正确的时长、采样率、声道、标签、估算码率和 `dff-dst-v1` 指纹。原来断言 DST 报不支持的测试改为断言未知压缩类型报不支持。
- [ ] AC5（R5）集成测试：先在旧行为下（或模拟旧版本缓存）扫描出 DST 文件“不支持”，换成新代码后目录不变再扫，文件入库。
- [ ] AC6（R6）同一 DSD 数据分别写成 DST DFF 和未压缩 DFF，`dsdpcm` 输出逐样本相同，包括从非零帧开始的跳转和相邻 CUE 分轨的拼接。
- [ ] AC7（R8）基准测试结果达到 R8 的速度要求，写进交付说明。
- [ ] AC8（R9）文档和许可说明已更新；依赖方向门禁 `TestPackageDependencyDirections` 通过。

## 不做的事

- 不实现 FFmpeg 也不支持的三类分段特性；遇到时按 R7 报错。
- 不做原生 DSD 或 DoP 输出（现在所有 DSD 都转成 PCM，与本任务无关）。
- 不支持 SACD ISO 镜像、DSF 以外的其他 DSD 容器。
- 不校验 `DSTC` 帧校验块。
- 不新增数据库迁移、用户设置或接口字段。

- 界面不单独标出 DST，编码值仍为 `dff`，接口、渲染格式表和前端都不改。

## 决定记录

由 qlqq 通过选择框决定（人工选择路线）：

| 日期 | 决定 | 理由 |
| --- | --- | --- |
| 2026-12-08 | 用 Go 内置 DST 解码，不交给 ffmpeg | DST 文件与普通 DFF 走同一套读取、转换、跳转和分析流程 |
| 2026-12-08 | 界面不区分 DST | 无损压缩，听感相同；改动只在后端 |
| 2026-12-08 | 批准最终规划摘要，进入实现 | 人工选择路线，qlqq 回复“确认” |
