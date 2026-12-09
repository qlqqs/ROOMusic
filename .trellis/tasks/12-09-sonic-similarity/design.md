# 声音相似推荐：技术设计

## 1. 总览

```text
后台分析工作者（每首）
  ├─ 响度分析（现有，ffmpeg → track_analyses）
  └─ 声音向量（新增）ffmpeg 16 kHz 单声道 f32 → roomusic-embed（梅尔 + ONNX）→ track_embeddings
相似索引（进程内，int8）← track_embeddings
  ├─ REST：相似曲目（曲目 / 专辑 / 艺人为起点）→ 前端“播放相似曲目”调用现有 play_tracks
  ├─ Subsonic：getSimilarSongs / getSimilarSongs2
  └─ 播放区自动续播：队列只剩当前一首时往后补
```

## 2. 分析程序 `roomusic-embed`

- 位置 `backend/cmd/roomusic-embed`，Go + cgo 调 ONNX Runtime C API；梅尔特征放在纯 Go 叶子包（建议 `internal/playback/sonic/mel`），主程序和测试都能用。
- 输入：标准输入为 16 kHz 单声道 float32 小端 PCM（由后端起的 ffmpeg 产出，DSD 与 CUE 复用现有输入路径）；参数给模型路径。
- 处理：与 Essentia `TensorflowInputMusiCNN` 一致的梅尔（帧长 512、帧移 256、96 个梅尔带、`log10(1 + 10000·x)`），
  按 128 帧一片、步长 62 帧切片（不足一片时补零到一片），ONNX 单线程逐片或小批推理，输出 `embeddings`（1280 维）各片平均。
- 输出：标准输出 1280 个 float32 小端；退出码非 0 时 stderr 一行原因。每首单独启动一次（实测会话创建约 0.04 秒，不做常驻进程）。
- 进程管理沿用 ffmpeg 的做法：独立进程组、nice 19、空闲 IO 类、单首超时、取消时杀整组。
- 正确性基准：预研中 Python 版“ffmpeg + Essentia 梅尔 + ONNX”与 Essentia 官方 TF 流程余弦 ≥ 0.9998。Go 实现要用同样方法核对：
  用 Essentia 生成固定合成信号（正弦扫频 + 噪声）的梅尔帧与向量作测试夹具，Go 梅尔逐帧误差和最终向量余弦（≥ 0.999）有单测守住。夹具小于 1 MB。

## 3. 镜像

- 新增构建阶段 `FROM --platform=$TARGETPLATFORM golang:1.25.10-bookworm`（固定摘要），下载 ONNX Runtime 1.32.0 官方 `linux-x64` / `linux-aarch64` 发布包
  （`ADD --checksum` 固定 sha256），cgo 构建 `roomusic-embed`。发版 CI 的 arm64 在原生 `ubuntu-24.04-arm` 上构建，不需要交叉编译。
- 运行镜像仍是 Alpine：`/opt/roomusic-embed/` 放程序、`libonnxruntime.so.1`、所需 glibc 运行库（ld-linux、libc、libm、libstdc++、libgcc_s；arm64 已有的 fpcalc 那份可共用来源）和模型；
  `/usr/local/bin/roomusic-embed` 是包装脚本，经 glibc 加载器启动（与 fpcalc 相同做法，amd64 也走这条路，因为运行镜像是 musl）。
- 模型 `discogs-effnet-bsdynamic-1.onnx` 用 `ADD --checksum` 从 essentia.upf.edu 原样取得，不做任何转换（ND 条款）。
- 镜像内自检：构建时用 ffmpeg 生成合成正弦，经 `roomusic-embed` 得到 1280 个有限值（同 fpcalc 的 RUN 自检）。
- 许可：`deploy/production/licenses/` 放模型许可证全文（CC BY-NC-ND 4.0，并注明模型页标注 CC BY-NC-SA 4.0）和 ONNX Runtime（MIT）；
  THIRD-PARTY-NOTICES 写署名（MTG, Universitat Pompeu Fabra）与“声音分析模型仅限非商业使用”。

## 4. 数据

迁移 0171 `track_embeddings`（结构对齐 `track_analyses`）：

| 列 | 说明 |
|---|---|
| `track_id` | 主键，外键 `tracks`，级联删除 |
| `model` | 文本，`discogs-effnet-bsdynamic-1`；换模型即全部重算 |
| 五项输入快照 | `content_fingerprint`、`source_size`、`source_modified_at`、`cue_index_frames`、`cue_end_frames`，判定规则与 `track_analyses` 相同 |
| `status` | `done` / `failed` |
| `embedding` | `BYTEA`，1280 个 float16 小端（2560 字节）；`done` 必有、`failed` 必无 |
| `failure_category`、`attempts`、`analyzed_at` | 同 `track_analyses` |

迁移 0172 `playback_zones.autoplay BOOLEAN NOT NULL DEFAULT true`（已有播放区也默认开，qlqq 决定）。down 只删列 / 删表。
加迁移要同步诊断样本里的迁移版本号。

## 5. 工作者

- 同一个 `AnalysisWorker`，同一套优先级（正在播放的后续曲目、显式请求的起点曲目）、并发与扫描让路。
- 一首曲目是候选的条件变为：缺当前版本响度结果，**或**缺当前模型的向量结果（各自的失败重试规则不变）。处理时只跑缺的那一项，两项分别写各自的表。
- 顺序：没有任何结果的曲目先做；同一首先响度后向量（响度影响播放，优先）。
- 新增显式优先：相似接口遇到起点没有向量时，把起点放进优先列表（内存，去重，上限 50），工作者下一轮先做。
- 开关 `ROOMUSIC_SONIC_ANALYSIS=on|off`（默认 on），程序路径 `ROOMUSIC_EMBED_PATH`（默认 `/usr/local/bin/roomusic-embed`）。
  启动自检失败或关闭时只记一条 `playback.sonic.unavailable`，响度分析照常，相似功能整体不可用。
