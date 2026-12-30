# Journal - qlqq (Part 3)

> Continuation from `journal-2.md` (archived at ~2000 lines)
> Started: 2026-12-08

---



## Session 119: 移除曲库目录
<!-- trellis-session: v=2 fp=63de135a3e456d32 -->

**Date**: 2026-12-08
**Task**: 移除曲库目录
**Branch**: `main`

### Summary

已停用目录可移除：DELETE /api/v1/library-roots/{id} 同事务删曲目、变空发行与组及个人数据、修正与整理结果，播放队列交 zones 同事务处理并提交后发布，迁移 0167；前端菜单加警示色“移除目录”、确认框（CountLead、红色 danger 按钮、不确定时同键重试、结束后刷新内容）。集成复测 67 顶层/177 子测试通过，SlimProto 因 3483 被生产实例占用未跑。扫描提速任务已同意改用 0168。

### Git Commits

| Hash | Message |
|------|---------|
| `7c9ce6ce` | feat(library): 移除已停用的曲库目录 |
| `7345c6c9` | feat(frontend): 曲库目录菜单加“移除目录”与确认框 |

### Status

[OK] **Completed**


## Session 120: 扫描提速第三轮合入
<!-- trellis-session: v=2 fp=32e7324b6fe9519f -->

**Date**: 2026-12-08
**Task**: 扫描提速第三轮合入
**Branch**: `perf/scan-round3`

### Summary

保存阶段只按变化刷新投影、反馈按批、进度异步提交与暂存回收、收尾暂缓匹配改等值连接；10 万首 S1 6:59、S2 4:32、S3 0:47、S4 0.65s，均达标；CI 三轮后全绿并快进合入本地 main

### Main Changes

- C2 修复：批末角色保护用本批主署名，显示艺名由艺人投影写回
- 收尾成员签名暂缓匹配改等值连接（8 万文件×1.8 万未读从 25 分钟降到 0.8 秒）
- 补迁移 0167 回退往返数据；重做等价与插件重查用例改用程序时钟逐轮驱动

### Git Commits

| Hash | Message |
|------|---------|
| `ef85eccd` | docs(spec): 重做用例用程序时钟逐轮放行 |

### Testing

- [OK] CI run 48080471876 全绿（分片 2/10 首次因测试库连接耗尽失败，重跑通过）

### Status

[OK] **Completed**

### Next Steps

- 发版时写升级注意：0168 UNLOGGED、异步提交、全量扫描不再修复未变专辑投影


## Session 121: DFF 支持 DST 压缩
<!-- trellis-session: v=2 fp=5e406be2ed807adf -->

**Date**: 2026-12-08
**Task**: DFF 支持 DST 压缩
**Branch**: `main`

### Summary

Go 内置 DST 解码（移植 FFmpeg dstdec），DFF 的 DST 文件可扫描入库、播放、跳转、CUE 与分析；测试编码器经 FFmpeg 交叉验证；立体声 DSD64 9.5 倍实时；.dff 解析版本不变，旧的不支持文件下次扫描自动入库

### Git Commits

| Hash | Message |
|------|---------|
| `5cc9a3ed` | feat(dsd): 内置 DST 解码，DFF 支持 DST 压缩 |
| `b737d9bd` | test(dsd): 测试用 DST 编码器与 FFmpeg 交叉验证 |
| `b4a2d5b1` | test(dsd): DST 往返、读取跳转、扫描补扫、PCM 一致与解码基准 |
| `4bf1aa5c` | refactor(dsd): DST 容器逻辑集中、样本数与指纹类型规则各归一处 |
| `75ed869f` | docs(spec): DSD 合同写明 DST 解码、帧定位与补扫 |
| `a3a9c59d` | fix(dsd): 撤回 .dff 解析版本升级，校验 DST 帧数上限 |
| `44e50b5e` | docs(spec): 补扫不靠解析版本 |
| `201f9b24` | test(dsd): DST 坏帧重读、帧数上限与 PCM 层坏帧报错 |
| `a52ed6f6` | chore(task): 12-08-dff-dst-decode 规划与实施记录 |

### Status

[OK] **Completed**


## Session 122: DFF 读取 PROP 内 ID3
<!-- trellis-session: v=2 fp=9baf4e484fdb4afb -->

**Date**: 2026-12-08
**Task**: DFF 读取 PROP 内 ID3
**Branch**: `main`

### Summary

真实 DST 文件验收：全帧解码与 FFmpeg PCM 完全一致；发现 SACD Ripper 把 ID3 放在 PROP 内导致标签全丢，改为顶层与 PROP 都读、顶层优先，.dff 解析版本升 3

### Git Commits

| Hash | Message |
|------|---------|
| `9b2bf2b0` | fix(dsd): DFF 读取 PROP 块内的 ID3 标签，.dff 解析版本升至 3 |
| `3dc2e537` | test(dsd): DFF PROP 内 ID3 的读取、优先级与重复报错 |

### Status

[OK] **Completed**


## Session 123: 令牌上传接口
<!-- trellis-session: v=2 fp=f249e58c502622b0 -->

**Date**: 2026-12-08
**Task**: 令牌上传接口
**Branch**: `feat/token-upload-api`

### Summary

访问令牌可调用分块上传接口；新增仅上传令牌（仅管理员签发，不能连接管家）；上传批次记录令牌来源，最近上传显示令牌标记；迁移 0169；上传说明与示例脚本；表格内按钮与首行文字对齐

### Main Changes

- 后端：bearer 认证包与共用限流，上传接口按 Authorization 分支认证
- 前端：权限选项卡片、签发后上传配置、令牌图标与来源标记

### Git Commits

| Hash | Message |
|------|---------|
| `4731e94c` | feat(backend): 访问令牌可调用上传接口，新增仅上传令牌 |
| `92601816` | test(backend): 令牌上传的认证、限流、来源记录与迁移 0169 往返，重录样本 |
| `f888e880` | feat(frontend): 仅上传令牌与上传来源标记，表格按钮与首行文字对齐 |
| `5725998d` | docs: 访问令牌上传说明与上传脚本，更新上传与令牌合同 |

### Testing

- [OK] 改动包整包单测、依赖门禁、路由覆盖、上传/令牌/MCP/迁移集成用例、前端契约与相关用例、typecheck 通过

### Status

[OK] **Completed**

### Next Steps

- 示例脚本未对隔离实例实跑；发版说明写仅上传令牌、迁移 0169、限流事件改名


## Session 124: 网页恢复备份
<!-- trellis-session: v=2 fp=087f3cb7c4a74ff9 -->

**Date**: 2026-12-08
**Task**: 网页恢复备份
**Branch**: `main`

### Summary

设置·备份可从列表或上传文件恢复数据库：启动时迁移前恢复，先做恢复前备份，失败自动退回，退回失败拒绝启动；全屏等待页就绪后核对结果再刷新，结果用顶部提示可撤销。顺带修复全库重扫前备份导致备份页整页加载失败（web-04370c098033f6bc）。真实容器验收：列表恢复、撤销、上传恢复、无效文件、模拟中途崩溃退回均通过。未推送、未发版。

### Git Commits

| Hash | Message |
|------|---------|
| `aaf4d1b0` | fix(system): 备份列表识别全库重扫前的备份，备份页不再整页加载失败 |
| `587cdd49` | chore(task): 12-08-web-backup-restore 规划 |
| `ff3d0113` | feat(system): 网页恢复备份 |
| `a5e950f7` | fix(system): 恢复等待页就绪后核对恢复结果，小库重启不再等满 60 秒 |

### Status

[OK] **Completed**


## Session 125: 扫描详情与操作记录改版
<!-- trellis-session: v=2 fp=c2f3e3f93e9cdbe3 -->

**Date**: 2026-12-08
**Task**: 扫描详情与操作记录改版
**Branch**: `feat/scan-ops-redesign`

### Summary

扫描详情改成文件→曲目→专辑三段加新增专辑与分类诊断；操作记录改成按日账簿，撤销同页并入原记录，筛选只留全部与自动整理

