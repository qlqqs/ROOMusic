# 声音相似推荐预研报告

2026-12-09。目的：判断 ROOMusic 能否做类似 Plex Sonic Analysis 的声音相似推荐（每首歌算一个声音向量，按向量距离找相似曲目、做电台），
并为选模型和接入方式提供依据。本报告只有测量和建议，没有改产品代码。

## 结论

- **能做，推荐 Discogs-EffNet（ONNX）**。它速度最快，质量接近最好：本机单核每首约 1.2 秒，FMA 同流派命中 50.8%（随机 12.5%），
  模型文件 18 MB。MusiCNN 质量低一档（45.1%）、慢 4 倍，没有理由选它。CLAP 质量略高（53.4%），而且许可证宽松（CC0），
  但检查点加运行库约 3 GB、进程内存 3.3 GB、每首慢 3 倍，不适合 NAS；多出的 2.6 个百分点不值这个代价。
- **接入形态**：沿用 fpcalc 的先例，带一个链接 ONNX Runtime 的独立分析程序，后端以子进程调用；后端保持 `CGO_ENABLED=0` 静态构建不变。
  向量存 PostgreSQL 普通列，相似检索在内存里逐个比较，不需要 pgvector，不换数据库镜像。
- **许可证与分发**：Essentia 模型不能商用（详见“许可证”一节），qlqq 已决定可以使用，并决定模型（18 MB）直接打包进镜像。
  镜像里附模型许可证全文和署名，THIRD-PARTY-NOTICES 与 README 写明“声音分析模型仅限非商业使用”。
- **尚未覆盖**：ARM 没有测（按 2026-12-09 的决定），ARM NAS 上的速度仍是未知数，立项后第一件事应是在 ARM 设备上实测。

## 测量环境

- CPU：Intel Xeon E-2386G（3.5 GHz，12 线程），无 GPU；内存 58 GB。
- 解码：与生产镜像同一个 static-ffmpeg（`mwader/static-ffmpeg`，ffmpeg 7.1.1），解码成 16 kHz 单声道（CLAP 为 48 kHz）。
- 推理：effnet、MusiCNN 用 onnxruntime 1.32.0（Python），梅尔特征用 Essentia 2.1-beta6 的 `TensorflowInputMusiCNN`；
  CLAP 用 laion_clap + PyTorch 2.11 CPU。
- 单核测速用 `taskset` 钉在一个核上、推理库单线程；全库运行是 6 个（CLAP 为 4 个）进程各钉一核并行，同时有下载在跑，单首耗时比单核测速高。

## 候选模型与许可证

| 模型 | 来源 | 向量维度 | 代码许可证 | 权重许可证 | 本次 |
|---|---|---|---|---|---|
| Discogs-EffNet（bsdynamic-1） | Essentia / MTG | 1280 | Essentia 本身 AGPL-3.0 | CC BY-NC-SA 4.0（模型页）/ CC BY-NC-ND 4.0（LICENSE 文件），均不可商用 | 实测 |
| MSD-MusiCNN（msd-musicnn-1） | Essentia / MTG | 200 | 同上 | 同上；LICENSE 注明 MusiCNN 架构源自 ISC 许可的工作 | 实测 |
| LAION-CLAP（music_audioset_epoch_15） | LAION | 512 | CC0-1.0 | CC0-1.0（Hugging Face 标注） | 实测（宽松许可证对照） |
| Microsoft CLAP（msclap） | Microsoft | 1024 | 来源不一致：PyPI 标 MIT，Hugging Face 标 MS-PL | 未找到逐文件声明 | 未测 |
| OpenL3 | NYU MARL | 512/6144 | MIT | MIT | 未测（模型较老） |
| MERT | m-a-p | 768 | — | CC BY-NC 4.0 | 未测 |

出处：
- Essentia 模型页 <https://essentia.upf.edu/models.html>：“All the models created by the MTG are licensed under CC BY-NC-SA 4.0”，可另购商用授权。
- Essentia 模型 LICENSE <https://essentia.upf.edu/models/LICENSE>：写的是 “Creative Commons Attribution-NonCommercial-NoDerivatives 4.0”，与模型页不一致。
- LAION-CLAP <https://github.com/LAION-AI/CLAP>、<https://huggingface.co/lukewys/laion_clap>（CC0-1.0）。
- mStream 的做法 <https://github.com/IrosTheBeggar/mStream/releases/tag/discovery-models-1>：使用同一个 `discogs-effnet-bsdynamic-1.onnx`，
  首次开启时下载并校验 sha256，注明“weights are for non-commercial use only”。

许可证对 ROOMusic 的影响：

