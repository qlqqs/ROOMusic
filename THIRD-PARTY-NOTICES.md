# 第三方组件与许可

ROOMusic 本身以 [GNU Affero 通用公共许可证第 3 版](LICENSE)（AGPL-3.0-only）发布。下面列出随源码或生产镜像分发的第三方程序与数据。
Go 与 npm 依赖使用 MIT、BSD、Apache-2.0、ISC、Unlicense 等许可，各自的许可文本随依赖包分发，清单见 `backend/go.mod` 与 `frontend/package-lock.json`。

## 生产镜像里的独立程序

这些都是独立的可执行文件，由 ROOMusic 以子进程调用，不与 ROOMusic 链接。

| 程序 | 版本 | 许可 | 来源 |
| --- | --- | --- | --- |
| FFmpeg | 7.1.1，静态构建，`--enable-gpl --enable-version3`，不含 nonfree 组件 | GPL-3.0-or-later | 构建来自 [mwader/static-ffmpeg](https://github.com/wader/static-ffmpeg)，镜像按摘要固定（见 `deploy/production/Dockerfile`）；源码见 [ffmpeg.org](https://ffmpeg.org/download.html) 与该项目的构建脚本 |
| fpcalc（Chromaprint） | 1.6.2，官方静态构建 | LGPL-2.1-or-later（自身代码为 MIT，内含 FFmpeg 的部分代码） | [acoustid/chromaprint](https://github.com/acoustid/chromaprint/releases/tag/v1.6.2) |
| PostgreSQL | 18，Alpine 3.23 的 `postgresql18`、`postgresql18-contrib`、`postgresql18-client` 软件包（内置数据库与备份工具） | PostgreSQL License | [postgresql.org](https://www.postgresql.org/ftp/source/) · [许可全文](deploy/production/licenses/PostgreSQL-License.txt) |

arm64 镜像为 fpcalc 附带 Debian 的 glibc 运行库（LGPL-2.1-or-later），放在 `/opt/fpcalc/lib`。

镜像里的 `/usr/share/doc/roomusic/` 放有 ROOMusic 的许可、本文件，以及 GPL-3.0、LGPL-2.1 与 PostgreSQL License 的全文。

## 镜像里的声音分析模型与推理库

**声音分析模型仅限非商业使用。** Discogs-EffNet 由 Music Technology Group, Universitat Pompeu Fabra 发布，版权所有 Universitat Pompeu Fabra（2019–2021）。镜像原样附带官方 `discogs-effnet-bsdynamic-1.onnx`。模型目录的 LICENSE 标注 CC BY-NC-ND 4.0，Essentia 模型页标注 CC BY-NC-SA 4.0。商用需向 MTG 另购授权。[模型页](https://essentia.upf.edu/models.html) · [上游 LICENSE](https://essentia.upf.edu/models/LICENSE) · [CC BY-NC-ND 4.0 全文](deploy/production/licenses/Discogs-EffNet-CC-BY-NC-ND-4.0.txt) · [商用授权联系](https://www.upf.edu/web/mtg/contact)

声音标签来自 Essentia 的 11 个 Discogs-EffNet 分类头（情绪、可舞性、人声或纯音乐、MTG-Jamendo 情绪主题与乐器），作者 Pablo Alonso，Music Technology Group, Universitat Pompeu Fabra。镜像原样附带这些 ONNX 文件，许可标注与 Discogs-EffNet 相同，同样仅限非商业使用。[分类头目录](https://essentia.upf.edu/models/classification-heads/) · [署名与许可说明](deploy/production/licenses/Essentia-classification-heads.txt)

`roomusic-embed` 使用 Microsoft 的 ONNX Runtime 1.32.0（MIT），两种架构都随镜像附带 Debian 的 glibc、libstdc++ 与 libgcc 运行库。镜像内的 `/usr/share/doc/roomusic/licenses/` 收录模型许可、ONNX Runtime 及其第三方声明。[ONNX Runtime 1.32.0](https://github.com/microsoft/onnxruntime/releases/tag/v1.32.0) · [MIT 许可全文](deploy/production/licenses/ONNX-Runtime-MIT.txt)

## 源码里的音频标签库

| 组件 | 版本 | 许可 | 来源 |
| --- | --- | --- | --- |
| go-taglib | 0.15.1，本项目修改了保存逻辑与构建脚本 | LGPL-2.1-only | [sentriz/go-taglib](https://github.com/sentriz/go-taglib/tree/v0.15.1) · [许可全文](backend/third_party/taglib/LICENSE) · [源码与重编说明](backend/third_party/taglib/SOURCE.md) |
| TagLib | 2.1.1，编入 `taglib.wasm` | LGPL-2.1-only 或 MPL-1.1，本项目采用 LGPL-2.1 | [taglib/taglib](https://github.com/taglib/taglib/tree/v2.1.1) · [LGPL 全文](backend/third_party/taglib/LICENSE) · [MPL 全文](https://github.com/taglib/taglib/blob/v2.1.1/COPYING.MPL) |

`taglib.wasm` 还使用 TagLib 指定的 [UTF8-CPP](https://github.com/nemtrif/utfcpp/tree/df857efc5bbc2aa84012d865f7d7e9cccdc08562)（[Boost Software License 1.0](https://github.com/nemtrif/utfcpp/blob/df857efc5bbc2aa84012d865f7d7e9cccdc08562/LICENSE)）。

## 源码里的解码器

`backend/internal/playback/dsdio/dst` 移植自 FFmpeg 7.1.1 的 DST 解码器，Copyright (c) 2014 Peter Ross。原许可为 LGPL-2.1-or-later，依 LGPL-2.1 第 3 条改按 GPL-3.0 发布，随 ROOMusic 以 AGPL-3.0 分发。[FFmpeg 原始源码](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavcodec/dstdec.c)

## 源码里的数据

| 数据 | 许可 | 位置 |
| --- | --- | --- |
| OPRA 耳机校正数据（裁剪后） | CC BY-SA 4.0 | `backend/internal/dspsettings/opra/data/`（含 `LICENSE` 与 `SOURCE.md`） |
| OpenCC 繁简对照表 | Apache-2.0 | `backend/internal/catalog/textnorm/data/opencc/` |
| Unicode 汉字拼音数据 | Unicode License V3 | `backend/internal/catalog/internal/artistgraph/data/pinyin/` |

## 外部数据源

自动整理从 MusicBrainz、Cover Art Archive、LRCLIB、AcoustID、Wikidata、Wikimedia Commons、维基百科、Fanart.tv、TheAudioDB 读取资料，
各服务有自己的使用条款；写入曲库的图片与简介保留来源、作者和许可信息。