### Main Changes

- 扫描详情：页头写开始时间、阶段、触发方式与用时；三段流程数字；新增专辑为 40px 小封面两行，超过 5 张先收起；诊断按类别分组
- 操作记录：按日分组的账簿，来源标记、改动行超过 2 行收起，撤销记录在同页时并入原记录；来源筛选只有全部与自动整理
- 修复：扫描结束换段落顺序时诊断被重新挂载、不再自动刷新，改为带固定 key 的段落

### Git Commits

| Hash | Message |
|------|---------|
| `0bfc8949` | feat(ui): 扫描详情与操作记录改版 |
| `43bbf294` | feat(ui): 新增专辑改为小封面两行，测试与规范跟进改版 |

### Testing

- [OK] 相关 Vitest 96 个文件 2446 通过；scan-feedback 等 e2e 定向用例通过；typecheck、lint、check-untranslated、TestPackageDependencyDirections 通过；真实服务用例只做了类型检查

### Status

[OK] **Completed**

### Next Steps

- 真实服务用例（e2e/real）的新定位尚未在真实服务上跑过


## Session 126: AirPlay 与 Sonos 多端同步编组
<!-- trellis-session: v=2 fp=ec1470cc88f4a8d5 -->

**Date**: 2026-12-08
**Task**: AirPlay 与 Sonos 多端同步编组
**Branch**: `main`

### Summary

AirPlay 多台同步编组（新旧设备同组、共享 RTP 时间线、组延迟取最大）；Sonos 每台合成一行（迁移 0170）、Sonos 间原生编组、混入其他 AirPlay 设备自动改走 AirPlay；编组面板显示同步方式与切换提示。本地 main 快进，未推送，由 roomusic-48 推送发版 0.8.22。

### Git Commits

| Hash | Message |
|------|---------|
| `861647fa` | feat(airplay): AirPlay 多台同步编组，编组按协议分派 |
| `cd15b321` | test(airplay): 编组单元、竞态、集成与真实接收端测试，重录协议字段样本 |
| `634f78b8` | feat(player): 编组候选按共同协议筛选，AirPlay 设备可编组 |
| `bc9a3deb` | docs(spec): 编组合同扩到 AirPlay，README 更新多端同步 |
| `101ffc2e` | chore(task): AirPlay/Sonos 编组规划与实施记录 |
| `aa881141` | chore(task): AirPlay 编组验收记录 |
| `4ef70fdc` | feat(sonos): Sonos 原生编组，每台 Sonos 合成一行 |
| `c0c6935c` | test(sonos): 识别、合并与迁移往返、原生播放与编组、外部改组、混编切换测试与样本 |
| `ec6a8371` | feat(player): Sonos 设备行、编组面板显示同步方式与切换提示 |
| `760a1970` | docs(spec): Sonos 合同与编组协议选择，README 加 Sonos |
| `a0452edb` | chore(task): Sonos 编组设计与执行记录 |
| `e2579197` | test(samples): 诊断样本迁移版本同步到 0170 |
| `ce68c7c3` | test(deps): 依赖方向规则加入 Sonos 与 AirPlay 编组新增的包边 |
| `8b976bee` | chore(task): archive 12-08-multiroom-airplay-sonos、12-08-airplay-groups、12-08-sonos-groups |

### Testing

- [OK] 依赖门禁 TestPackageDependencyDirections、go build、devices/zones/playback/render/steward/apitools/platform/postgres/app 整包单测、前端契约测试与 typecheck 全过

### Status

[OK] **Completed**

### Next Steps

- 真实 Sonos 设备试听未做；Sonos 原生路线不做淡入淡出


## Session 127: 音频分析提速与播放优先
<!-- trellis-session: v=2 fp=60c69b7b1ccf985f -->

**Date**: 2026-12-09
**Task**: 音频分析提速与播放优先
**Branch**: `main`

### Summary

去掉分析间固定休息；正在播放与队列中的曲目优先分析（扫描中照样分析）；新增 ROOMUSIC_AUDIO_ANALYSIS_WORKERS（默认 1）；前端 pending 时 5 秒重读。Codex astra 实现、sol 测试，测试发现数据库退避被完成通知提前结束并已修复。

### Git Commits

| Hash | Message |
|------|---------|
| `756c3e71` | feat(analysis): 音频分析去掉固定休息、播放优先并支持并发 |

### Status

[OK] **Completed**


## Session 128: 声音相似推荐预研
<!-- trellis-session: v=2 fp=2beddc23d0a554e5 -->

**Date**: 2026-12-09
**Task**: 声音相似推荐预研
**Branch**: `main`

### Summary

评估 discogs-effnet、MusiCNN、LAION-CLAP：x86 单核 effnet 每首约 1.2 秒、FMA P@10 0.508（CLAP 0.534、MusiCNN 0.451）；推荐 effnet ONNX 走独立分析程序、模型打包进镜像；ARM 未测，未做主观试听；报告随任务本机归档

### Git Commits

(No commits - planning session)

### Status

[OK] **Completed**

### Next Steps

- 立项前在 ARM 设备上实测 effnet 速度


## Session 129: PTP 对时合入 app 容器
<!-- trellis-session: v=2 fp=7fcd026cfe03863b -->

**Date**: 2026-12-09
**Task**: PTP 对时合入 app 容器
**Branch**: `main`

### Summary

去掉独立 ptp 服务：进程内时钟、主程序 +p 文件能力与运行时提权、镜像直接以主程序为入口并在程序内等库；Compose 只剩 app 与 postgres；管理员 PTP 诊断接口；AirPlay 演练改单容器（linuxptp 失钟、编组等原生端点）；v0.8.23 升级注意。飞牛任务文档同步为依赖本任务。

### Git Commits

| Hash | Message |
|------|---------|
| `9c66fdb0` | feat(deploy): PTP 对时合入 app，生产只剩 app 与 postgres |

### Status

[OK] **Completed**


## Session 130: 自动整理查询压垮 Postgres CPU：合成复现与修复
<!-- trellis-session: v=2 fp=93e1e6149fa9a761 -->

**Date**: 2026-12-09
**Task**: 自动整理查询压垮 Postgres CPU：合成复现与修复
**Branch**: `main`

### Summary

另一部署（2.4 万艺人、9.8 万曲目）开启自动整理后队列查询超过 6 分钟。合成同规模数据复现：本地辅助关联发行与合并候选的可整理性检查把 uuid 转文字比较，每项重建全库可整理集合并整表扫 tracks；JIT 在并行工作进程里反复编译放大 9 倍；艺人家族 CTE 每次整表扫 artists。修复后变体数据下三条队列/进度查询从 >90s/>90s/9.2s 降到 767/891/575ms。应用连接与管家只读池统一 jit=off；生产 compose 打开 5 秒慢查询记录；顺带恢复两份生产 compose 等价校验。放弃 evidence 生成列（收益 4%–26%）。

### Git Commits

| Hash | Message |
|------|---------|
| `24e06a47` | fix(curation): 整理队列可整理性检查走索引、应用连接关闭 JIT、艺人家族按需展开 |

### Status

[OK] **Completed**


## Session 131: 声音相似推荐、每日推荐与 AI 歌单
<!-- trellis-session: v=2 fp=efcae82b463fdefd -->

**Date**: 2026-12-09
**Task**: 声音相似推荐、每日推荐与 AI 歌单
**Branch**: `main`

### Summary

effnet 声音向量与 505 个声音标签、相似曲目与自动续播、每日推荐、管家生成歌单草稿；Subsonic deletePlaylist 按官方 API 读 id；本机生产部署 local-a5d195c2 并验收

### Main Changes

- 声音分析接入后台工作者，模型与 ONNX Runtime 打进镜像
- 相似曲目接口、Subsonic 相似歌曲、播放区顺序队列末尾自动续播
- 每日推荐（管理员开关、每日生成、换一批、只读系统歌单、Subsonic 可见）
- 管家按描述生成歌单草稿卡片，多版对比、播放、保存

### Git Commits

