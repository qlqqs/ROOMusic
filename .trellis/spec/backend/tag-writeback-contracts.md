# 写入文件标签合同

[ADR 0016](../../../docs/architecture/adr/0016-manual-tag-writeback.md) 只允许管理员手动发起专用的写入与恢复。扫描、自动整理、模型修正和管家通用接口不得改音乐文件。操作只涉及标签、前封面与内嵌歌词，不得改变音频内容、改名、移动或删除音乐文件。

## 1. 目录授权

- [迁移 0187](../../../backend/migrations/0187_tag_writeback.sql) 把 `library_roots.tag_writeback_enabled` 设为非空、默认 `false`。既有目录、新增目录和 `/music` 一律默认关闭。改路径必须撤销授权。
- `GET /api/v1/library-roots` 必须分别返回授权 `tag_writeback_enabled` 和当前可写性 `writable`。仅对 `active` 目录试写，须能独占创建、关闭并删除探测文件。可写不得视为已授权。
- 只有管理员同源 `PUT /api/v1/library-roots/{id}/tag-writeback` 能改开关。请求必须只有一个布尔字段 `enabled`，成功返回 `200 {"enabled":true}` 或对应的关闭值。非法目录编号返回 `400 invalid_id`，请求体错误返回 `400 invalid_input`，不存在返回 `404 not_found`，非活动目录返回 `409 root_disabled`。开启前必须重新试写，失败返回 `409 root_unwritable`。关闭无需试写。管家不得开关授权。
- 单张预览、每批写入和恢复必须检查目录状态、授权与实际可写性。发布前须再次锁定并核对目录及路径，授权撤销或改址后不得替换原文件。

## 2. 可写值与预览

单张预览、范围汇总和执行必须共用 [catalog 的字段选择规则](../../../backend/internal/catalog/writeback.go)。只取当前显示且有效的 `manual`、`model`、`external` 层，排除与扫描层相同的值。不得把只来自扫描、文件名或程序推导的值补进文件。必须保留待核实的模型值、待核实插件封面或歌词及兜底封面所对应的原标签。流派逐项取可信值。

| 来源 | 可写的 TagLib 属性与约束 |
| --- | --- |
| 发行 | `ALBUM`、`ALBUMARTIST`、`DATE`、`ORIGINALDATE`、`GENRE`、`LABEL`、`CATALOGNUMBER`、`BARCODE`、`RELEASETYPE`、`MEDIA`、`RELEASECOUNTRY`。显示 `release_date` 时不得再用 `year` 写 `DATE` |
| 曲目 | `TITLE`、`ARTIST`、`ARTISTS`、`TRACKNUMBER`、`DISCNUMBER`、`ISRC`、`WORK`、`LYRICS`。只有可写的 `artist` 才能按署名路由生成有序的 `ARTISTS`。作品取标题 |
| 角色署名 | `role_credits` 本身必须可写。按角色写 `COMPOSER`、`LYRICIST`、`ARRANGER`、`CONDUCTOR`、`PERFORMER`、`PRODUCER`、`REMIXER`、`ENGINEER`、`MIXER` |
| 封面 | `ARTWORK` 只处理前封面，按内容摘要比较。曲目和发行同键时以曲目为准 |

- 未入选的键不得写。入选的显式空值表示清除，预览用空数组表示删除。`artist` 为 `null` 时同时清除 `ARTIST` 和 `ARTISTS`，空角色列表清除支持的角色键。
- 同目录有同名 `.lrc` 时不得写内嵌歌词，也不得修改外挂文件。同名按扫描的外置歌词规则判断（`parser.ExternalLyricsIndex`：精确名优先，否则主名经 NFC 后不区分大小写、扩展名不区分大小写的唯一项），只看文件名，例如 `Song.flac` 旁有 `song.lrc` 也算。预览的 `kept` 用 `sidecar_lyrics` 或 `unverified` 标明保留原因。
- 发行内有 CUE 虚拟轨或 CUE 父路径，必须整张跳过，连同发行的普通文件也不写。文件数按发行、根、物理相对路径去重，虚拟轨用父路径。
- 范围汇总只能查数据库，`fields` 统计预计涉及各键的文件数。单张预览和执行必须重新读文件，只写实际不同的键。相同则计入 `unchanged_files`，不得替换。例如数据库预计要写歌词，现场发现同名 `.lrc` 时须保留原歌词。

