# 写标签用的库

## 候选：go.senan.xyz/taglib v0.15.1

- 纯 Go，无 CGo：把 TagLib v2.1.1 编译成 Wasm 内嵌在包里，运行时经 wazero 执行（README）。
- 许可证 LGPL-2.1；本项目 AGPL-3.0（仓库 LICENSE），LGPL 代码可并入 AGPL 作品。
- 接口（taglib.go）：`ReadTags(path) map[string][]string`（138 行）、`WriteTags(path, tags, opts)`（255 行，选项含整体清除与写前比对）、`ReadProperties`、`ReadImage/WriteImage`。标签键用 TagLib 的通用属性名（ARTIST、ALBUMARTIST、COMPOSER、RELEASETYPE、MUSICBRAINZ_* 等），由 TagLib 映射到 Vorbis/ID3v2/MP4/APE 各自写法，多值标签原生支持。
- 格式：TagLib 2.x 覆盖 MP3、FLAC、MP4/M4A（AAC、ALAC）、Ogg Vorbis、Opus、WAV、AIFF、APE、WavPack、DSF、DSDIFF。DSF/DFF 在 go-taglib 自带测试数据里没有，实现时用合成样本核实。
- 不覆盖：CUE 表（文本文件，不是音频标签）。
- Navidrome 用同一个库读标签。

## 版本问题（2026-12-11 补）

- `taglib.cpp` 第 97、293、311 行直接 `file.save()`，TagLib 2 对 MP3 默认写 ID3v2.4，Go 接口没有版本选项。qlqq 选择保持原版本，因此要改胶水层并重编 wasm。

## 备选：ffmpeg（镜像已有，deploy/production/Dockerfile:55,135）

- `-c copy -metadata` 会重写整个文件到新路径再替换，大文件 I/O 高；各格式标签写法由 ffmpeg 决定，难以只改指定键。不选。