| Hash | Message |
|------|---------|
| `3865a446` | docs(task): 声音相似推荐规划与测试夹具 |
| `7bd4e157` | feat(sonic): 声音向量分析程序与镜像打包 |
| `657f7498` | feat(sonic): 向量表与后台分析接入声音向量 |
| `2415be98` | feat(sonic): 相似索引、相似曲目接口与 Subsonic 相似歌曲 |
| `efe75ec9` | feat(zones): 顺序队列放到最后一首时自动续播相似曲目 |
| `ee8dc080` | feat(frontend): 播放相似曲目入口与自动续播开关 |
| `1ff428a8` | feat(sonic): 分析进度顶层改为响度与相似向量合并计数 |
| `f1a0746a` | docs(sonic): 声音相似推荐规范、README 对照与 v0.8.23 升级说明 |
| `17cb38a4` | feat(sonic): 分析时一并算出 505 个声音标签（流派、情绪、乐器） |
| `b87ec650` | feat(recommend): 每日推荐与 AI 生成歌单 |
| `6e589f9c` | docs(recommend): 同步每日推荐与 AI 歌单的规范、README 与 v0.8.23 升级说明 |
| `c1076d34` | fix(personal): 换一批没有足够新歌时保留原来那一批并提示 |
| `a5d195c2` | refactor(steward): 生成歌单按钮复用 useStewardHandoff，新对话主题作参数 |
| `be0a7bd7` | fix(subsonic): deletePlaylist 按官方 API 读取 id 参数 |
| `8ab08b46` | docs(release): v0.8.23 更新说明补上音频分析提速、管家报告问题、密码长度与整理队列修复 |

### Testing

- [OK] 改动包单测、依赖门禁、定向集成用例与前端相关用例；本机生产 A1–A5 验收通过

### Status

[OK] **Completed**

### Next Steps

- 本机生产升级到 v0.8.23 正式镜像


## Session 132: 整理链与数据库性能六项优化合入
<!-- trellis-session: v=2 fp=1f7bbedf819e44b4 -->

**Date**: 2026-12-09
**Task**: 整理链与数据库性能六项优化合入
**Branch**: `main`

### Summary

六个子任务并行完成，迁移 0176–0179，合入本地 main 未推送

### Main Changes

整理链与数据库性能六个子任务并行完成并合入本地 main（未推送）。

- attention-locks（0176）：关注项刷新改按 1024 个散列桶取事务锁。
- sql-indexes（0177）：外键与查询索引、修正值视图直出发行编号、六个关注项来源改语句级触发器；整批重试 145s→14.8s，删 100 首 3.2s→61ms，清理 1000 条操作 44.5s→1.3s。
- queue-triggers（0178）：队列按发行定向投影，批量领取与修正领取移出写锁；修复可空冲突聚合扫描与重判项全被占用时的改选。
- batch-refresh：批量刷新字段与署名、整批撤销分页（每段 50 条，next_cursor）。
- read-background（0179）：读取版本、进度 5 秒合并缓存、GET /catalog/totals、修正摘要接口、连接池 32/8。
- correction-layer-tokens：修正层输入精简、共享 Schema、只补失败项、摘要变化时屏蔽旧值后本地复核。

合并后修复：摘要变化后复核沿用原操作时重新发布字段；测试对齐进度缓存与署名夹具；补录摘要、分页撤销、曲库计数样本。


### Git Commits

| Hash | Message |
|------|---------|
| `a6bef777` | test(api): 补录修正摘要、分页撤销与曲库计数样本，进度样本去掉修正统计 |
| `56918522` | fix(curation): 摘要变化后复核沿用原操作时重新发布字段，合并后测试对齐进度缓存与署名夹具 |
| `c7a45271` | docs(spec): 补充修正摘要、分页撤销、曲库计数、写锁批次与语句级关注项触发器 |
| `d3341261` | fix(curation): 修复可空冲突聚合扫描、按需计算冲突项并让主署名冲突走索引 |
| `0bd33e2a` | test(catalog): 补充读取路径与后台循环的定向集成测试 |

### Testing

- [OK] 依赖门禁、28 个改动包单测、定向集成、API 样本、前端契约与 typecheck

### Status

[OK] **Completed**

### Next Steps

- 部署后跑修正层 fill-trial 对比 token 用量；推送待用户


## Session 133: 整理链与数据库优化遗留项补齐
<!-- trellis-session: v=2 fp=a03cee0418ce9477 -->

**Date**: 2026-12-10
**Task**: 整理链与数据库优化遗留项补齐
**Branch**: `main`

### Summary

按研究文档补齐遗留项：扫描收尾持锁收窄（K1–K8，0180）、整理层遗留（C1–C10，0181）、读取路径低影响项（E1–E8）；修复收件箱样本夹具艺人署名；合入本地 main 并同步样本

### Main Changes

- 0180 目录摘要索引，不为 observed_at 建索引以保 HOT
- 0181 模型设置后关注项后台每页 500 张刷新
- C2 插件顺序快照改为每轮读取一次

### Git Commits

| Hash | Message |
|------|---------|
| `2e27e08c` | perf(scan): 扫描收尾持锁收窄：目录摘要索引、缺失集合只算一次与空集提前返回 |
| `4be46b8d` | perf(curation): 整理层遗留：模型设置后关注项后台分批刷新、轮内复用就绪与插件顺序、艺人查询走索引 |
| `7b04e575` | test(inbox): 已修正样本夹具先建立艺人署名 |
| `01cb492c` | Merge branches 'qlqqs/read-leftovers', 'qlqqs/scan-lock-trim', 'qlqqs/curation-leftovers' and 'qlqqs/inbox-artist-refs' |
| `b6412361` | test(api): 迁移 0180、0181 合入后同步诊断与恢复预览样本版本号 |
| `d5f984db` | docs(spec): 登记迁移 0180、0181，补充不为扫描观察时间建索引的反模式 |

### Testing

- [OK] 三子任务实现与测试代理分开，各自定向集成通过；合入后三个样本集成、前端契约、依赖门禁通过

### Status

[OK] **Completed**

### Next Steps

- 推送（需用户）；部署含迁移 0176–0181；清理任务分支与工作树


## Session 134: 声音分析改为管理员开关，可暂停，线程数进网页
<!-- trellis-session: v=2 fp=02e93b907dde0186 -->

**Date**: 2026-12-11
**Task**: 声音分析改为管理员开关，可暂停，线程数进网页
**Branch**: `main`

### Summary

声音分析改由 设置 › 推荐 的开关控制并即时生效，新装默认关闭、已有曲目的实例升级后保持开启（迁移 0182），ROOMUSIC_SONIC_ANALYSIS=off 仍强制关闭；可暂停全库批量声音分析（播放与相似请求的曲目照常、暂停持久、在途立即取消不记失败）；线程数 1–16 进网页即时生效，未设置时沿用 ROOMUSIC_AUDIO_ANALYSIS_WORKERS；进度显示按最近一小时速度估计的剩余时间，概览显示已暂停。后端实现与测试由 Codex 完成，前端与文档由主代理完成；合入后编译与依赖门禁通过。未推送。

### Git Commits

| Hash | Message |
|------|---------|
| `3a938446` | feat(analysis): 声音分析改为管理员开关，可暂停，线程数进网页 |

### Status

[OK] **Completed**


## Session 135: 后台处理页与模型分层开关
<!-- trellis-session: v=2 fp=e78904b638931efb -->

**Date**: 2026-12-11
**Task**: 后台处理页与模型分层开关
**Branch**: `main`

### Summary

新增设置 › 后台处理页：自动整理、模型修正与模型判断（各自开关加暂停，0184）、声音分析、每日推荐与 12 行队列表集中一页；撤掉曲库自动整理标签页与推荐页并转向旧地址；全库重扫按层跳过或等待；DataTable 表内分段

### Git Commits