## 3. 文件准备与发布

1. 只允许从已登记根逐段打开目录和普通文件，不得跟随符号链接。核对源大小和修改时间。音频基准必须用扫描内容指纹，缺失时先从原文件计算。
2. 首次写入前必须按 `(root_id, relative_path)` 在 `tag_writeback_files` 登记 `writing`，保存原标签（含歌词）、原前封面、原扫描观察、内容指纹与待发布信息。原图和 WAV 元数据块按 SHA-256 存入数据目录的 `tag-writeback-covers/`。再次写入必须核对已有登记和已写键，保留首次原值，累积已写键与运行编号。
3. 必须在原目录独占创建临时副本。复制、写标签、回读改动键、解析副本和计算指纹必须在扫描协调锁和发布事务之外完成。不得对副本或原文件 chown、chmod（非 root 部署会 EPERM，飞牛 trimacl 上 chmod 会断开 ACL 继承）。校验副本音频指纹非空且与基准一致。准备失败不得改动原文件。原文件 `st_nlink > 1` 时跳过，原因 `hard_linked`，发布前再次核对。
4. 必须先对副本及其目录执行 `fsync`，持久化副本设备号、inode、大小、纳秒修改时间、写后观察与改动键。发布短事务内再次检查互斥、授权、登记与曲目快照，复核原文件身份和副本身份及快照，才可逐文件原地写回：副本以 `RENAME_NOREPLACE` 改名为同 uuid 的写回标记 `.roomusic-tagcopy-<uuid>` 并同步目录，再以读写方式打开同一 inode 的原文件，按块只写不同内容、截断到副本大小并 `fsync`，以写回后原文件的实际大小和纳秒修改时间改基，最后删除标记并同步目录。原文件 inode、属主、权限、ACL、扩展属性和建立时间不变。写回中途失败时保留标记和 `writing` 登记，不得放弃登记，由现场对账补完。
5. 成功写回的文件必须在发布事务内按集合改基，连同运行游标和统计提交。单文件失败须记录跳过原因，其他文件可继续。文件写回与数据库提交不具备跨介质原子性，事务回滚后必须按登记核对现场。

### ID3 与尾标签

- MPEG、WAV、AIFF、DSF 必须按原容器里的 ID3v2 头选版本。原 v2.4 保持 v2.4，原 v2.3、v2.2 或无 ID3v2 写 v2.3。目标为 v2.3 时，预览与写入必须先用 `; `（分号加空格）合并多值。v2.4 保留多值。
- MP3 写入和恢复须同步原有 ID3v1，写入和恢复文字时也须同步原有 APE，均不得新增原本没有的尾标签。WAV 写入可同时更新 ID3 与 `LIST/INFO`。版本判定和保存约束见 [TagLib 来源与重编](../../../backend/third_party/taglib/SOURCE.md)。

## 4. 改基与扫描识别

改基只调整文件物理快照。`tracks` 与命中旧快照的 `library_parse_cache` 必须更新大小、修改时间，缓存继续保留原观察。`track_analyses`、`track_embeddings`、`track_acoustic_fingerprints` 仅在旧大小、时间、内容指纹和 CUE 起止帧均与曲目一致时同步改基。不得让过期结果重新生效。仅改基语句可在事务内开启 `roomusic.tag_writeback_rebase`，随后必须关闭，避免触发 `tracks`、`track_analyses`、`track_embeddings` 的 `catalog_read_update`。

