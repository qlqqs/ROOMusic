# 音频标签库来源与重编

## 来源

- [go-taglib v0.15.1](https://github.com/sentriz/go-taglib/tree/94e818974785b827e53f293409e4c6ece91f1a80)，提交 `94e818974785b827e53f293409e4c6ece91f1a80`。源码来自该版本的 Go 模块归档，保留[上游说明](README.md)、[LGPL-2.1 许可](LICENSE)、测试与样本。
- [TagLib v2.1.1](https://github.com/taglib/taglib/tree/7d86716194777e0294453bfdc9dd170bd033e1f4)，提交 `7d86716194777e0294453bfdc9dd170bd033e1f4`，与 go-taglib 的 `taglib` 子模块一致。上游提供 LGPL-2.1 或 MPL-1.1，本项目采用 LGPL-2.1。
- [UTF8-CPP](https://github.com/nemtrif/utfcpp/tree/df857efc5bbc2aa84012d865f7d7e9cccdc08562)，提交 `df857efc5bbc2aa84012d865f7d7e9cccdc08562`，与 TagLib 的 `3rdparty/utfcpp` 子模块一致，许可为 BSL-1.0。保留 go-taglib 的 `utf8-nothrow` 适配层。

## 本项目改动

- 作为 `github.com/qlqq/roomusic/backend/third_party/taglib` 包编译，去掉独立模块文件、子模块配置和 GitHub 工作流。调整上游测试导入路径和 `binaryPath` 链接参数示例；Go API 不变。使用主模块的 wazero v1.12.0，不引入 `go.senan.xyz/taglib` 依赖。
- `taglib.cpp` 在写文字、写图片和删除图片时共用保存逻辑。MPEG、WAV、AIFF 和 DSF 都有接收 ID3v2 版本的 `save` 重载：原 v2.4 写 v2.4，原 v2.3、v2.2 或无 ID3v2 时写 v2.3。前三种格式用 `hasID3v2Tag()` 判断磁盘上是否已有标签；DSF 读取文件头偏移 20 处的 8 字节小端元数据偏移，避免把新建标签的默认版本当成原版本。
- MPEG 保存 `ID3v2 | APE`，仅当 `hasID3v1Tag()` 为真时加入 `ID3v1`，使用 `StripOthers` 和 `DoNotDuplicate`。写文字时对主标签、已有 APE 和已有 ID3v1 各自的属性应用传入的键，写图时也禁用跨标签复制。恢复时由写回服务按原始字节复原尾标签。
- WAV 沿用 `AllTags` 和 `StripOthers`。`setProperties()` 同时更新 ID3v2 和 INFO，例如对原无 INFO 的 WAV 写入 `ARTIST` 会新增包含 `IART` 的 `LIST/INFO` 块。其他格式仍调用 `FileRef::save()`。`CMakeLists.txt` 增补 ID3v2 和 RIFF 头文件路径。
- Go 运行时改动（Go API 不变）：
  - 编译结果只放内存，不再写共享临时目录 `go-taglib-wasm-<uid>`。上游做法让本机其他账户能预先建好该目录并植入机器码；wasm 不到 400 KiB，每个进程首次使用时编译一次。
  - 每个实例的线性内存上限为 8192 页（512 MiB），实测带 84 MiB 内嵌封面的 MP3 仍能写标签。每次调用有超时，读取 1 分钟、写入 10 分钟，超时由 wazero 关闭实例并返回错误。
  - 每个实例只挂载调用路径这一个文件和它所在目录本身：读取只读，写入只放开目标文件；调用方多传入 `/proc/self/fd/N`，不再把进程的全部句柄挂进实例。
- 这里只选择保存版本，不合并字段。TagLib 写 v2.3 时不会统一合并多值：例如 `ARTISTS` 可读回多个值，多个自定义 `GENRE` 可能仅保留首项。需要单值的调用方应在写入前合并。

## 重编

日常 Go 构建直接嵌入 `taglib.wasm`。重编需要 Bash、curl、tar、sha256sum 和支持 BuildKit 的 Docker（运行 `linux/amd64` 容器）。在仓库根目录执行：

```bash
mise exec -- ./backend/third_party/taglib/build/build-docker.sh
```

`build/build-docker.sh` 将固定提交的源码下载到仓库 `temp/` 下的独立目录，校验压缩包 SHA-256 后解压，退出时清理目录。`build/Dockerfile` 固定 `ghcr.io/webassembly/wasi-sdk:wasi-sdk-27@sha256:a4924a72705af8d5c95b84439a212200795600eb4db8dd79f3d147f4cf2f407f` 和 Binaryen 124 的 Linux x86_64 发行包摘要。容器断网执行 `build/build.sh`，由 CMake 编译，再用 `wasm-opt --strip -c -O3` 优化。成功后脚本替换本目录的 `taglib.wasm` 并打印摘要。

| `taglib.wasm` | SHA-256 |
| --- | --- |
| 上游 v0.15.1（修改胶水和 CMake 前重编，逐字节一致） | `7cc788ae1f10da37560f4d634ec3739ece3d95ffd19898d474da7e9fdd8225d3` |
| 本项目按原 ID3v2 版本保存，MPEG 按键同步已有 ID3v1 和 APE | `ea14cb15f2f5077581cb87705dc7b09f432057f1f54f12a469012615a0e277ca` |