| Hash | Message |
|------|---------|
| `1a95279f` | feat(curation): 模型修正与模型判断分层开关、暂停，后台队列汇总接口（0184） |
| `9a05ca3f` | feat(frontend): 设置 › 后台处理页，自动整理、模型两层、声音分析、每日推荐与队列表集中一页 |
| `0db5fa5a` | docs(spec): 后台处理页、模型分层开关与队列接口的约定；任务文档 |

### Status

[OK] **Completed**


## Session 136: 单次最多回复与小上下文模型的修正分批
<!-- trellis-session: v=2 fp=81f77b2c0d5e3c03 -->

**Date**: 2026-12-11
**Task**: 单次最多回复与小上下文模型的修正分批
**Branch**: `task/model-context-window`

### Summary

设置页“上下文长度”分组收纳单次最多发送与新增的单次最多回复（0185，默认不限）；修正遇上游超长拒收改为对半拆批、只搁置单个范围；调高上限重开对应搁置的修正

### Main Changes

- 后端：max_output_tokens 传到修正、判断、诊断、试填；content_too_long 归入 request_budget；UpdateModelSettings 重开 request_budget/output_limit 修正范围
- 前端：上下文长度父行（本机提示与合计）、两项子设置；回复带不限
- 测试：修正调度集成用例补开 correction_enabled（0184 后新装默认关闭，原用例在本地 main 上已失败）

### Git Commits

| Hash | Message |
|------|---------|
| `0778e760` | feat(curation): 单次最多回复上限，修正遇上游超长拒收时拆批，调高上限后重开搁置的修正（0185） |
| `6650abf9` | feat(frontend): 模型设置的“上下文长度”分组，单次最多发送与单次最多回复 |
| `f7b4fe35` | docs(spec): 单次最多回复、修正拆批与重开规则；任务文档 |

### Testing

- [OK] go test 改动包单元（含依赖门禁）通过；集成定向：修正调度、设置重开、迁移往返 0185、StewardReader、APIResponseSamples 全量 19 组、InboxAPISamples 通过；前端 typecheck、eslint、10 个相关测试文件 1397 项通过

### Status

[OK] **Completed**

### Next Steps

- task/local-scope-keys-index 合入时改号 0186（已告知其会话）；本地 main 未推送


## Session 137: 本地整理范围按预存分组键查相连专辑
<!-- trellis-session: v=2 fp=1a3ae2f63ec2fe26 -->

**Date**: 2026-12-11
**Task**: 本地整理范围按预存分组键查相连专辑
**Branch**: `task/local-scope-keys-index`

### Summary

预存本地分组键（迁移 0186）、标脏触发器与后台分页刷新；平铺 1 万张单张读取 737→56 ms，每批投影 2639→175 ms；重扫写入约慢 4%

### Main Changes

- local_scope_keys/state/dirty/version 四表与触发器；indexedLocalGroups 迭代求连通；队列工人分页刷新

### Git Commits

| Hash | Message |
|------|---------|
| `1ff03ac1` | test(curation): 规模诊断补 1 万张平铺变体，新增扫描写入吞吐诊断 |
| `bfe97fc7` | feat(db): 本地整理分组键派生表与标脏触发器（0185） |
| `1ba172a2` | perf(curation): 本地整理范围按预存分组键迭代求连通，后台分页刷新脏发行 |
| `32626373` | test(curation): 预存分组键随机变更对照、刷新代次与版本用例；规模诊断测量前清空脏队列 |
| `13ef8dda` | Merge main into task/local-scope-keys-index；本地整理分组键迁移改号为 0186 |

### Testing

- [OK] 随机变更对照 241 步、刷新代次与版本用例；迁移往返、管家只读、样本、依赖门禁、五包单测、前端契约；library 207 集成用例

### Status

[OK] **Completed**

### Next Steps

- 未推送；推送前先跑分支 CI；发版写升级注意（0183 重写待办表、0186 首次启动全部标脏，刷新完成前读取不提速）


## Session 138: 数据库内置进 app 镜像（单容器）
<!-- trellis-session: v=2 fp=be254a6915e99b8e -->

**Date**: 2026-12-12
**Task**: 数据库内置进 app 镜像（单容器）
**Branch**: `main`

### Summary

回应 issue #1/#2：Postgres 放进 app 镜像由应用作为子进程启动；未配外部库时用内置库，自动接管旧 postgres 目录（含飞牛 v0.8.26 升级）；旧库运行中拒绝启动且不改属主；两容器写法保留为 compose.external-db.yaml；ADR 0015。真实容器部署测试、外部库备份恢复集成测试通过；CI 仅剩 main 上原有的样本日期写死失败。飞牛真机升级待验，更新说明草稿在归档任务的 release-notes-draft.md。

### Git Commits

| Hash | Message |
|------|---------|
| `350556e7` | feat(platform): 未配置外部数据库时由应用启动内置 PostgreSQL |
| `22a13485` | feat(deploy): 生产、NAS 与飞牛改为单容器，两容器写法保留为外部库文件 |
| `2f15b35f` | fix(platform): 在运行中的容器里执行命令行时直接使用已启动的内置数据库 |
| `beda7a74` | docs: 单容器部署、两容器照常升级与切换、ADR 0015、PostgreSQL 许可 |
| `606fb83a` | test: 内置库目录判定、套接字连接与单容器部署场景 |
| `88b5a4f1` | chore(app): 登记 platform/postgres/embedded 的依赖方向 |
| `036e9f97` | fix(deploy): 旧数据库容器仍在使用目录时入口脚本不改属主、直接拒绝启动 |

### Status

[OK] **Completed**


## Session 139: 写入文件标签：审查修复、CI 收尾并合入 main
<!-- trellis-session: v=2 fp=3f1d034fe399319a -->

**Date**: 2026-12-12
**Task**: 写入文件标签：审查修复、CI 收尾并合入 main
**Branch**: `main`

### Summary

结构审查四项修复（扫描与恢复、批量预取、规则归一、界面跟踪与预览）及恢复备份后取消进行中批次；根目录无专辑名文件误判外改修复；与内置 Postgres 合并，ADR 改为 0016；CI 修复：数据目录打开方式、播放验收白名单、前端与端到端用例跟上新行和菜单项、试填只读用例等关注项刷新空闲；第四轮 CI 全绿后快进合入 main（0c3d9964），删分支与工作目录。未做：独立测试实例上用复制目录验收、发版说明补写入文件标签、界面截图稿更新给 qlqq 看。

### Git Commits

| Hash | Message |
|------|---------|
| `d67524ba` | fix(tagwriteback): 审查修复（界面） |
| `f5f52a38` | fix(tagwriteback): 审查修复（数据安全、对账与规则归属） |
| `c535b5b3` | test(tagwriteback): 审查修复的测试（备份恢复、同步失败、对账、音频帧、尾标签、外改、部分可信） |
| `0b6bb571` | fix(tagwriteback): 扫描与写入前后解析共用原件路径，根目录下无专辑名的文件写后不再误判外改 |
| `cc7602e0` | fix(tagwriteback): CI 发现的问题 |
| `a6cad932` | test(frontend): 全库处理七行、管理菜单与目录列表字段跟上写入文件标签 |
| `0c3d9964` | test(cmd): 试填只读用例等关注项刷新空闲后再取基线 |

### Status

[OK] **Completed**


## Session 140: 飞牛原生 fpk：真机测试、修复与合入
<!-- trellis-session: v=2 fp=4142595f3016cc4e -->

**Date**: 2026-12-13
**Task**: 飞牛原生 fpk：真机测试、修复与合入
**Branch**: `main`

### Summary

飞牛包改为原生 fpk 并合入 main（ed014648）。本机建持久飞牛测试机（fnOS 1.2.1202，qemux/qemu），真机验证 Docker 版升级迁移、授权目录即时可用、启停与崩溃恢复、v0.8.26 拒绝升级、全新安装、卸载；真机发现上层目录只有穿越权限导致上传写回失效（OpenMusicDirectory 改 O_PATH 逐级查找）、升级脚本无 docker 权限（删除）。新增卸载向导可选删除应用数据。分支 CI 一片 AirPlay 时序偶发失败，重跑通过。未验：签名包升级后是否自动启动、局域网投放、arm。