- 进度：`GET /api/v1/audio-analysis/progress` 增加 `sonic: { total, analyzed, failed, state }`，`state` 含 `unavailable`；前端据此隐藏入口。

## 6. 相似索引与查询

- 进程内索引：`track_id → int8 向量`（每个向量先 L2 归一化再按自身最大绝对值缩放到 ±127；预研实测与 float32 的 top-10 完全一致），连同排除和去重所需的
  `release_id`、主艺人 ID、规范化标题。10 万首约 128 MB。
- 刷新：首次查询时加载；之后每次查询前用一条轻量查询（行数 + 最大 `analyzed_at`）判断是否增量加载新行；曲目不再 present 的在结果阶段过滤。
- 只返回当前可播放（present、目录 active）且在默认版本里的曲目，同一首歌在多个版本里只出一次（实现时对照默认版本合同确定口径）。
- 不做均值中心化（预研实测对结果几乎无影响）。

### 选曲规则（`internal/sonic` 或 `catalog` 内一个纯函数，可单测）

| 起点 | 起点向量 | 列表 |
|---|---|---|
| 曲目 | 该曲目 | 起点放第一首，后接 49 首 |
| 专辑 | 专辑内已分析曲目向量平均 | 50 首，不含这张专辑 |
| 艺人 | 该艺人已分析曲目向量平均 | 50 首，其中该艺人自己的最多 10 首 |

- 通用：同一首歌（同主艺人 + 规范化标题）只出一次；同一专辑最多 2 首；同一艺人最多 4 首（艺人起点的本人除外）。
- 多样性：从满足规则的前 3×N 名里按相似度加权随机抽 N 首，再按相似度降序排列，同一起点每次结果略有不同。
- 起点没有向量（尚未分析）：返回 409 `sonic_pending` 并加入显式优先；专辑和艺人只要有一首已分析就能算。功能不可用返回 503 `sonic_unavailable`。

### REST

`GET /api/v1/similar?type=track|album|artist&id=<uuid>（album 为专辑即 release group ID，与前端专辑页、Subsonic 专辑 ID 一致）&count=<1..100，默认 50>`（登录用户）→ 200 `{ "tracks": [曲目摘要…] }`，
曲目摘要用现有批量曲目摘要的形状，前端拿到后走现有 `playTracks`（替换队列并播放）。API 样本覆盖 200、409、503。

### Subsonic

- `getSimilarSongs?id=<歌曲|专辑|艺人>&count=<默认 50>` 与 `getSimilarSongs2?id=<艺人>&count=` 用同一查询；不含起点本身；起点未分析或功能不可用时返回空列表（Subsonic 客户端按“没有相似”处理）。
- 响应结构 `similarSongs` / `similarSongs2`，歌曲字段复用现有 `child` 映射。

## 7. 自动续播

- 设置：`PlaybackSettings.Autoplay bool`（JSON `autoplay`），`set_settings` 可改，默认 true；管家的播放区设置工具一并支持。
- 触发：顺序模式（`sequential`）下，当前条目成为最后一个可播放条目时（播放开始或队列变化后），播放区异步请求续播；`repeat_all`、`repeat_one`、`shuffle` 不触发。
  同一播放区同时只有一个续播请求，失败只记日志，不重试到死循环（同一“最后条目”只尝试一次）。
- 选曲：起点向量 = 最近播放的 5 首（取队列历史，最新权重最高 5:4:3:2:1）向量加权平均；排除队列中已有的和本播放区历史里的曲目；
  按 §6 的通用规则选 10 首，经内部 `enqueue` 路径追加（客户端照常收到 `insert` 变更，预渲染链因此能接上，保持无缝）。
- 都没有向量：不追加，队列照旧放完即停。
- 用户手动清空队列、停止播放、切换模式后不触发；只在“队列自然走到最后一首”时补。

## 8. 前端

- 入口（图标按钮，文字只在提示与读屏名）：
  - 曲目菜单 `TrackActions`（`frontend/src/app/routes/track-actions.tsx:95`）在“加入队列”后加“播放相似曲目”；右键菜单同。
  - 当前播放的曲目操作（`renderCurrentTrackActions`，`player-personal-actions.tsx`）。
  - 专辑页“更多”（`album-detail-page.tsx`）、艺人页播放按钮旁（`artist-playback.tsx`）。
- 队列面板（`player-queue.tsx` / `queue-drawer.tsx`）头部放自动续播开关（图标切换），提示“自动续播：放完后继续播放相似曲目”。
- 结果用顶部提示：分析中 → “这首歌还在分析，稍后再试”；不可用时入口隐藏。
- 文案中英文都加；新界面合入前用 Orca 内嵌页面给 qlqq 看截图（e2e 接口模拟）。

## 9. 取舍

- 每首多一次 16 kHz 解码（约占向量耗时 35%），换来与响度分析的版本、重试互不牵连；不改现有响度分析合同里“单次解码”的规则。
- 不用 pgvector：避免换数据库镜像；10 万首以内内存逐个比较足够快。
- 自动续播只看最近播放，不引入点赞、点踩和收听偏好；后续可加。
