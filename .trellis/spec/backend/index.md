# Backend Development Guidelines

## Status

当前仓库已有 Go Core 0 应用，入口位于 `backend/cmd/roomusic`，能力代码按 `backend/internal/` 分包
（B0，2026-09-30 完成，见[目录结构](./directory-structure.md)），使用
`net/http`、`database/sql + pgx/v5`、`embed.FS` 迁移、bcrypt 和 `log/slog`。
进程仍是单体；`domain/application/ports/adapters` 细分层只在出现第二个实现或需要隔离持久化时才建。

Core 0 is a modular monolith: one Go application, versioned REST, in-process scan
coordination, PostgreSQL as the only required business authority, and a read-only
music library.

## 后续阶段说明

Classical / Core 1 的能力路线与四类 ADR 位于
[ADR 索引](../../../docs/architecture/architecture-decisions.md#adr-索引)。M0 与路线修订仅更新文档，
不改变本层现有 API、表结构或权限。B0（行为保持拆包）、阶段 I（身份稳定、按组只读接口）、M2a/M2b（播放与派生）、P（播放历史）与 M3
（修正覆盖层与受治理操作，见[受治理操作合同](./governance-contracts.md)）已完成；M4 的第一项（默认版本与版本对比，见[默认版本合同](./default-version-contracts.md)）与第二项（问题处理，见[核对合同](./issue-review-contracts.md)）已实施；
M4 的第三项（认领，见[认领合同](./claim-contracts.md)）同月实施；播放区第一批（服务端播放区、渲染流、DSP 处理链，见[播放区协议](./playback-zone-contracts.md)）取代了浏览器本地播放与派生缓存；M4 的其余各项（扫描反馈、合并拆分）、通用审批、editor 角色和 Agent 的实施细节须经对应子任务与 ADR 项批准后再实施。Core 0 限制不是未来阶段的默认授权。

## Pre-Development Checklist

Before writing or reviewing backend code:

- [ ] Read the shared [guides index](../guides/index.md), then read
      [Product Goals](../guides/product-goals.md),
      [Modular Design](../guides/modular-design.md), and
      [Engineering Principles](../guides/engineering-principles.md).
- [ ] Read the layer guides below that govern the change. Read database,
      error, and logging rules whenever a backend workflow crosses those
      boundaries; read the Music Steward/operation guide for any Agent, tool,
      persistent operation, approval, or recovery work; read the quality guide
      for every implementation task.
- [ ] Identify the owning capability, its published contract, the input
      boundary, and the backend authority for the requested behavior.
- [ ] Confirm the change fits the Core 0 PostgreSQL-only, versioned REST,
      opaque-session, read-only-library scope before introducing an adapter or
      dependency.

## Layer Guides

| Guide | Contract |
| --- | --- |
| [目录结构](./directory-structure.md) | 每个包放什么、归谁管，文件与包的命名 |
| [依赖方向与分包增量](./dependency-rules.md) | 哪个包可以导入哪个包，新增包怎样登记，搜索、艺人、播放区与 DSP 拆包时的约定 |
| [数据库验证](./database-verification.md) | 隔离库、执行器与迁移回退往返验证 |
| [数据库规范](./database-guidelines.md) | 归属、查询、事务、修订号与幂等、连接与 JIT、反例 |
| [数据库规范：迁移](./database-migration-guidelines.md) | 写迁移前读：执行器合同、回退 SQL 规则，各次迁移的说明 |
| [Error Handling](./error-handling.md) | Classified application errors and stable REST responses |
| [后端多语言合同](./i18n-contracts.md) | 请求语言与账号语言、i18n.Text 与存库双语、各类说明和管家文字的语言规则 |
| [Logging Guidelines](./logging-guidelines.md) | Structured JSON events, correlation, and redaction |
| [Core 0 当前运行合同](./core0-runtime-contracts.md) | 总览：平台层 REST 通则、HTTP 缓存、迁移、环境、CI、完成日志，以及专题文件表（后续技术债在 [core0-tech-debt.md](./core0-tech-debt.md)） |
| [Core 0 首切片工具选型](./core-slice-tooling.md) | 最初选用的库与版本约束 |
| [部署环境合同](./deployment-environment-contracts.md) | 生产初始化、环境变量、镜像与内置数据库、目录挂载、备份、声音向量分析 |
| [部署合同：飞牛应用包](./deployment-fnos-contracts.md) | 飞牛原生应用包的打包、脚本、授权目录与升级 |
| [部署合同：CI 质量门禁](./ci-quality-gates.md) | CI 作业、分片与隔离，外部接口 mock 地址 |
| [身份与成员合同](./identity-contracts.md) | 密码规则、初始化与成员接口、用户停用事务、写入失败映射 |
| [来源与会话 Cookie 合同](./identity-origin-contracts.md) | 三模式配置、Host 规范化、守卫装配、Cookie Secure 与来源拒绝日志 |
| [音乐目录浏览合同](./library-folder-contracts.md) | 管理员逐级浏览允许范围内的子文件夹、登记标记、错误与截断 |
| [目录与扫描流程合同](./library-scan-contracts.md) | 范围、接口签名、目录幂等、路径过滤、排除子文件夹、保住登记；拆分文件目录 |
| [管理员音乐上传合同](./library-upload-contracts.md) | 登记目录选择、分块续传、同名跳过、原子发布、清理与范围扫描 |
| [扫描流程](./library-scan-pipeline.md) | 扫描完整性、暂存、身份、CUE 与封面，根保存后的收藏转移，并发解析（⑤），搜索投影挂接 |
| [扫描批末投影](./library-scan-projections.md) | 候选登记的变化怎样在批末刷新字段、艺人与搜索投影，按代次重建 |
| [增量扫描](./library-scan-incremental.md) | 增量扫描（④）：解析缓存、延迟封面、版本号与升版本、借用指纹、候选签名与跳过 |
| [归组与发行](./library-scan-grouping.md) | 发行候选、抓轨与封面，碟号与独占合成，文件名推断与同目录归组（③），MP3 时长，新格式指纹 |
| [标签与古典作品](./library-scan-tags.md) | 标签多值、署名与合辑（⑥⑦），古典作品与乐章（⑧） |
| [扫描校验矩阵与测试](./library-scan-checks.md) | 扫描合同第4–6节：校验与错误矩阵、案例、必需测试 |
| [目录与扫描流程验证与示例](./library-scan-verification.md) | 扫描合同第5–7节的补充案例、测试与错误示例，②③验证 |
| [扫描反馈合同](./scan-feedback-contracts.md) | M5：全根计数、逐根加权进度、报告、最近新增、反馈降级与治理锁顺序 |
| [扫描协调合同](./scan-coordination-contracts.md) | 扫描状态与记录、持久化取消、跨进程协调锁 |
| [写入文件标签合同](./tag-writeback-contracts.md) | 目录授权、可写值、原子替换、扫描识别与恢复、后台运行、管理接口和管家工具 |
| [真实库 Smoke 合同](./real-library-smoke-contracts.md) | 真实音乐只读验收与 V0 对照 |
| [搜索规范化与在线投影合同](./search-contracts.md) | M5 ④字符规范化、内置 OpenCC、后台回填、事务双写、两栏搜索和有界计数 |
| [艺人身份与浏览合同](./artist-contracts.md) | 名字键、署名、投影与回填、重复艺人规则、测试 |
| [艺人合同：接口与治理](./artist-rest-contracts.md) | 艺人列表、详情与曲目接口，图片与简介，合并拆分改名与撤销 |
| [目录批量摘要合同](./catalog-summary-contracts.md) | 历史/个人数据安全摘要、批量上限和缺失语义；资料库统计接口 `catalog/stats` |
| [Catalog REST 合同](./catalog-rest-contracts.md) | Release 列表/详情/evidence、按组接口、封面摘要、可见性和错误合同 |
| [专辑多流派合同](./genre-contracts.md) | 0032：多值标签、流派合集、读取数组、修正与历史撤销兼容、双向迁移 |
| [Catalog REST 验证与示例](./catalog-rest-verification.md) | Catalog REST 的正确/基准/错误案例、必需测试与断言点（含 M5 统计与个人数据批量读取、EXPLAIN 诊断）、错误与正确示例 |
| [播放格式表与来源安全打开合同](./playback-contracts.md) | 可渲染格式表（含 CUE）；旧直出接口与 `POST /me/plays` 已删除；派生退役与启动删除旧 `media-cache`；安全打开与停机中止 |
| [服务端渲染合同](./playback-render-contracts.md) | P-c、G-2、D-2、P-e、P-g、P-d：ffmpeg 配置与自检、安全来源、共享链、换轨与交叉淡化、抖动出口、Headroom 与信号监测、CUE 截取、派生退役 |
| [内嵌歌词合同](./lyrics-contracts.md) | M2b 歌词：标签提取与规范化、`tracks.lyrics` 与约束、歌词接口、LRC 解析规则、测试 |
| [DSD 入库与播放合同](./dsd-contracts.md) | DSF/DFF 准入与指纹、DST 解码与帧定位、安全布局传递、DSD 来源转换、CUE 共享状态、流式分析与信号参数 |
| [后台音频分析合同](./audio-analysis-contracts.md) | 0033、0171、0173：响度、声音向量与 505 个标签、标签重分析、共用工作者、自检、增益和合并进度 |
| [声音相似曲目合同](./sonic-similarity-contracts.md) | 代表版声音索引、标签查询、多种子相似、抽样配额、REST、Subsonic 与自动续播端口 |
| [每日推荐与 AI 歌单合同](./recommendation-contracts.md) | 0174、0175：播放区跳过、按实例时区生成与换批、只读系统歌单、设置接口、四个管家只读工具 |
| [参数均衡后端合同](./peq-contracts.md) | PEQ 文档、0047、成员预设与 OPRA HTTP、频响和渲染接入 |
| [卷积校正后端合同](./convolution-contracts.md) | 卷积设置、0048/0049、成员 IR 上传装载与缓存、事务删除及异步渲染接入 |
| [播放区数据与队列合同](./zones-data-contracts.md) | B1：0043 三表、纯队列语义、用户隔离读取与调用方事务写入 |
| [局域网 UPnP 渲染器合同](./upnp-device-contracts.md) | 0069：实例设置、发现、出站限制、设备能力、手动登记与账号分配 |
| [AirPlay 设备合同](./airplay-device-contracts.md) | 进程内 PTP 对时、NTP 回退、配对、编组与真实接收端演练 |
| [SlimProto 播放器合同](./slimproto-device-contracts.md) | 0078：Squeezelite 类播放器的发现、连接、FLAC 长流与接续、取流、音量、设置与格式接口、端口占用 |
| [播放区协议 v1](./playback-zone-contracts.md) | 客户端协议文档（原生客户端据此实现）：设备与播放区、命令、期望状态与回报、事件流、长流与 HLS、能力协商、错误码 |
| [播放区协议：信号路径与 Headroom](./playback-zone-signal-contracts.md) | 从播放区协议拆出的第 7 节：信号路径步骤、Headroom 与削波指示 |
| [播放区协议：托管的局域网输出与编组](./playback-zone-lan-contracts.md) | 托管局域网设备在播放区里的投影与接口；SlimProto 多台同步编组的 DTO、端点、不变式与错误 |
| [播放区服务端实现合同](./playback-zone-service-contracts.md) | B2/B3：Service 签名与渲染端口、锁与事务、hub、输出端租约、服务端计次、0172 自动续播、0174 跳过记录钩子 |
| [播放历史合同](./listening-contracts.md) | 阶段 P 与 0174：`play_history`、`play_skips`、计次规则、读取接口与推荐统计 |
| [听歌同步合同](./scrobbling-contracts.md) | 迁移 0144：成员连接 Last.fm 与 ListenBrainz、入队触发器、发送循环与结果处理、正在播放、应用密钥的取用顺序、接口与错误码、出站与限速 |
| [本人收藏与歌单合同](./personal-contracts.md) | 收藏、歌单的间隔键与修订号、幂等收据、撤销、队列限量、M3U 导入导出 |
| [评分合同](./rating-contracts.md) | 本人评分的数据、接口、锁、跟随整理，“我的评分”列表与队列 |
| [受治理操作合同](./governance-contracts.md) | 共同写入流程 `operations.Run`、数据模型、修正与人工归组接口、有效值投影、错误码与测试 |
| [受治理操作合同：撤销与操作记录](./governance-operation-records.md) | 新增操作类型、改撤销规则或操作记录页前读：记录接口、分组与批次撤销、撤销规则 |
| [整张发行并入](./release-merge-contracts.md) | 把扫描拆开的两个发行合为多碟：碟序、扫描归属、预览与事务、撤销 |
| [默认版本与版本对比合同](./default-version-contracts.md) | M4 第一项：迁移 0018、组的默认版本与版本号、生效与失效规则、设定接口与执行器、撤销与展示、版本对比接口、测试 |
| [待处理列表合同](./inbox-contracts.md) | 管理员汇总、对象计数、排序分页与处理者 |
| [元数据问题与核对合同](./issue-review-contracts.md) | M4 第二项：迁移 0019、“需要关注”的三类拆分、依据与依据令牌、核对接口与执行器、撤销与展示、问题列表与版本的问题、测试 |
| [自动整理合同](./curation-contracts.md) | 入口：扫描交来的输入，插件识别与插件媒体，出错、限流与队列 |
| [自动整理：识别](./curation-identification-contracts.md) | 改匹配、选版或规则版本前读：查找准入与顺序、结构判定、结论与重查 |
| [自动整理：识别结论与读取](./curation-match-results-contracts.md) | 识别结论怎么存、怎么给前端，采用 MusicBrainz 写法，放宽规则匹配与版本保护 |
| [自动整理：写入与自动层](./curation-write-contracts.md) | `curation.Writer`、自动字段层、对应与封面歌词、撤销与不再提出、合并并入、外部资料文件 |
| [自动整理：模型的工作](./curation-model-contracts.md) | 模型调用规则、额度与批次、名字差异核对、只读试填 |
| [自动整理：模型修正层](./curation-correction-contracts.md) | 改修正提示词、字段或核对规则前读：修正任务、出处核对、待核实写入、撤销 |
| [本地专辑归组](./correction-group-contracts.md) | 程序核对同一专辑的多个发行并归到一组：盘点入口、核对条件、写入与历史 |
| [自动整理：艺人资料与介绍](./curation-artist-contracts.md) | 艺人联网队列、资料投影、外部来源先后、专辑与艺人介绍 |
| [自动整理：存储、管理接口与测试](./curation-admin-contracts.md) | 表与源闸门、管理员接口、状态与错误码、测试锚点 |
| [全库重做合同](./curation-redo-contracts.md) | 全部重新修正、全部重新查询、全部重新判断（`kept`、方式一、方式二影子重判）、强制撤销 `RevertForced`、全库重扫阶段机、预览与进度字段、`409 redo_running`、迁移 0132 |
| [外部源合同](./sources-contracts.md) | 声明与能力接口、对话与后台两种身份、限速、缓存、重试、发给外部的数据 |
| [外部源合同：各适配器](./sources-adapters-contracts.md) | MusicBrainz、Cover Art Archive、LRCLIB、AcoustID、艺人资料与专辑介绍来源 |
| [全局出站代理合同](./outbound-proxy-contracts.md) | 实例的 HTTP 与 SOCKS5 代理：适用范围、设置接口、请求与连接 |
| [数据源插件](plugin-contracts.md) | 插件运行时、出网、安装与完整性 |
| [认领合同](./claim-contracts.md) | M4 第三项：迁移 0020、待认领的判定与推荐、预览与令牌、认领的执行器与撤销、读取接口、测试 |
| [备份管理合同](./backup-management-contracts.md) | 删除与批量删除备份、保留规则（天数 / 份数上限、备份目录里的规则文件、未确认不删的保存语义）、测试 |
| [问题反馈诊断合同](./diagnostics-contracts.md) | 管理员导出系统状态、磁盘与脱敏日志；浏览器诊断事件的上传、入库与额度；在线页面与现场检查；管家只读诊断 |
| [Subsonic 兼容接口合同](./subsonic-contracts.md) | 包与数据、鉴权与密码副本、网页端设置、错误矩阵、日志脱敏、测试 |
| [Subsonic 合同：各接口](./subsonic-endpoints-contracts.md) | `/rest/` 外壳，浏览、搜索、评分、封面、点唱机、收藏歌单、播放流与播放队列 |
| [匿名统计合同](./insights-contracts.md) | 心跳的调度、载荷与分档、管理员接口、公开的“关于”、统计端的校验、限速与存储 |
| [新版本检查合同](./update-check-contracts.md) | 最新正式版的检查周期、GitHub 出站、部署与管理员开关、状态样本 |
| [Music Steward And Operation Guidelines](./agent-and-operation-guidelines.md) | Agent modes, Review Subagent, tools, Change Sets, and recovery |
| [管家运行时合同](./steward-runtime-contracts.md) | 入口：范围与状态、包与依赖、运行循环、错误码、日志事件 |
| [管家：运行生命周期、记忆与数据表](./steward-lifecycle-contracts.md) | 运行所有权、取消与关闭、记忆与历史摘要、迁移 |
| [管家：工具](./steward-tool-contracts.md) | 新增或修改管家工具前读：工具合同、工具清单、通用接口工具、内置技能 |
| [管家：共享写入与确认](./steward-confirmation-contracts.md) | 修改方案、逐项确认、模式与执行 |
| [管家：接口与事件](./steward-http-contracts.md) | 设置、探测、会话、发消息、接回与未读，SSE 事件 |
| [管家：模型协议与出站](./steward-model-protocol-contracts.md) | 各模型协议、错误分类、提示缓存、端点探测、出站地址规则与密钥 |
| [管家：MCP 入口与访问令牌](./steward-mcp-contracts.md) | `/api/v1/mcp`、令牌的范围与管理接口 |
| [管家：测试与验证](./steward-runtime-verification.md) | 运行时的必需测试与放在哪里 |
| [管家问题报告合同](./steward-report-contracts.md) | 迁移 0164：报告与工具、调度与续聊、管理接口 |
| [管家配置与诊断合同](./steward-config-contracts.md) | C9：24 个工具、身份与确认、日志环脱敏、磁盘/系统状态、配置事件和测试交接 |
| [管家看图合同](./steward-image-contracts.md) | 图片工具输出与缩略图、附件的单次使用、协议编码和看图探测 |
| [管家联网合同](./steward-web-contracts.md) | 搜索设置、网页抓取、外部资料工具、Responses 与原生搜索、错误矩阵 |
| [管家联网合同：验证](./steward-web-verification.md) | 必需测试、模型协议文档核对记录 |
| [管家音乐资料查询](./steward-music-recovery.md) | 对话里查音乐资料时怎样先用已有缓存、怎样补查 |
| [管家独立审查合同](./steward-review-contracts.md) | C7：steward 模式、迁移 0055、提示词与证据全文、策略版本 12、强制工具调用、摘要绑定、重审和来源 |
| [管家审查校验与测试](./steward-review-validation.md) | 错误矩阵、正确与错误案例、必需测试断言 |
| [Quality Guidelines](./quality-guidelines.md) | Focused code, forbidden coupling, tests, and gates |

## Quality Check

Before declaring backend work complete:

- [ ] 按[后端质量规范](./quality-guidelines.md)运行改动影响到的现有门禁；Go module
      和测试套件已经存在。仅文档修改检查文档，不把未运行或因数据库缺失而跳过当作通过。
- [ ] Verify the behavior is owned by one capability, ports remain narrow, and
      no private table, adapter, or helper became a cross-module API.
- [ ] Verify request decoding, authorization, path safety, transaction,
      revision/idempotency, classified error, correlation, and redaction
      responsibilities remain at their correct boundaries.
- [ ] Test the representative success path and the relevant dangerous failure
      path, including cancellation or incomplete scans when applicable.
- [ ] Update this spec or a linked guideline when a Core 0 contract or selected
      implementation tool changes.
- [ ] 每个 `.trellis/spec` 文件不超过 32,768 字节：超出部分不会给到子代理。CI 用 `scripts/check-specs.py` 检查大小与文档里的相对链接。
      写到 30,000 字节左右就按主题拆成新文件，在原文件开头列出来，并更新上面的层级表；拆分只搬移内容、不改写，并核对没有丢失或重复。

## Core 0 Boundaries

- Transport decodes requests and maps responses. It does not own business policy
  or issue SQL.
- Application services authorize and coordinate use cases. Domain code contains
  deterministic invariants. Consumer-owned ports describe needed effects.
- PostgreSQL and filesystem packages implement ports. They never call back into
  HTTP or invent domain behavior.
- Identity, library/scanner, catalog, search, and operations capabilities may
  consume another capability's published contract only. Private tables,
  packages, and helpers are not integration APIs.
- Setup is closed after the first administrator. Authentication uses random
  opaque tokens in HttpOnly cookies; PostgreSQL stores only token hashes and
  revocation state.
- Every protected backend endpoint performs authorization. Frontend route guards
  are not an authority boundary.
- 曲库目录须为真实绝对路径；系统目录及与程序自用目录重叠的路径不得登记。 Core 0 does not follow directory symlinks by default
  and never modifies source music.
- Only a complete successful scan can mark absent sources `missing`.
- User-initiated persistent management changes use Change Set and Operation
  Journal boundaries with revision and idempotency protection.
- Redis, Meilisearch, GraphQL, Agent runtime, runtime plugins, playback, and file
  mutation are future work and cannot become hidden Core 0 dependencies.

## Planned Request Shape

A protected write follows this flow:

```text
REST handler
  -> session + CSRF/origin + role middleware
  -> typed application command
  -> domain rules and narrow ports
  -> PostgreSQL transaction / constrained filesystem adapter
  -> typed result
  -> REST presenter
```

An anti-pattern is a handler that trusts a UI-supplied role, canonicalizes a path
itself, runs a repository update, and returns the database row directly.

## Source Evidence

- Core 0 requirements（本机归档 `.trellis/tasks/archive/2026-09/08-31-roomusic-core-0-rebuild/prd.md`）
- [Current environment README](../../../README.md)
- [Current Compose services](../../../compose.dev.yaml)

The development Compose file provides PostgreSQL only; the Core 0 PRD keeps
Redis and Meilisearch out of the required loop.