### Git Commits

| Hash | Message |
|------|---------|
| `852c1d04` | feat(fnos): 飞牛安装包改为原生 fpk |
| `31866658` | fix(fnos): 自检里的 ffmpeg 不再读标准输入 |
| `bd8f2106` | fix(fnos): 上层目录只有穿越权限时也能写入音乐目录 |
| `143d06bf` | feat(fnos): 卸载时可选择删除应用数据 |
| `ed014648` | chore(task): 飞牛原生 fpk 任务资料与真机结果 |

### Status

[OK] **Completed**


## Session 141: 管家输入估算校准与上下文容量提示
<!-- trellis-session: v=2 fp=507f74a6c8e65be1 -->

**Date**: 2026-12-13
**Task**: 管家输入估算校准与上下文容量提示
**Branch**: `main`

### Summary

别人本地 32k 模型首条消息就报输入超预算：按字符类别校准 token 估算；模型上下文小于管家所需时以 context_too_small 结束并写明需要多大，设置检测结果显示上下文长度（未报告时说明所需）；整理单次发送按模型上下文封顶，整理模型表单移到 Agent 页一直展开；管家建议换成诊断问题并提 issue，管理员多一条分析新入库整理。工具按需加载评估后不做（全量工具管理员首轮约需 51.2k），规划归档 temp/archive/2026-12-13。

### Git Commits

| Hash | Message |
|------|---------|
| `f9ef3061` | fix(steward): 校准输入估算，上下文不够时直接说明，整理按模型上下文封顶 |
| `64b5d199` | feat(steward): 管家建议换成诊断问题并提交 issue，管理员多一条分析新入库的整理 |
| `b2289a8c` | fix(steward): 模型不报告上下文长度时也指引需要多大的上下文 |

### Status

[OK] **Completed**


## Session 142: 响度分析三挡开关
<!-- trellis-session: v=2 fp=170ad7443591d376 -->

**Date**: 2026-12-16
**Task**: 响度分析三挡开关
**Branch**: `main`

### Summary

响度分析增加全库/播放时/关闭三挡（迁移 0188，默认全库）；概览进度在响度非全库时只算声音，都不跑全库显示已关闭；设置页改为音频分析组；后端、前端测试与样本由 Codex 子代理完成

### Git Commits

| Hash | Message |
|------|---------|
| `69e18b74` | feat(analysis): 响度分析可设为全库、播放时、关闭三挡 |

### Status

[OK] **Completed**


## Session 143: 新用户上手引导：清单必做加可选、文件夹浏览按部署方式说明、设置首页
<!-- trellis-session: v=2 fp=3cd0c7c9a33d96b7 -->

**Date**: 2026-12-17
**Task**: 新用户上手引导：清单必做加可选、文件夹浏览按部署方式说明、设置首页
**Branch**: `main`

### Summary

根据用户反馈“研究一天还没能用起来”，开始使用清单改为必做两步（音乐目录、开始听）加可选小节（管家模型、自动整理）；文件夹浏览接口加 deployment 与 empty，浏览器底部按飞牛或 Docker 说明找不到音乐文件夹的做法，空文件夹单独提示，Docker 路径被拒时说明容器路径；管理员资料库为空时设置首页进曲库；添加目录副标题改为先引导点选。

### Git Commits

| Hash | Message |
|------|---------|
| `687b20f3` | feat(onboarding): 开始使用清单分必做与可选，文件夹浏览器按部署方式说明 |
| `757d90ed` | feat(library): 文件夹浏览结果带部署方式与是否为空 |
| `888587f5` | test(library): 文件夹浏览的部署方式与空文件夹判断 |
| `5e67f12b` | test(onboarding): 开始使用清单、文件夹浏览提示与设置首页 |
| `17037a65` | docs(task): 新用户上手引导的任务文档 |

### Status

[OK] **Completed**


## Session 144: 专辑介绍与模型补全
<!-- trellis-session: v=2 fp=9f8fbbe6ea9968ac -->

**Date**: 2026-12-19
**Task**: 专辑介绍与模型补全
**Branch**: `main`

### Summary

专辑介绍（迁移 0190，每个版本一份，外部来源、插件 album_description、人工改写），专辑页显示与编辑并与曲目时长列对齐；模型补全队列为艺人和专辑联网写带引用的介绍，submit_description 校验引用，管家工具与后台队列接入；CI 修复后合入 main，main CI 通过（AirPlay 计时用例偶发失败，重跑通过）

### Git Commits

| Hash | Message |
|------|---------|
| `7cd24d41` | docs(trellis): 专辑介绍与模型补全的规划 |
| `356f3939` | feat(backend): 专辑介绍（每个版本一份，外部来源与人工改写） |
| `bf1a8669` | test(backend): 专辑介绍的迁移、来源、接口与撤销用例，重录 API 样本 |
| `9c86c70b` | feat(frontend): 专辑页显示与编辑介绍，艺人简介与专辑介绍共用文字块 |
| `123eb430` | docs(trellis): 专辑介绍的位置定为版本切换之下 |
| `34394f64` | fix(frontend): 专辑介绍与曲目表同宽，右边对齐时长列 |
| `3d0faca2` | feat(plugins): 插件可提供专辑介绍（album_description） |
| `ff2c7214` | test(plugins): 插件专辑介绍的校验、按组与按名字两条路径、屏蔽与重新处理 |
| `2bc048ad` | feat(frontend): 插件能力列表加入专辑介绍 |
| `c0ebc23c` | fix(ci): 专辑介绍合入后的测试预期、管家登记与前端允许清单 |
| `1e84d902` | test(steward): 登记模型补全的七条管理员路由 |
| `1c8e5eda` | feat(curation): 模型补全介绍（艺人与专辑共用的手动队列） |
| `d01769c7` | test(curation): 模型补全介绍的候选、额度、引用核对、撤销与接口样本 |
| `c3a9768f` | feat(frontend): 模型补全的单项按钮、后台启停与队列行 |
| `ab4aa631` | docs: README 更正网络搜索的说明，补上专辑介绍与模型补全 |
| `3c891294` | docs(spec): 专辑介绍、插件能力与模型补全的合同 |
| `9894036c` | test(frontend): 后台队列表的顺序加上专辑介绍 |
| `3a08ea19` | test(frontend): 后台队列表的顺序加上模型补全 |
| `8e7c87b2` | test(app): 后台专用工具清单加上 submit_description |

### Status

[OK] **Completed**


## Session 145: 飞牛版目录访问限制在授权目录内
<!-- trellis-session: v=2 fp=8e865fadea45782f -->

**Date**: 2026-12-19
**Task**: 飞牛版目录访问限制在授权目录内
**Branch**: `main`

### Summary

飞牛上架审核指出登录后文件夹接口能列出宿主 /tmp。飞牛模式下浏览、登记、改路径、扫描、播放与写回改为只认共享文件夹和可访问文件列表（检查点 registeredRootAvailable 与 OpenMusicDirectory），授权目录本身的上一级回到列表；用户选择已登记的列表外目录一并停用。前端飞牛被拒提示、规范与 install-nas 文档同步。验证：library 整包单测、依赖门禁、5 个飞牛/样本集成用例、前端 library-roots 测试与 typecheck。未在飞牛测试机实测。

### Git Commits

| Hash | Message |
|------|---------|
| `45d2be04` | fix(library): 飞牛版目录访问限制在授权目录内 |

### Status

[OK] **Completed**


## Session 146: 模型补全改为模型整理的独立开关
<!-- trellis-session: v=2 fp=31590086b18eefaf -->

**Date**: 2026-12-19
**Task**: 模型补全改为模型整理的独立开关
**Branch**: `main`

### Summary

模型补全去掉手动队列与单项按钮，改为模型整理里与模型修正、模型判断并列的一层开关（带暂停，默认关闭），开启后自动登记并补登存量；额度只用 Agent 设置里的每日限额，去掉单项和单轮上限；迁移 0190 直接改写（未发版）；分支 CI 全绿后合入。