- ROOMusic 自己是开源、非商业分发，使用这些模型本身没有问题。
- 受影响的是下游：在商业场合使用 ROOMusic 的人（店铺、酒吧背景音乐、公司内部部署），开启声音分析即违反 NC 条款，需要自己向 MTG 购买授权。
- 如果按 LICENSE 文件的 ND（禁止演绎）理解，模型文件不能改，包括转成半精度、量化、剪枝；只能原样使用官方发布的 ONNX。
- 2026-12-09 qlqq 决定模型直接打包进镜像（不走 mStream 的按需下载）：离线可用、没有下载失败的路径。代价是镜像里带有非商业条款的文件，
  需随镜像附许可证全文与署名（BY），并原样分发官方 ONNX 文件（ND）。

## 速度与内存

单核，本机真实曲库随机 20 首（平均 3.6 分钟，FLAC/ALAC，含 96 kHz 高采样率）：

| 模型（后端） | 每首平均 | 每首最长 | 每分钟音频 | 耗时构成 | 进程峰值内存 |
|---|---|---|---|---|---|
| effnet（ONNX，批 1） | **1.2 秒** | 2.2 秒 | 0.34 秒 | 解码 35%、梅尔 14%、推理 51% | 356 MB |
| effnet（Essentia TF 参考流程） | 4.0 秒 | — | 1.12 秒 | 推理 89% | 789 MB |
| MusiCNN（ONNX，批 1） | 4.9 秒 | 10.1 秒 | 1.36 秒 | 推理 87% | 367 MB |
| MusiCNN（Essentia TF 参考流程） | 8.4 秒 | — | 2.36 秒 | — | 1021 MB |
| CLAP（PyTorch，每首取 6 段共 60 秒） | 3.5 秒 | — | 0.98 秒 | 推理 81% | 3285 MB |
| CLAP（PyTorch，整首，2 首试跑） | 约 10 秒 | — | 3.88 秒 | — | 3584 MB |

- 内存是 Python 进程的峰值，包含 Essentia 和 TensorFlow 共享库；独立的 C/C++/Rust 分析程序会更低，未实测。
- ONNX 批大小 16 时速度只快 4%，内存升到 0.45 GB（effnet）和 1.2 GB（MusiCNN），部署用逐片段或小批即可。
- ONNX 流程与 Essentia 官方 TF 流程算出的向量逐首比较，余弦相似度 effnet 最低 0.9998、MusiCNN 1.0000，说明自己拼的“解码 + 梅尔 + ONNX”流程是对的。

全库运行（1334 首、89 小时音频，多进程并行）：effnet 10 分钟、MusiCNN 34 分钟、CLAP（6 段，4 进程）31 分钟。

按单核速度折算一个 1 万首、平均 4 分钟的曲库（x86，单线程，估算）：effnet 约 3.8 小时，MusiCNN 约 15 小时，CLAP（6 段）约 11 小时。
现有分析工作者支持 `ROOMUSIC_AUDIO_ANALYSIS_WORKERS` 并发，可再按核数缩短。

## 体积

| 项目 | amd64 | arm64 | 说明 |
|---|---|---|---|
| ONNX Runtime 1.32.0 `libonnxruntime.so` | 34.8 MB | 27.2 MB | 官方发布包，未压缩；依赖 glibc（libstdc++、libgcc、libm、libc） |
| glibc 运行库 | 需新增，约数 MB（估算） | 已随 fpcalc 带在 `/opt/fpcalc/lib` | 运行镜像是 Alpine（musl） |
| effnet 模型 | 18.0 MB | 同左 | 打包进镜像 |
| MusiCNN 模型 | 3.2 MB | 同左 | |
| CLAP | 检查点 2.35 GB + PyTorch 778 MB | — | 转 ONNX 可去掉 PyTorch，但检查点仍大，未测 |

每首向量（float32）：effnet 5120 字节、MusiCNN 800 字节、CLAP 2048 字节。10 万首的 effnet 向量约 512 MB，全部放进内存逐个比较可行；
如需减半可在存储时转 float16（这是对输出的处理，不改模型文件）。

## 质量

### 客观指标（FMA small）

FMA small 8 个流派各随机取 400 首，共 3200 首 30 秒片段（2 个已知损坏文件跳过）。每首取余弦最近的 10 首，看同流派比例。
向量先减去全体均值再归一化；“排除同艺人”口径不让同一艺人的曲目进近邻，更接近“发现新歌”。

| 模型 | P@10（排除同艺人） | P@10（含同艺人） |
|---|---|---|
| effnet | **0.508** | 0.558 |
| MusiCNN | 0.451 | 0.489 |
| CLAP | **0.534** | 0.591 |
| 随机 | 0.125 | 0.125 |

按流派（排除同艺人）：