- `tag_writeback_baselines` 必须保留首次原始大小与时间，后续只更新物理端及恢复差异。物理快照匹配时，目录清单、候选签名、整理证据和识别摘要须沿用原始快照，自身写入不触发静默等待。不得仅因写标签使修正失效、重跑模型、重新识别或重算分析。
- 根查询合并检查是否有基线。无基线不得另发查询或分配目录缓存。有基线只按当前目录取直属文件，普通缓存最多 16 个目录、合计 4,096 条，超大平铺目录单独保留最近一个。重新解析时按目录内路径每页最多 64 个加载观察，不得逐曲查询或预取全根观察。
- 扫描、写入前补读原件和写后解析副本必须共用原件路径的构造规则。判型及标题、专辑推断使用带根目录的原件路径，不得使用临时副本名或裸相对路径。根下直放且无 ALBUM 的文件只写标题后，清空解析缓存再完整重扫，登记仍为 `done`，扫描标题仍是原值。
- 未命中解析缓存时，在写缓存、叠加外挂歌词及生成扫描事实前，必须比对原观察和写后观察中有差异的字段。物理快照变化时还须核对全部已写键，含前封面摘要。全部匹配才把差异字段换回原观察，其他字段保留本次解析值，原图按需读取。完整重扫也须识别。
- 核对不符必须按实际文件处理，将登记标为 `superseded` 并删除基线，不得再写入或恢复该登记。成功扫描对账时，仅清理覆盖范围内已无 `present` 曲目的基线并使对应 `done` 登记失效。失败、取消或未覆盖的目录不得据此判缺失。

## 5. 恢复与中断处理

- 恢复必须沿用同一授权、核对、准备和发布流程，只恢复 `done` 登记。按运行恢复还须核对文件确实属于指定写入运行。多次写入后，恢复目标始终是首次写入前的值。新增键须删除，改过的键和前封面须复原。不得覆盖已与登记不符的键。
- WAV 必须恢复原始 ID3 和 `LIST/INFO` 块，可还原原 v2.2。MP3、AIFF 和 DSF 由 TagLib 重写时原 v2.2 恢复为 v2.3。恢复不保证整文件字节或时间戳相同。
- 成功恢复后必须删除文件登记，仅清理不再被引用的原图和元数据块。保留物理基线及必要的 `restored_fields`，仅物理快照一致时还原扫描字段，外改后移除基线。
- 数据库恢复完成后，转储中 `state='running'` 的标签运行必须改为 `canceled`，原因 `backup_restored`，不得自动续跑；普通进程重启仍按检查点续跑。启动及推进批次前须清理遗留 `writing`。只删除登记的临时文件。目标匹配待发布副本身份和快照时补做改基，并记录已完成字段，续跑不得重复计为已一致；核对分为新快照、旧快照和第三种现场，第三种现场标记 `superseded` 后跳过。现场按文件区分：仅有副本 `.roomusic-tagwrite-<uuid>` 表示写回未开始，删除副本后按上述核对；有写回标记且身份匹配、原文件仍为普通文件时重做写回并改基（这里不要求单链接：中断后新增的硬链接指向的也是可能只写了一部分的原件，必须补完），原文件不在时标记 `superseded` 并删标记；两者都不在而原文件大小等于副本大小、元数据摘要等于登记值时按已发布改基。
- 最后一次写回后按目录去重同步并成功后才提交改基、登记和检查点；同步或提交失败时保留 `writing`，由持协调锁的现场对账处理，补偿结果计入运行统计。扫描获得协调锁后须排除尚未对账的已写回文件。
- FLAC、APE 在准备阶段必须流式比较原件和副本的实际音频负载；`ContentFingerprint` 仍按扫描算法使用。MP3 原快照独立保存已有 APE 和 ID3v1 原始字节，写入只更新命中的键，恢复分别还原尾标签。

## 6. 后台运行

`kind` 只接受 `write` 或 `restore`。界面来源固定为 `ui`，管家来源为 `steward`。`scope.type` 决定其余字段，不得混用。编号必须为 UUID，`name` 由服务端生成。