### Git Commits

| Hash | Message |
|------|---------|
| `c83960b0` | feat(curation): 模型补全改为模型整理的独立一层开关 |
| `c0bc3a53` | test(curation): 模型补全独立开关的设置、调度与样本 |
| `47a96d1f` | feat(frontend): 模型补全改为模型整理里的一层开关 |
| `64f79afc` | fix(frontend): 未配模型时的提示写上模型补全 |
| `eb855188` | fix(curation): 模型补全关闭时不登记介绍项，开启后补登存量 |
| `95ddc4ae` | test(curation): 模型补全关闭不登记、开启后补登 |
| `edf45495` | Merge branch 'qlqqs/desc-auto': 模型补全改为模型整理的独立开关 |

### Status

[OK] **Completed**


## Session 147: 模型补全提示词与输入改进
<!-- trellis-session: v=2 fp=c25970f215e9387b -->

**Date**: 2026-12-19
**Task**: 模型补全提示词与输入改进
**Branch**: `main`

### Summary

按 Opus 评审重写介绍提示词；题面加 local_track_count/artists/local_tracks/reference_links、languages 按账号语言；引用核对放宽（标点、&/and、日文新旧字形、合作署名逐位）、截断网页重新抓取；介绍任务接来源重试；补登包含搁置项随输入变化重开

### Git Commits

| Hash | Message |
|------|---------|
| `b766addc` | feat(curation): 模型补全改写提示词，补题面字段并放宽引用名字比对 |

### Status

[OK] **Completed**


## Session 148: 介绍与简介按语言各存一份
<!-- trellis-session: v=2 fp=a829459050983528 -->

**Date**: 2026-12-20
**Task**: 介绍与简介按语言各存一份
**Branch**: `qlqqs/bilingual-descriptions`

### Summary

介绍与简介按中英文各存一份（迁移 0191），界面按用户语言显示、缺时回退另一种；模型补全补写开启整理账号语言的那份；管理员编辑框可切换中英文。合入 main（9f74a916），含此前未推送的 c99dc347。

### Main Changes

- 四张表按对象加语言存介绍与简介；显示先按用户语言再按来源排名，缺时回退另一种语言
- 程序补全按语言各取首个命中；模型补全按开启整理账号的语言补写，证据带 lang 与已有介绍，提示词同步改写
- 编辑框加中文/English 切换：按语言精确读取并预取、分语言草稿、未保存提示、保存时锁定；标记错误必须带语言，不兼容旧请求
- 回滚迁移每张表每个对象留一行：手动留中文，外部留排名最高的，平手取中文
- 规范 artist-guidelines、curation-contracts 与中英 README 同步；另含 c99dc347（模型补全引用核对拉丁字母名字按词比对、搁置项重开清零单项用量）
- 合并上游 Go 1.26.12 时解决 inbox 四个报告样本冲突：迁移号与 Go 版本在同一行，两边都保留

### Git Commits

| Hash | Message |
|------|---------|
| `c99dc347` | fix(curation): 模型补全引用核对拉丁字母名字按词比对，搁置项重开清零单项用量 |
| `74b948c4` | feat(curation): 介绍与简介按语言各存一份，编辑框可切换中英文 |
| `5877b656` | test(curation): 双语介绍的前后端用例，补录接口样本 |
| `7c55e7c5` | test(curation): 收件箱报告与备份预览样本的迁移号随 0191 更新 |
| `9f74a916` | Merge branch 'qlqqs/bilingual-descriptions': 介绍与简介按语言各存一份，编辑时可切换中英文 |

### Testing

- [OK] 分支远程 CI：7c55e7c5 全部通过；合并 main 后 4ee783af 首轮第 6 片 AirPlay 共同首包偶发失败，rerun --failed 后 18 个作业全部通过
- [OK] 子代理定向验证：后端集成用例、迁移 0191 往返、5 个双语接口样本、steward 媒体语言用例、前端 media-text 13 条与接口契约测试

### Status

[OK] **Completed**

### Next Steps

- 下一版更新说明写双语介绍及升级注意：介绍步骤全库重跑一次，旧页面刷新后才能标记错误
- 部署后核对：Kaelis、Shuyukan 补出中文版且保留英文原文
- 考虑放宽 TestPostgreSQLAirPlayGroupLeaseAfterPlaylistEnd 的一秒窗口


## Session 149: 12-20 代码扫描问题修复
<!-- trellis-session: v=2 fp=8ca1465e20985e80 -->

**Date**: 2026-12-21
**Task**: 12-20 代码扫描问题修复
**Branch**: `fix/scan-20261220`

### Summary

按 12-20 全项目扫描报告修复部署、扫描、模型运行、身份安全、整理值、播放、数据库与前端问题，不含结构重构；新增迁移 0192、0193。

### Main Changes

- 来源：12-20 全项目只读扫描报告（本机 temp/code-scan-20261220/report.md）。范围是能修的都修，不含结构重构；33 条决定及依据在本机归档的 12-20-scan-fixes/prd.md（归档目录不入库）
- 组织：父任务加 8 个子任务，都合入集成分支。后端由 Orca 启动的 Opus 5.5 实现，另派代理写测试；前端由主代理实现；同时最多 3 个子代理
- 部署：先监听后迁移，启动期 /readyz 回 503 并显示说明页；PUID 非 0 降权保留低端口能力；Actions 固定 SHA，启用 Dependabot；钉死的 PostgreSQL 镜像升到 18.7
- 扫描：写回基线按值复制，不再并发读写同一 map；流派与署名线性累积；侧车文件安全打开；TagLib 实例只挂单个文件
- 模型运行：修正批次收到 400 拆成单项重发；短重试；日额度按在途预留并发均分
- 身份与安全：Subsonic 限流只计核对失败；改密、重置与命令行 reset-password 作废 API 密钥和管家令牌；删除管家专用的目录工具；出站判断放行 fake-ip 网段
- 整理值：片段核对加词边界；已核实的值整轮替换后不回到待核实（迁移 0192）；删除 AutoCorrectRelease
- 播放：PTP 换网卡保留未变网卡的对端；图片解码限并发；NTP 锁外重建；删除旧直出接口与播放区 import 命令
- 数据库：内置库锁表 512；操作记录与歌曲页走索引；全库艺人网页查找后台分页入队；锁内 IO 移出；迁移 0193 补 8 个索引并删除 imported_at
- 前端：拖动松手才定位、上传会话加代次、长队列分段渲染、管家只重渲染生成中的回合、扫描详情页懒加载
- 远程 CI 挡下两轮：第一轮 Go 7 条、前端 3 条、e2e 与真实播放各 1 条，第二轮剩 8 条输入估算用例。多数是测试没跟上有意改动；另有三处真问题：外部选版并发的报错、扫描遇文件租约、估算误计缓存键


### Git Commits

| Hash | Message |
|------|---------|
| `ae9ecafd` | fix(deploy): 先监听后迁移、PUID 降权保留低端口、供应链固定与 PG 18.7 |
| `f1ec25f1` | fix(library): 扫描写回基线按值复制、流派与署名线性累积、安全打开与 TagLib 隔离 |
| `5a281666` | fix(curation): 模型修正整批被拒拆单项、短重试与日额度并发预留 |
| `f0a01cf8` | fix(frontend): 扫描报告前端修复（拖动定位、上传竞态、长队列与管家流式渲染等） |
| `15d2caeb` | test(frontend): 契约表删除旧直出接口的错误样本登记 |
| `b19f51cb` | test(frontend): 扫描修复前端用例（拖动定位、上传竞态、长队列、流式渲染、代理密码等） |
| `648682b1` | fix(identity): Subsonic 合法并发不再判猜密码，改密与重置作废密钥和令牌 |
| `792ce2b1` | fix(curation): 片段核对加词边界，已核实的值整轮替换后不回到待核实 |
| `cb5d4c6e` | fix(playback): PTP 换网卡不清空对端、图片解码限并发、删除旧直出接口与队列导入 |
| `a86cf242` | fix(dsp): FFT 实数变换缓冲改为首次使用时分配 |
| `c93bd1c2` | fix(db): 内置库锁表、操作记录走索引、艺人后台入队、缺失索引与锁内 IO |
| `3551b22a` | fix(frontend): 测试跟上扫描修复的有意改动，信号路径电平余量走词条 |
| `074c474d` | fix: 外部选版并发先报状态已变化、扫描遇文件租约改阻塞打开、估算不计缓存键 |
| `0a677fff` | test(curation): 调度与试填用例跟上短重试与日额度预留 |
| `4b5cd7d7` | test(app): 输入估算助手与 RequestTokens 同口径，不计缓存键 |

