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
| [Directory Structure](./directory-structure.md) | Capability ownership, package layout, and dependency direction |
| [数据库验证](./database-verification.md) | 隔离库、执行器与迁移回退往返验证 |
| [Database Guidelines](./database-guidelines.md) | PostgreSQL ownership, transactions, migrations, revisions, and idempotency |
| [Error Handling](./error-handling.md) | Classified application errors and stable REST responses |
| [后端多语言合同](./i18n-contracts.md) | 请求语言与账号语言、i18n.Text 与存库双语、各类说明和管家文字的语言规则 |
| [Logging Guidelines](./logging-guidelines.md) | Structured JSON events, correlation, and redaction |
| [Core 0 当前运行合同](./core0-runtime-contracts.md) | 总览：平台层 REST 通则、HTTP 缓存、迁移、环境、CI、完成日志，以及专题文件表（后续技术债在 [core0-tech-debt.md](./core0-tech-debt.md)） |
| [部署环境与 CI 合同](./deployment-environment-contracts.md) | 生产初始化、凭据文件、目录挂载、备份与 CI 作业 |
| [身份与成员合同](./identity-contracts.md) | 密码规则、初始化与成员接口、用户停用事务、写入失败映射 |
| [来源与会话 Cookie 合同](./identity-origin-contracts.md) | 三模式配置、Host 规范化、守卫装配、Cookie Secure 与来源拒绝日志 |
| [音乐目录浏览合同](./library-folder-contracts.md) | 管理员逐级浏览允许范围内的子文件夹、登记标记、错误与截断 |
| [目录与扫描流程合同](./library-scan-contracts.md) | 范围、接口签名、目录幂等、路径过滤、排除子文件夹、保住登记；拆分文件目录 |
| [管理员音乐上传合同](./library-upload-contracts.md) | 登记目录选择、分块续传、同名跳过、原子发布、清理与范围扫描 |
| [扫描流程](./library-scan-pipeline.md) | 扫描完整性、暂存、身份、CUE 与封面，根保存后的收藏转移，并发解析（⑤），搜索投影挂接 |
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
| [艺人身份与浏览合同](./artist-contracts.md) | M5 ⑤：名字键、署名与治理、整理期、引用、队列及收藏端口 |
| [目录批量摘要合同](./catalog-summary-contracts.md) | 历史/个人数据安全摘要、批量上限和缺失语义；资料库统计接口 `catalog/stats` |
| [Catalog REST 合同](./catalog-rest-contracts.md) | Release 列表/详情/evidence、按组接口、封面摘要、可见性和错误合同 |
| [专辑多流派合同](./genre-contracts.md) | 0032：多值标签、流派合集、读取数组、修正与历史撤销兼容、双向迁移 |
| [Catalog REST 验证与示例](./catalog-rest-verification.md) | Catalog REST 的正确/基准/错误案例、必需测试与断言点（含 M5 统计与个人数据批量读取、EXPLAIN 诊断）、错误与正确示例 |
| [播放格式表与旧直出接口合同](./playback-contracts.md) | 可渲染格式表（含 CUE）；旧直出接口与 `POST /me/plays` 只保留到下一版；派生退役与启动删除旧 `media-cache`；安全打开与停机中止 |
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
| [本人收藏与歌单合同](./personal-contracts.md) | M5 P 线：typed 收藏、歌单间隔键/revision、稳定收据、适应撤销、队列限量与精确统计 |
| [受治理操作合同](./governance-contracts.md) | 阶段 M3：操作记录与共同写入流程 `operations.Run`、发行字段修正与有效值视图、人工归组、撤销、操作记录接口、错误码、测试与真实服务用例 |
| [默认版本与版本对比合同](./default-version-contracts.md) | M4 第一项：迁移 0018、组的默认版本与版本号、生效与失效规则、设定接口与执行器、撤销与展示、版本对比接口、测试 |
| [待处理列表合同](./inbox-contracts.md) | 管理员汇总、对象计数、排序分页与处理者 |
| [元数据问题与核对合同](./issue-review-contracts.md) | M4 第二项：迁移 0019、“需要关注”的三类拆分、依据与依据令牌、核对接口与执行器、撤销与展示、问题列表与版本的问题、测试 |
| [自动整理合同](./curation-contracts.md) | M7 子任务 A：迁移 0058、自动层与三层有效值、`curation.Writer.Apply`、来源与批次、按写入者判断的撤销、按批与按来源撤销、不再提出、总开关、管理员接口与错误码；子任务 B1：各源开关、闸门、外部对应的存储；子任务 B2：外部封面与外部歌词的存放、本地优先的读取、写入与撤销、存储键的锁；子任务 C：程序层后台匹配与补全、外部对应与强证据归组的受治理写入、工作状态与待定项、暂停与进度 |
| [全库重做合同](./curation-redo-contracts.md) | 全部重新修正、全部重新查询、全部重新判断（`kept`、方式一、方式二影子重判）、强制撤销 `RevertForced`、全库重扫阶段机、预览与进度字段、`409 redo_running`、迁移 0132 |
| [外部源合同](./sources-contracts.md) | M7 子任务 B1：平台层出站客户端、声明与能力接口、对话与后台两种调用身份、限速、缓存、重试、MusicBrainz 适配器、发给外部的数据；子任务 B2：封面与歌词能力、重定向与取字节、Cover Art Archive 与 LRCLIB 适配器 |
| [数据源插件](plugin-contracts.md) | 插件运行时、出网、安装与完整性 |
| [认领合同](./claim-contracts.md) | M4 第三项：迁移 0020、待认领的判定与推荐、预览与令牌、认领的执行器与撤销、读取接口、测试 |
| [备份管理合同](./backup-management-contracts.md) | 删除与批量删除备份、保留规则（天数 / 份数上限、备份目录里的规则文件、未确认不删的保存语义）、测试 |
| [问题反馈诊断合同](./diagnostics-contracts.md) | 管理员导出系统状态、磁盘与脱敏日志；浏览器诊断事件的上传、入库与额度；在线页面与现场检查；管家只读诊断 |
| [Subsonic 兼容接口合同](./subsonic-contracts.md) | 迁移 0081：`/rest/` 外壳与错误码、`p`/`enc:`/`t+s` 鉴权与共用限流、加密的登录密码副本与写入时机、实例开关、网页端设置接口、浏览与搜索、本人评分输出、封面缩放与缓存、日志脱敏、测试 |
| [匿名统计合同](./insights-contracts.md) | 心跳的调度、载荷与分档、管理员接口、公开的“关于”、统计端的校验、限速与存储 |
| [新版本检查合同](./update-check-contracts.md) | 最新正式版的检查周期、GitHub 出站、部署与管理员开关、状态样本 |
| [Music Steward And Operation Guidelines](./agent-and-operation-guidelines.md) | Agent modes, Review Subagent, tools, Change Sets, and recovery |
| [管家运行时合同](./steward-runtime-contracts.md) | M6 C2：迁移 0051、工具合同与 16 个只读工具、设置与探测、会话接口与 SSE 事件、循环上限、三种模型协议、出站与密钥的落地数值、错误码、日志、测试 |
| [管家配置与诊断合同](./steward-config-contracts.md) | C9：24 个工具、身份与确认、日志环脱敏、磁盘/系统状态、配置事件和测试交接 |
| [管家看图合同](./steward-image-contracts.md) | 图片工具输出与缩略图、附件的单次使用、协议编码和看图探测 |
| [管家联网合同](./steward-web-contracts.md) | C8：迁移 0056、搜索设置、Available、外部资料工具、Responses 与原生搜索、原始块重放、search/citations、探测及测试交接 |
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
- [ ] 每个 `.trellis/spec` 文件不超过 24,000 字节（Trellis 给子代理注入上下文时，单个文件超过 32,768 字节的部分会被截断）。
      接近 24 KB 时，先按主题拆成新文件并更新上面的层级表，再继续增补；拆分只搬移内容、不改写，并核对没有丢失或重复。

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
