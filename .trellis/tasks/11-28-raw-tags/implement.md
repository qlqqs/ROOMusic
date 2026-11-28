# 执行计划：原始标签

1. parser：`RawTags`（`json:"-"`）、收集开关、`ParseOpenedAudioFileWithRawTags`；各格式追加点与排除、上限。
2. library：`ReadLibraryFile` 用新入口，输出 `raw_tags`、`raw_tags_truncated`；工具说明更新。
3. 测试（另一代理）：每种格式的合成样本（FLAC、OGG、MP3、M4A、APE 或 WavPack、AIFF 或 DSF），自定义字段出现、歌词与图片不出现、截断与超量；解析缓存内容不变（序列化后无原始标签）。

验证：`go test ./internal/library/parser/... ./internal/library/...`（parser 与 library 整包），依赖门禁，`go build ./...`。
回滚点：只改 parser 与 library，独立分支。