| 类型 | 范围 |
| --- | --- |
| `release` | `release_id` 指定一个发行 |
| `releases` | `release_ids` 输入 1 至 200 个发行，统一小写后按首次出现顺序去重 |
| `library` | 全库发行 |
| `root` | `root_id` 指定目录，必须同时限制发行选择、汇总和实际处理的文件 |
| `filter` | `q` 去首尾空白后最多 200 字节，`attention` 可省略或为 `required`。复用专辑列表的搜索和关注条件，取所有匹配组内的可见发行，不受当前页限制 |
| `run` | 仅用于恢复，`run_id` 必须指向写入运行。按仍有关联登记的发行选取，再逐文件核对运行归属 |

- 启动必须按 `(requested_by, request_key)` 幂等，重试返回原运行。`tag_writeback_runs` 通过部分唯一索引限制同时最多一个 `running`，单张、批量、写入和恢复共用。启动写入须至少存在一个活动且已授权的根，实际命中的文件仍分别检查。
- 启动时必须解析并持久化有序的 `release_ids` 与预计文件总数。续跑不得重新按条件筛选发行。游标定位发行及其内部文件位置。每批最多 20 个文件、512 MiB，单个超限文件独占一批。
- 每批由写入专用的会话锁串行推进。准备前短暂检查扫描、全库重做和备份，发布事务必须重新检查并互斥。遇忙保留 `running`，`waiting` 为 `scan_running`、`redo_running`、`backup_running` 或 `source_changed`，不得推进游标。等待时约 5 秒重试，可提前唤醒，连续批次间隔 25 毫秒。
- 检查点必须同时保存下个游标、处理数、实际改动数、已一致数、各键改动数及各原因跳过数，清除等待原因。正常结束为 `succeeded`，批次失败为 `failed` 且 `reason=batch_failed`。进程停机后未结束的运行必须从持久化检查点续跑。
- 取消空闲运行可直接返回 `canceled`。批中取消先持久化请求，可返回 `running`，本批提交或下批开始前结束。已替换文件保留，未处理文件不动。重复取消返回已有终态。
- `restorable` 仅对仍有可恢复文件的写入运行为真。文件登记变动须同步更新关联运行的 `restorable_files`。进度查询不得读取固定发行数组或重新统计全批文件。

## 7. 管理接口与样本

下表省略前缀 `/api/v1/admin/tag-writeback` 和[样本组](../../../backend/internal/app/testdata/api-samples/tag-writeback/)的 `.json` 后缀。所有接口必须校验管理员身份。POST 和带 `Origin` 的 GET 必须同源。汇总和启动的请求体上限为 64 KiB，禁止未知字段或尾随 JSON。

| 接口 | 成功响应 | 样本 |
| --- | --- | --- |
| `GET /releases/{id}/state` | 200，仅返回 `written`、`restorable_files`。只查 `done` 登记，不读音乐文件，无登记返回 `false` 和 `0` | `release-state`、`release-state-written` |
| `GET /releases/{id}` | 200，`status`、`written`、`restorable_files`、`summary`、`files`。逐文件列出 `changes`、`album_changes`、`track_changes`、`kept` 及可选 `reason` | `preview-changes`、`preview-cue`、`preview-denied`、`preview-kept`、`preview-unchanged`、`preview-written` |
| `POST /summary`，传 `{scope}` | 200，写入预估 `releases`、`files`、`changed_files`、`unchanged_files`、`fields`、`skipped` | `summary`、`summary-root`、`summary-filter`、`invalid-scope` |
| `POST /runs`，传 `{kind, scope, request_key}` | 202 `{run}`，写入与恢复共用 | `start`、`restore`、`already-running`、`no-authorized-root` |
| `GET /runs/{id}` | 200 `{run}`，等待与失败均为运行状态 | `waiting`、`failed`、`not-found` |
| `GET /runs/latest` | 200 `{current, last_batch}`，当前运行及最近启动的已结束 `library`、`root`、`filter` 或其 `scope.type='run'` 的整批恢复运行，空位为 `null` | `latest-empty`、`latest-running`、`latest-batch` |
| `POST /runs/{id}/cancel` | 200 `{run}` | `cancel` |