| 模型 | Electronic | Experimental | Folk | Hip-Hop | Instrumental | International | Pop | Rock |
|---|---|---|---|---|---|---|---|---|
| effnet | 0.59 | 0.39 | 0.50 | 0.77 | 0.37 | 0.63 | 0.21 | 0.62 |
| MusiCNN | 0.53 | 0.29 | 0.47 | 0.72 | 0.35 | 0.46 | 0.20 | 0.58 |
| CLAP | 0.60 | 0.39 | 0.52 | 0.77 | 0.46 | 0.71 | 0.24 | 0.58 |

CLAP 领先主要在 Instrumental（+0.09）和 International（+0.08）；其余流派与 effnet 持平，Rock 略低。

FMA 的 Pop、Experimental、Instrumental 本来就是边界模糊的大类，分数低在预期之内。

### 本机曲库

- 1334 首真实曲目（华语、日语、欧美摇滚、古典、电子、说唱、爵士、配乐等），只读文件。
- 最近 10 首里来自同一专辑目录的比例：effnet 0.63、CLAP 0.63、MusiCNN 0.53。同一张专辑的歌听感通常接近，这个比例可作“是否靠谱”的旁证。
- 三个模型的 top-10 重叠约一半（effnet–CLAP 0.54、effnet–MusiCNN 0.49、MusiCNN–CLAP 0.48）。
- 试听表归档在 `temp/archive/2026-12-09/sonic-similarity/listen.md`（含真实曲库文件名，不进 Git）：15 首跨风格种子，每个模型列出 top-10，已排除同专辑目录和同名曲。
  抽看结果：邓丽君找邓丽君其他专辑和日文歌、月光奏鸣曲找到李斯特钢琴改编与莫扎特安魂曲、Eminem 找到其他说唱、硬核电子找到工业电子，
  三个模型方向都对；细微差别未经试听确认。

## 接入建议（供立项参考）

1. **分析程序**：一个小的独立程序（C++ 或 Rust），链接 ONNX Runtime，从标准输入读 16 kHz 单声道 PCM，输出向量。
   - 解码继续用镜像里的 ffmpeg，由后端串起来，和现有响度分析一样走子进程。
   - 梅尔特征要与 Essentia `TensorflowInputMusiCNN` 一致（帧长 512、帧移 256、96 个梅尔带、对数压缩）。可以在分析程序里重写，
     用本次的 Essentia 输出做对照测试；或链接 Essentia（AGPL，许可证兼容，但库较大）。
   - arm64 沿用 fpcalc 的 glibc 加载器做法；amd64 同样需要带一份 glibc 运行库，或者为 musl 自编 ONNX Runtime（工作量大，不推荐）。
2. **调度**：接在现有后台分析工作者上，作为同一首曲目的又一项结果。快照、失败重试、播放优先都可复用。
   新表按曲目存向量、模型版本和输入快照，判定规则与 `track_analyses` 相同。
3. **检索**：启动时把向量读进内存，查询时逐个算余弦相似度；10 万首以内无需索引。电台按专辑、艺人去重，混入一定比例的低相似度曲目保持多样性。
4. **模型分发**：官方 ONNX 原样打包进镜像（Dockerfile 用 `ADD --checksum` 固定 sha256，与 fpcalc 相同）；许可证全文放进 `deploy/production/licenses/`，
   THIRD-PARTY-NOTICES 加署名与非商业说明。功能是否默认开启留到立项时定。
5. **顺带能力**：Essentia 在 effnet 向量上还有情绪、舞曲度、人声/器乐等分类头（每个约 0.5 MB，同样的许可证），几乎不增加耗时，可用于情绪电台。

## 未做与风险

- ARM 未测，也未估算。ARM NAS 上的速度可能差几倍，是立项前最大的未知数。
- 分析程序本身未实现，内存和镜像增量中“分析程序”部分是估算。
- CLAP 未转 ONNX，对它的体积和速度判断只基于 PyTorch。
- 没有做主观试听：2026-12-09 qlqq 决定不试听，质量结论以 FMA 客观指标和上面的抽查为准。

## 复现

脚本、日志和向量归档在 `temp/archive/2026-12-09/sonic-similarity/`（不进 Git；FMA 数据、模型和虚拟环境已删除，按下面的步骤重新下载）：

- `embed.py`：effnet、MusiCNN 向量与计时（`--backend onnx|tf`）；`clap_embed.py`：CLAP 对照。
- `run_parallel.sh`：把文件列表切片，钉核并行运行再合并。
- `fma_eval.py pick|score`：FMA 抽样和 P@10；`listen.py`：生成试听表。
- 环境：`mise exec uv@0.13.13 -- uv venv --python 3.11`，安装 `essentia-tensorflow onnxruntime numpy`；CLAP 另建虚拟环境，安装 CPU 版 `torch torchaudio torchvision` 和 `laion_clap`。
- 模型从 `https://essentia.upf.edu/models/feature-extractors/` 下载；ffmpeg 从生产 Dockerfile 固定的 static-ffmpeg 镜像中取出。