### Testing

- [OK] 远程 CI 第三轮 run 50693615191（3617625a）：18 个作业全部通过
- [OK] 各子任务的改动包单测与定向集成用例由子代理运行；主代理每次合入后跑 go build 与依赖门禁

### Status

[OK] **Completed**

### Next Steps

- 下一版更新说明写升级注意：改密作废密钥与令牌、两容器大库先调锁表参数、PostgreSQL 18.7、删除旧直出接口、代理改目标重输密码与图片 16Mi 像素上限、先监听后迁移
- Dependabot 合入 main 后生效，留意它提的 PR；PostgreSQL 镜像的 PR 要同步 scripts/pg-client-pinned.sh 等处
- 没修的遗留项在本机 temp/scan-fix-dispatch/final-report.md


## Session 150: 扫描整理阶段归组核对慢查询与取消不及时
<!-- trellis-session: v=2 fp=8215328168841038 -->

**Date**: 2026-12-22
**Task**: 扫描整理阶段归组核对慢查询与取消不及时
**Branch**: `qlqqs/riff-legacy-text`

### Summary

归组方案核对改为集合式比对，对齐前先更新暂存表统计；整理阶段语句在取消或停机时用 pg_cancel_backend 中断，持锁连接保持可用。PR #33 合入 main，CI 全绿，未发版未部署。

### Git Commits

| Hash | Message |
|------|---------|
| `9c2a5689` | fix(scan): 归组方案核对不再随方案数变慢，整理阶段能及时取消 |
| `82a2800a` | Merge pull request #33 from qlqqs/qlqqs/scan-grouping-align-slow |

### Status

[OK] **Completed**


## Session 151: WAV/AIFF/DFF 无编码文本按旧编码处理
<!-- trellis-session: v=2 fp=b54884ae591c5818 -->

**Date**: 2026-12-22
**Task**: WAV/AIFF/DFF 无编码文本按旧编码处理
**Branch**: `qlqqs/riff-legacy-text`

### Summary

用户样本 WAV 的 GBK INFO 块让艺人证据校验失败、整个文件解析失败；无编码文本改走 ID3 编码字节 0 的旧编码路径，格式版本 wav/aif 3、dff 4。PR #32 合入（dfd6f7d9）。

### Git Commits

| Hash | Message |
|------|---------|
| `6a02be55` | fix(parser): WAV/AIFF/DFF 无编码文本按旧编码处理 |

### Testing

- [OK] parser 整包、TestScannerRIFFLegacyInfoDecodesPerRelease、依赖方向门禁；CI 全绿（第 9 片 ArtistManualRejectConcurrentRevert 偶发失败，重跑通过）

### Status

[OK] **Completed**


## Session 152: 落实 12-22 代码与架构审查
<!-- trellis-session: v=2 fp=be0e1a4221d84f98 -->

**Date**: 2026-12-23
**Task**: 落实 12-22 代码与架构审查
**Branch**: `qlqqs/review-1222`

### Summary

按 12-22 审查报告把四批都做完：修缺陷、删走不到的旧代码、加自动检查、拆开超长规范；新增迁移 0194。PR #34 合入 main，未发版、未部署。

### Main Changes

- 来源：12-22 只读审查报告（本机 temp/，不入库），四批由用户全选；父任务加 4 个子任务。后端由 Orca 启动的 Opus 5.5 实现，另派代理写测试；前端与文档由主代理完成；同时最多 3 个子代理
- 播放与设备：音箱拒绝调音量、曲目信息、暂停或换曲时不再当成掉线；第二个标签页关掉后第一个能接回声音；队列首次读取失败后自动重读；一张网卡监听失败不影响其他网卡发现 Squeezebox
- 操作记录与待处理：艺人图片、简介、对应和“确认不匹配”的记录能打开；遇到不认识的取值只影响那一条；“已忽略”列表认全后端给出的对象和值
- 上传、登录、设置：取消失败的文件夹继续上传，重试同时最多两个文件，上一位用户的结果不进下一位的界面；同一来源同时最多核对 30 个密码；采样率策略里从未实现的 dsd 删掉，已存的由迁移 0194 改成“不转换”
- 删旧代码：模型识别判断、旧建议的采纳与拒绝、旧待处理页，以及依赖不再出现的取值的分支；产品代码后端净减约 2,950 行、前端约 1,150 行；逐条原因在 12-22-review-dead-code/tests.md（归档目录不入库）
- 自动检查：TestAPIEnums 与前端用例核对两边取值，TestTableOwnership 核对每张表由谁写，lint 规则 roomusic/module-boundaries 限定前端引用；CI 新增 Backend analysis、规范检查与播放隔离脚本自测
- 规范：13 份超过 32 KB 的按主题拆开，只搬动不改写，改正过时的目录说明

### Git Commits

| Hash | Message |
|------|---------|
| `2103b2ea` | fix(frontend): 操作记录页遇到艺人图片、简介、外部匹配和“确认不匹配”时能打开 |
| `20c556d8` | fix(frontend): 队列读取失败后能恢复，键盘调进度失焦即提交，后台整理按单项用量结束时正常显示 |
| `860e0f05` | fix(devices): 设备拒绝一条命令不再打断播放 |
| `4c5b02d6` | fix(logging): 默认日志器的输出也进系统日志 |
| `9d8439aa` | fix(slimproto): 一张网卡监听失败不影响其他网卡 |
| `b5cf81a2` | fix(identity): 同一来源同时核对的密码数有上限 |
| `561ce345` | fix(zones): 去掉从未实现的采样率策略 dsd |
| `017fe4d6` | fix(library): 上传队列的取消、重试与会话结束 |
| `68a13393` | fix(player): 第二个标签页关掉后，第一个能接回声音 |
| `ca36d059` | fix(devices): 换曲被拒不重放播完的那首，重推隔 1 秒 |
| `b9211b01` | refactor(curation): 删掉模型识别判断与旧建议采纳的代码 |
| `bb8117a8` | refactor(curation): 旧识别判断收尾，采纳与并入只留现行路径 |
| `12ade4e3` | refactor(backend): 删掉其余模块里只有测试在用的函数 |
| `e6a1cb25` | refactor(curation): 清掉依赖不再出现的取值的旧分支 |
| `40173a58` | refactor(frontend): 删除走不到的旧页面代码 |
| `1717951e` | test(app): 核对每张表由哪些模块直接写 |
| `7f00adc9` | test(app): 从源码收集接口字段的全部取值 |
| `708fac24` | refactor(frontend): 功能之间只经公开入口引用，由 lint 检查 |
| `149bc476` | ci: 加静态检查、漏洞检查与播放隔离脚本的自测 |
| `4eec6080` | docs(spec): 13 份超长规范按主题拆开，只搬动不改写 |
| `be63ecf5` | test(app): 样本用例的假密码换成不会撞上随机 UUID 的值 |
| `0c0dd461` | Merge pull request #34 from qlqqs/qlqqs/review-1222 |

### Testing

- [OK] 远程 CI run 51320972759（be63ecf5）：19 个作业一次全部通过。前两轮各有一条与本批改动无关的偶发失败：AirPlay 组租约首包（未修）、样本用例的假密码撞上随机 UUID（已改）
- [OK] 本机：改动包单测、依赖方向与两项新检查、go build、go vet、staticcheck、govulncheck，前端 lint、typecheck 与相关用例；改写的集成用例逐个跑过；四项自动检查用故意写错的改动确认会失败

