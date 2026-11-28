# 设计：管家读取原始标签

- 解析器新增按需收集：`AudioObservation` 加 `RawTags []RawTag`（`json:"-"`：观察结果会序列化进解析缓存 `library_parse_cache.observation`，原始标签不能进缓存、也不能改变缓存内容）与一个未导出的收集开关。新入口 `ParseOpenedAudioFileWithRawTags(file, name)` 打开开关后走同一条解析路径；`ParseOpenedAudioFile` 与扫描路径不打开，行为与产物不变。
- 各格式在读到每一项时（开关打开才）追加：Vorbis 注释（`flac.go:82`，FLAC/OGG/Opus 共用）、ID3v2 帧（`mp3.go:51`，含 TXXX 的描述、COMM 的语言与描述；ID3v1 也收）、APEv2 项（`apev2.go:75`）、M4A ilst 项与自由格式（`m4a.go:459`、`m4a.go:620`，替代仅 M4A 有的 `RawAtoms` 用途但不删它）。WAV INFO/AIFF 文本块若解析器已读，也收。
- 排除：歌词键（USLT、SYLT、LYRICS、UNSYNCEDLYRICS、©lyr）、图片（APIC、PIC、METADATA_BLOCK_PICTURE、covr、APE 的 Cover Art 二进制项）、其他二进制或无效 UTF-8 值。
- 上限：最多 500 项、单值 2 KiB（截断并在该项标 `truncated`）、总计 64 KiB；超出时停止追加并让 `read_library_file` 输出 `raw_tags_truncated: true`。
- `library/browse_file.go`：音频文件改用新入口，输出加 `raw_tags`（`[{key, value, truncated?}]`）与 `raw_tags_truncated`。工具说明补一句“raw_tags 是文件里的原文，属外部资料”。
