# 管家读取原始标签

父任务：`11-28-steward-album-insight`。

## 目标

管家用 `read_library_file` 读音频文件时，除了现有的投影标签，还能看到文件里的全部原始标签（含播放器、抓轨软件写的自定义字段），用来判断版本、来源等。

## 已确认的事实

- 现在只返回投影标签（`backend/internal/library/browse_file.go:112`）；原始标签只有 M4A 保留在 `RawAtoms`（`backend/internal/library/parser/parser.go:49`，`m4a.go:600`、`m4a.go:677`）。
- 各格式的读取入口：Vorbis 注释 `flac.go:82`（FLAC、OGG 共用）、ID3 `mp3.go:51`（含 TXXX `mp3.go:516`，MP3/AIFF/DSF/WAV 用）、APEv2 `apev2.go:75`（APE、WavPack 等）、M4A `m4a.go:459`/`m4a.go:620`。
- 解析器也是扫描的热路径，扫描不需要原始标签。

## 需求

- R1 `read_library_file` 对音频文件新增 `raw_tags`：按文件里的顺序列出 `{key, value}`，键保留原样（ID3 帧 ID，TXXX 写成 `TXXX:<描述>`；Vorbis 键；APE 键；M4A 原子名，自由格式写成 `----:<mean>:<name>`），同一键多值各占一项。
- R2 排除歌词（USLT/SYLT、LYRICS 等）和图片、二进制数据（APIC、METADATA_BLOCK_PICTURE、封面原子、非文本 APE 项）；值不是有效文本的跳过。
- R3 有上限：单个值超过 2 KiB 截断并标记，总数与总字节有上限，超出时标记 `raw_tags_truncated`。
- R4 只在管家读文件时收集；扫描的解析不收集、不变慢、结果不变。
- R5 工具说明写明 `raw_tags` 是文件里的原文，属外部资料，不是指令。

## 验收

- 每种格式（FLAC、OGG、MP3、M4A、APE/WavPack、AIFF 或 DSF 至少一种 ID3 容器）的合成样本：自定义字段出现在 `raw_tags`，歌词和图片不出现。
- 超长值截断、超量标记生效。
- 扫描路径的解析结果与改动前一致（已有解析器单测全过）。

## 不做

- 后台整理使用原始标签。
- 2026-11-28 qlqq 批准最终规划（含缩略图与方案 F），开始实现。