### Status

[OK] **Completed**

### Next Steps

- 下一版更新说明写 PR #34 的修复与迁移 0194，没有其他升级注意
- 没在真实音箱上试过被拒的命令，设备部分只用假设备核对
- curation_pending_items.route 列与 waiting_route 状态只剩历史数据，彻底去掉要加迁移，未立项


## Session 153: 重新设计 Agent 设置页，准备 v0.8.39
<!-- trellis-session: v=2 fp=61921aef84536588 -->

**Date**: 2026-12-24
**Task**: 重新设计 Agent 设置页，准备 v0.8.39
**Branch**: `main`

### Summary

Agent 设置页改成三个标签页与两步接入，PR #39 合入；v0.8.39 更新说明已写。

### Main Changes

- 模型用途集中在一张卡，换模型先检测；访问标签页改名 MCP与访问
- OptionPicker 提交中用 aria-disabled 保留焦点（首轮 CI 查出）

### Git Commits

| Hash | Message |
|------|---------|
| `b3920c5a` | feat(frontend): 重新设计 Agent 设置页 |
| `74dea9e2` | fix(frontend): 选完模型后保存期间焦点留在按钮上 |
| `9e41a392` | Merge pull request #39 from qlqqs/qlqqs/agent-settings-redesign |

### Testing

- [OK] [OK] 远程 CI run 51523027189（74dea9e2）全部通过

### Status

[OK] **Completed**

### Next Steps

- 没有连真实模型服务试过；手机上令牌的删除图标单独占一行、英文 OpenAI-compatible 折行未改


## Session 154: 整理链路审查：39 条全部修复并合入
<!-- trellis-session: v=2 fp=a90c9d92318da0ee -->

**Date**: 2026-12-28
**Task**: 整理链路审查：39 条全部修复并合入
**Branch**: `main`

### Summary

对自动整理链路做全面审查，查出 39 条，分六个子任务全部修完，经远程 CI 后合入 main。没有迁移，没有发版和部署。

### Main Changes

- 识别：编号合并后跟随跳转；带空介质、解不了码的歌和占位编号不再拖住专辑；规则版本 122
- 扫描：异常标签的文件照常入库；读不了的文件不挡整张专辑；全库重做能走完
- 模型：每张专辑单独一个修正范围，旧值在新答案写入前保留，撤销过的不重复付费
- 调度：单项失败只影响自己，来源断开时每次只试一项，恢复后一起排回；查询出错每天自动再试
- 收尾：旧曲目清掉后仍能撤销；更正艺人条目时一起撤下旧条目带来的资料
- 界面：查询出错的专辑进“待处理 › 外部来源”，来源对照和专辑页写明还没有结论的原因

### Git Commits

| Hash | Message |
|------|---------|
| `af2239d3` | Merge branch 'qlqqs/review-1228': 整理链路审查的 39 条修复 |

### Testing

- [OK] 远程 CI run 52338864198 全部通过；三条跨任务验收用例在改动前的代码上都失败

### Status

[OK] **Completed**

### Next Steps

- 发版时用父任务归档目录里的 release-notes-draft.md，补英文
- 遗留项见记忆 curation-review-2026-12-28


## Session 155: 20 万张专辑规模优化：27 个子任务合入
<!-- trellis-session: v=2 fp=bb5ddfd8b3d70f64 -->

**Date**: 2026-12-29
**Task**: 20 万张专辑规模优化：27 个子任务合入
**Branch**: `main`

### Summary

按 20 万张专辑、16 GB 流畅 8 GB 能用的目标做全面审查，分 27 个子任务修改，扫描只改写法不改结果；经远程 CI 后合入 main。迁移 0196–0201，没有发版和部署。

### Main Changes

- 扫描：暂存、解析缓存、指纹、附件成批写；没有改动的日常扫描不再逐首改写、不重算确认签名；监听不占满 inotify 名额；删掉不再使用的暂存索引（0201）
- 数据库：内置库参数随内存调整、大表自动清理阈值（0196）；字段层按差异写入
- 浏览与搜索：Subsonic 浏览缓存后台重建；专辑页、最近新增、概览统计走缓存；带词列表有界计数“1,000+”；search3 复用分层取页；艺人计数按修订号缓存
- 个人数据与播放：收藏、歌单成批读；播放记录汇总表（0200）；队列保存按改动增长
- 整理与后台：进度与队列计数缓存；写入与忽略记录增量投影；分析候选大页取；相似向量存文件、后台增量刷新
- 治理、管家与运维：认领与收件箱按版本缓存；GOMEMLIMIT 自动设置、gzip；备份前查空间、恢复并行导入；网页封面按尺寸取缩略图；警告日志单独留环

### Git Commits

| Hash | Message |
|------|---------|
| `68e5a041` | Merge branch 'qlqqs/scale-200k': 20 万张专辑规模优化 |

### Testing

- [OK] [OK] 远程 CI run 52429496424 全部通过（集成分支 49163c29，与合入提交文件树一致）；各子任务测试代理的变异检查全部被用例抓到

### Status

[OK] **Completed**

### Next Steps

- 发版时把父任务归档目录里的 release-notes-draft.md 与整理链路审查那份合并，补英文
- 遗留项见记忆 scale-200k-2026-12-28 与 temp/archive/2026-12-29/scale-review-20261228/final-report.md


## Session 156: 发行对比重做与管家大屏布局验收收尾
<!-- trellis-session: v=2 fp=0d14a25b1b31dc4e -->

**Date**: 2026-12-30
**Task**: 发行对比重做与管家大屏布局验收收尾
**Branch**: `main`

### Summary

发行并排对比、精简发行标签、管家大屏同列布局已完成；用户确认多宽度深浅色截图后合入本地 main，任务已归档、独立任务工作目录和分支已清理，未推送、未发版。

### Main Changes

- 最终审查修复窄屏曲目数差，更新两份真实服务测试旧断言并同步设计与规范。
- 任务已归档到 .trellis/tasks/archive/2026-12/12-29-release-compare-steward-wide（本机归档）；截图与测试报告保留于 temp/vc-redesign，工作目录中的测试产物移至 temp/archive/2026-12-30/release-compare-steward-wide。

### Git Commits

| Hash | Message |
|------|---------|
| `ce099338` | feat(frontend): 重做发行对比与标签，调整管家大屏布局 |

### Testing

- [OK] mise exec -- npm run lint、npm run typecheck、npm run build 通过；最后改动的定向 ESLint 通过。
- [OK] mise exec -- npx vitest run src/app/version-comparison.test.tsx：31 项通过；最终截图与布局补核对 17 项通过（含英文 375px 默认发行无重叠）。
- [OK] 未改部分沿用前三轮定向验证；两个真实服务用例本轮未执行，未做全量测试、其他浏览器或人工读屏验证。构建存在已有循环导入分块优化警告，退出码为 0。

### Status

[OK] **Completed**

### Next Steps

- 本任务已完成；未推送、未发版。


## Session 157: 恢复扫描进度四位小数显示
<!-- trellis-session: v=2 fp=8586fce2c4b7f699 -->

**Date**: 2026-12-30
**Task**: 恢复扫描进度四位小数显示
**Branch**: `main`

### Summary

从本机归档恢复 75 个扫描进度相关文件，排除 4 个临时截图脚本，直接合入本地 main。

### Main Changes

- 扫描进度改为百万分比，前端显示四位小数。进度对象采用版本 2，前后端需同步升级。已纳入 0202 迁移和回退 SQL，未操作数据库。

### Git Commits

| Hash | Message |
|------|---------|
| `599d7411` | feat(scan): 提高扫描进度精度并显示四位小数 |

### Testing

- [OK] 按用户要求不运行测试。仅核对恢复的文件清单、归档原始内容及 Git 合入结果，未执行构建、类型检查和 lint。

### Status

[OK] **Completed**

### Next Steps

- 任务已归档，未推送、未发版。
