# 封面缩略图

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/runtime-bg.md`“网页封面怎么加缩略图最省事”一条、`frontend.md`、`catalog-read.md`、`subsonic-personal.md` 与 backlog F1、C17、P10、C25、R8（缓存头按父任务 A15）。

## 目标

网页上所有封面、艺人图、小图按显示尺寸取缩略图，专辑网格一页从 15–100 MB 降到 1–3 MB，手机不再解码一页原图；网页与 Subsonic 共用一套生成与磁盘缓存，冷缓存时一页封面能并行生成；缓存目录分片并随原图清理。图片看起来与现在相同（同等清晰度），退出登录后看不到封面这一点不变。

## 现状（快照 0197dae7，路径省略 `backend/internal/`、`frontend/src/`）

- 网页接口 `catalog/httpapi/handlers.go:326-358` `artworkResource` 只给原图，缓存头 `private, no-cache` 加强 `ETag`；前端 `features/catalog/api/endpoints.ts:115-117` `artworkPath(id)` 不带尺寸，13 处调用（`cover.tsx:58,84`、`player-artwork.tsx:22`、`fullscreen-player.tsx:98`、`collection-hero.tsx:85`、`artist-face.tsx:13`、`artist-monogram.tsx:43`、`use-artwork-tint.ts:74`、`write-release-dialog.tsx:218`、`overview-playback.tsx:87`、`steward-references.tsx:31`、Media Session 经 `player-provider.tsx:42`）。
- Subsonic `subsonic/httpapi/browse_cover.go:19-29,112-167`：`coverBucket` 分档、`scaledCover` 生成并存进平铺目录 `cache/subsonic-art/<id>-<桶>.{jpg,png}`，singleflight 去重。
- `platform/imagefit/fit.go:23-48`：全进程一个解码名额，冷缓存时一页 48 张串行生成，每张 50–150 ms。
- `catalog/artwork/artwork.go:232-263` `Discard` 删原图时不删缩略图；缩略图目录没有清理。

## 要求

### R1 共用缩略图服务

- 把分档、生成、singleflight 与磁盘缓存从 `subsonic/httpapi` 移到 `catalog/artwork`（例如 `artwork.Thumbnails.Get(ctx, resource, bucket)`），网页与 Subsonic 共用，缓存键 `<storage_key>-<桶>`，生成一次两边都用。Subsonic `getCoverArt` 的输出（尺寸、格式、字节、缓存头）与改前相同。
- 档位沿用 Subsonic 现有的分档；网页接口只接受 64、128、256、512、1024。

### R2 网页接口按尺寸取图

- `GET /api/v1/artworks/{id}?size=N`：N 不在档位内返回 400；不带 `size` 仍返回原图。处理顺序不变：401 → 不存在 404 → `If-None-Match` 304 → 读缩略图。`ETag` 为 `"<id>-<桶>"`，不带 `size` 时沿用原值。缓存头保持 `private, no-cache`。
- 304 快路径（A15）：进程内记“存在的资源 ID → MIME”的有界表（约 6 万项），命中时 304 不再查资源；`Discard` 时删掉对应项。会话校验照旧。

### R3 解码名额按像素加权

- `imagefit` 的单一名额改为按像素加权的信号量，总额 16M 像素（峰值解码内存与现在相同），常见 1500² 封面可 6–7 张并行；超大图（超过总额）独占。

### R4 缓存目录分片与清理

- 目录改为 `cache/subsonic-art/<键的前两位>/<键>-<桶>.<扩展名>`；旧的平铺文件在首次启动后的清扫里删除，不迁移。
- `artwork.Discard` 删原图时同时删全部档位的缩略图。
- 每周一次后台清扫：原图已不存在（只 stat，不查库）的缩略图删除；清扫可中断、不占数据库连接。

### R5 前端按显示尺寸取图

- `artworkPath(id, size)` 的 `size` 必填，按显示尺寸选档（按 2 倍像素密度选）：36–64 px 的小图用 128；卡片、列表大图、详情页封面（不超过约 256 px）用 512；全屏播放器主图与 Media Session 用 1024（Media Session 同时列出 512 与 1024 并写 `sizes`）；全屏背景模糊图与取色（`use-artwork-tint`）用 128。13 处调用逐个按实际尺寸定档，写进报告。
- 视觉与布局不变；图片加载失败时的占位与重试不变。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| AT-A1 | 缩略图只按需生成，不在扫描后预生成 | 预生成 20 万张两档要 1–6 小时 CPU 与约 14 GB 磁盘，大部分封面很少被看；R3 并行后冷缓存一页 1–2 s 内出齐 |
| AT-A2 | 缓存头不改（A15），只加 304 快路径 | 保持退出登录后看不到封面 |
| AT-A3 | 前端按 2 倍像素密度固定选档，不用 `srcset` | 现在的设备大多是 2 倍屏；固定档位让网页与 Subsonic 共用的缓存命中更高，写法也简单 |
| AT-A4 | 解码名额按源图像素加权，缩放缓冲不计入；最坏格式（渐进式 CMYK）下峰值约 480–650 MiB，比改前的约 450 MiB 高，常见格式与改前相当 | 把目标尺寸计入权重要改 `Decode` 签名和扫描、整理两个调用方；8 GB 机器在内存软上限（可用内存一半）之内 |
| AT-A5 | GIF、带透明的 WebP、EXIF 方向非正向的 JPEG、超过 16M 像素或解码不了的图，网页仍给原图 | 缩略图会丢动画、变黑底、横过来或无法加载，违反“看起来不变”；Subsonic 照旧给缩略图 |
| AT-A6 | 同一数据目录共用一个 `artwork.Store`（包内按目录登记），扫描、整理、标签回写不改接线 | 让它们的 `Discard` 也能使接口的存在记录失效，又不扩大改动面 |
| AT-A7 | 换封面对话框的“当前封面”用 512 档 | 显示尺寸下看不出差别，宽高仍取原图；不再能右键打开原图，影响很小 |

## 验收

- 单测：档位校验（非法 `size` 400）；`ETag` 与 304；像素信号量（并行数、超大图独占、取消时归还）；分片路径；`Discard` 删缩略图；清扫删孤儿、保留有原图的；前端 `artworkPath` 档位与 13 处调用的尺寸（组件测试里断言 `src`）。
- 集成：网页与 Subsonic 请求同一封面同一档只生成一次；Subsonic `getCoverArt` 各尺寸输出与改前逐字节相同（对照改前的生成函数，参照实现写在测试里）；不带 `size` 的网页请求与改前相同；退出登录后带 `If-None-Match` 的请求得到 401。
- 构建：`npm run build`、`typecheck`、`lint` 通过。
- 规范：`catalog-rest-contracts.md`（`size` 参数、档位、`ETag`）、`subsonic-endpoints-contracts.md`（共用缓存、目录分片）、`core0-runtime-contracts.md`（解码名额）、前端组件规范里封面取图的约定。

## 不做

- 不改缓存头、不改原图存储（受管封面副本见父任务 backlog R13，只在交付说明里提数据目录空间）。
- 不做缩略图总量上限与按时间淘汰。