| HTTP | 错误码与条件 |
| --- | --- |
| 400 | `invalid_json` 请求体解码失败，`invalid_scope` 范围或预览发行编号无效，`invalid_input` 运行类型、请求键或运行编号无效 |
| 401 / 403 | `unauthorized` 未登录，`forbidden` 非管理员，`origin_forbidden` 同源校验失败 |
| 404 | `not_found` 指定范围或运行不存在 |
| 409 | `tag_writeback_running` 已有运行，`no_authorized_root` 发起写入时没有已授权的活动根 |
| 503 | `database_unavailable` 服务暂时不可用 |

预览无变化或跳过仍返回 200。`status` 为 `changes`、`unchanged`、`skipped`，或整张均因同一原因跳过时的原因码。文件级原因必须与 HTTP 错误分开统计，包括 `cue_release`、`root_not_authorized`、`root_unwritable`、`file_missing`、`hard_linked`、`source_changed`、`unsupported_format`、`artwork_unavailable`、`write_pending`、`write_failed`、`superseded`、`not_written`。

## 8. 管家边界

三个工具均仅限管理员，只接受明确的 `release_ids`。`tag_writeback_preview` 为 `read`，一次 1 至 20 个发行，只返回逐发行摘要、状态和可恢复信息。`tag_writeback_write` 与 `tag_writeback_restore` 为 `shared`，一次 1 至 200 个发行，一次调用只启动一个 `scope.type=releases` 的运行。不得传目录、全库、筛选条件或运行编号。

两个写工具必须标为不可通用撤销，助手模式须确认，管家模式转人工。不得登记到 `operations` 或经全库重做撤销。目录授权与所有标签管理路由必须排除在管家通用 API 之外。详见[管家运行时合同](./steward-runtime-contracts.md)。

## 9. 性能与验证

R13/A13 要求在平铺和分层混合的 6,500 个发行、98,500 首曲目合成库上，整库汇总不超过 2 秒。专辑详情判断是否写过须用存在性查询，不得引入可感知延迟。扫描持久化基准 `ROOMUSIC_SCAN_WRITE_BENCH=1` 必须改前改后交替各跑 3 轮，按中位耗时换算的吞吐退化不得超过 3%。

2026-12-12 合成库实测记录如下。各项计时范围不同。

| 入口 | 实测 |
| --- | --- |
| 管理路由 `POST /summary`，各 3 次 | 整库 602–686 毫秒，`legacy` 搜索 `q=Album` 全命中 667–682 毫秒 |
| `HasWritten`，无登记 | 100 次共 60.30 毫秒，只计数据库查询，未测页面耗时 |
| 有 98,500 条登记的根，局部扫描 16 首 | 解析 1 首、命中缓存 15 首，基线和观察各取 16 行，连同外改及缺失清理共 4 条独立 SQL，合计 3.459 毫秒 |
| `TestPostgreSQLScanWriteBench`，3,000 个发行、45,000 首曲目 | 前 3 对首次入库吞吐下降 5.96%，超过门槛。追加 3 对后合计 6 对，首次入库下降 1.61%，重扫下降 0.19%。只计入库持久化，不含遍历和音频解析 |

验证使用合成文件与隔离数据库。在仓库根运行以下最小入口。

```bash
(cd backend && mise exec -- go test ./internal/tagwriteback -run '^TestWriteback')
ROOMUSIC_TEST_RUN='^TestPostgreSQLTagWriteback' mise exec -- ./scripts/test-integration.sh
ROOMUSIC_TEST_RUN='^TestPostgreSQLMigrationRollbackRoundTrip$/^0187_tag_writeback.sql$' mise exec -- ./scripts/test-integration.sh
```

`TestPostgreSQLTagWriteback` 前缀覆盖目录授权、互斥与跳过、格式、待核实值、写入后扫描与恢复、中断与外改、局部目录范围。`TestPostgreSQLTagWritebackAPISamples` 单独核对 `tag-writeback` 组的 23 份样本。目录列表另见 [library-roots/list.json](../../../backend/internal/app/testdata/api-samples/library-roots/list.json)。
