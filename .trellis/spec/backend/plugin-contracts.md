# 数据源插件合同

公共 ABI、清单格式和管理员接口见[插件开发说明](../../../docs/plugins.md)。运行时类型仅允许出现在 `backend/internal/plugins/runtime`；来宾示例为独立 Go 模块。插件依赖宿主提供的外部源接口，业务写入由整理程序负责。

## 运行模式与资源

2026-11-24 在 Linux amd64 的 ROOMusic 生产运行镜像中，以 UID/GID 1000、只读根、全部丢弃 capabilities、no-new-privileges 和禁网运行静态 Go 探针。显式选择 wazero v1.12.0 编译器，调用 Extism v1.7.1 的最小计数模块，输入 hello，退出码 0，计数为 2。编译产物写入挂载数据目录的 `plugins/.cache/wazero-v1.12.0-amd64-linux/`。部署沿用已有数据卷。启动时记录实际模式，编译器不可用时使用解释器。

每次调用新建实例。已安装插件按插件标识与 WASM SHA-256 复用已编译模块，替换、删除或发现安装哈希变化时丢弃。预检模块只用于本次调用。一个插件最多两次并发，预检与已安装版本按同一个插件标识计数。10 秒预算从取得执行名额起算，只计插件执行和上游响应，等候名额和来源限速时不计（`runtime.PauseClock`）；到时即停，返回 `context.DeadlineExceeded`。来宾和 Extism 交换区各限 512 个 64 KiB 页，合计最多 64 MiB 线性内存。WASI 只接入系统时钟和随机源，文件系统无预打开目录，环境、套接字配置为空。保持 AllowedHosts、AllowedPaths 为空。设置了会向进程标准输出透传日志的 EXTISM_ENABLE_WASI_OUTPUT 时，宿主拒绝初始化。

## 上游与数据

每个已确认上游有独立的 Requester、限速器和缓存命名空间，在队列中的失败统一以 `plugin:<编号>` 开暂停窗口。恢复看整次调用：返回 0 且结果通过解析与字段核对，或返回 1，并且这次有上游请求真的出站并得到 2xx 或 404，才算恢复；没有声明上游的插件只看调用本身。上游返回 200、插件却返回 2 时不算恢复，等待时间照常加长。图片由宿主直接下载，出站得到 200 即算恢复。算恢复的调用记下函数和输入，供[核对来源](./curation-contracts.md#43-来源退避单项失败和进度字段)时重做；重做时上游不读缓存，只看返回 0 或 1，并且真的问过上游，不再解析内容；插件已停用或替换按核对失败。插件返回 2、结果无效或下载到的不是图片时，删掉这次用到的缓存响应，下次重新请求上游；超时保留缓存，重试接着用已经拿到的部分。只拼接经检查的路径与查询，拒绝目录穿越、绝对地址及重定向。通常用 PublicOnly，仅配置的 mock 主机和端口可额外放行，替换前缀为 `/plugins/<插件>/<上游>`。密钥在真实请求前取出并注入，公开缓存键只含方法、公开地址与 Accept。返回头只开放 Content-Type。检测到响应回显当前密钥时拒绝该响应。插件 mock 请求记录隐藏查询参数值。插件调用中止、超时或无效输出均不能打开新的写入路径。

有主署名且缺少 MusicBrainz 与 Wikidata 对应时，`artist_image` 与 `artist_bio` 用本地艺人名查询，`mbid` 为空字符串。插件开关独立于网络搜索。写入前复查有效身份、名字依据和家族对应，来源仍为 `plugin:<id>`。

`album_description`（0190 起，阶段 B）：输入 `{release_group_mbid, release_mbid, album_id, title, artist, lang}`，`album_id` 只带当前插件自己的专辑编号，没有的字段为空字符串；输出 `{text, lang, source_url, external_id, license?, license_url?, title?, artist?}`。文本、许可与回显含 NUL、语言与请求不同、正文清理后为空、`source_url` 不是 http(s) 或超过 2048 字节时记为无效输出。没有发行组 MBID 时必须回显 `title` 与 `artist`，规范化（与插件封面相同的 `sameText`）后与本地一致才可用；有发行组时可省略。写入来源 `plugin:<id>`、等级 2，依据有发行组时为 `(musicbrainz, 组 MBID)`，否则为 `(plugin, plugin:<id>)`；按名字写的介绍在发行之后取得发行组时保留，下一轮仍尝试内置来源并可被替换。

## 安装与启停

预检、安装和启动加载均使用同一清单解析器，要求 `abi` 为 `1`。迁移 0071 记录清单、能力、包和两个文件各自的 SHA-256、安装时间和停用原因。哈希比较与实际调用使用同一份模块字节。预检暂存于数据目录下的 `plugins/.preview`。升级和卸载串行执行，通过目录重命名和数据库事务替换安装。外部源的开关是启用状态的唯一存储。安装、重新确认和删除均清除该插件的开关和密钥，保留历史操作。

回滚数据库迁移 0071 时，回滚脚本删除插件来源的资料、配置和密钥，恢复来源约束，保留内置来源资料与操作历史。

启动时发现已安装记录的清单或能力列表无效，只停用该插件，停用原因记为 `invalid_manifest`（迁移 0149）。清单损坏时，管理列表仍按数据库中的安装标识显示该插件，可删除或重新上传。`hash_changed` 和 `invalid_manifest` 都需要重新上传并确认；直接开启该来源返回带相应原因的 HTTP 409。回滚迁移 0149 时，相关记录改为 `hash_changed`，并以旧宿主可解析的占位清单保留安装标识。

每项能力共用源开关和每次出站的权限检查。整理使用封面、歌词、艺人图片及简介时，在写入前复查许可并执行撤销抑制。预检调用 describe 时不授予出网上游或密钥。

## 文件编号声明与查询

清单 `file_ids` 可选，最多 8 条。每条指定原始 `key`（最多 64 字节）、非空 `formats`（小写音频扩展名）及 `scope:"album"`。声明编号须同时声明并导出 `file_id_lookup` 和 `album_tracks`，否则预检返回 `invalid_manifest`。最低 ROOMusic 版本为“含文件编号支持的版本”。

宿主经来源闸门调用 `LookupFileID`，传入声明键与至多 256 字节的原值。成功响应沿用专辑候选，至多 50 条；空列表或退出码 1 均表示未命中。无效候选按 D9 逐条丢弃，暂不可用与曲表结构错误沿用既有能力合同。[编号查询结构](../../../docs/plugins/file-id-lookup.schema.json)

## 按来源查询曲目

ABI 1 的 `track_search() -> i32` 提供某一具体发行中的曲目。插件声明、实际签名、来源注册和调用使用同一能力名。调用结果的来源由宿主赋为 `plugin:<id>`。自动整理总开关关闭时，管理员仍可按已启用的来源查询。查询返回候选即结束，选版和写入由后续调用方决定。[插件作者接口](../../../docs/plugins.md#按名称查询曲目) · [成功响应及查询结构](../../../docs/plugins/track-search.schema.json)

`curation.Sources.PluginIDs(sources.TrackSearch)` 返回已注册并声明查歌的插件来源。由已授权的管理员发起时，通过 `curation.WithManualSourceActor(ctx, adminID)` 携带调用身份，再调用 `Sources.SearchTracks(ctx, sourceID, sources.TrackSearchQuery{Title: title})`。真正调用时检查该来源当前是否启用和可用；每条结果的 `Source` 来自实际安装包。省略 `Limit` 的查询向插件传 10。[按来源调用](../../../backend/internal/curation/source_finders.go) · [查询与结果类型](../../../backend/internal/sources/track_search.go)

| 调用条件 | 宿主可观察到的结果 |
| --- | --- |
| 空白标题 | 无匹配，上游请求数为零 |
| 插件返回 0 | 成功输出至多 256 KiB，`items` 有 1 至 `limit` 条，保留原顺序、重复项及资料精度。编号最长 128 个字符，URL 及单条 `raw` 按字节计，图片下载地址复用清单上游约束 |
| 可选资料缺失 | 调用方取得未知值。插件明确返回的布尔 `false` 与缺失可区分，例如不是合辑与合辑属性未知 |
| 候选的格式、必填项或字段名不符合定义 | 只丢弃该候选，返回其余候选。上游自定义字段放在 `raw` 对象内 |
| 顶层结构或条数不符合定义 | 返回 `sources.ErrInvalidResponse`，整次调用无效 |
| 无匹配或暂不可用 | 各能力共用退出码 1、2，分别返回 `sources.ErrNotFound`、`sources.ErrTryLater`。宿主调用超时返回 `context.DeadlineExceeded`，自动整理按 `source_unavailable` 判断是来源还是单项的问题 |
| 来源停用或安装被替换 | 从旧注册快照再次调用，也须经过现有启用、版本和出站许可检查 |

两个来源可以各有一条编号 `42`。通过真实安装与启停验收时，按来源分别读回原专辑第 3 首和精选集第 8 首。具体发行的 180427 毫秒与录音的 182040 毫秒位于各自的字段，只有月份的日期按 `2024-06` 传递。省略 `raw` 时仍能用标准字段辨认两版。[两个版次的样例](../../../docs/plugins/track-search.example.json)

双包验收同时提供前端使用的预检、已安装列表和来源状态样本。等待执行名额后停用来源时，测试单独核对实际出站请求数为零。[隔离集成用例](../../../backend/internal/app/plugin_track_search_integration_test.go) · [真实接口样本](../../../backend/internal/app/testdata/api-samples/plugins)

## 按来源查询专辑和读取曲表

`album_search` 和 `album_tracks` 各自声明、核对导出及签名。通过 `Sources.AlbumFinder(sourceID)` 取用，每次调用分别核对能力、来源开关和许可。`album_search` 与 `track_search` 共用逐条丢弃规则。`dropped_items` 为插件进程内最近一次成功解码搜索的状态，含 `count` 和 `first_reason`，无丢弃时省略。第一条原因只记录字段路径及格式错误，不带字段值。

`album_tracks` 的响应专辑编号须与请求一致。碟号和碟内曲序各自在本页内唯一，从 1 起。任何不合格的曲目行导致整页作废。声明曲数与实际行数的差异由 `sources.ReadAlbum` 合并后判定 `Complete`。宿主调用方最多读四页，读到无游标的末页并确认读全、碟数和曲数一致后才确认 `Complete`。曲目时长优先用毫秒，缺失时由秒换算。录音编号、ISRC、作品和歌词引用随结果返回。[专辑搜索字段](../../../docs/plugins/album-search.schema.json) · [曲表字段](../../../docs/plugins/album-tracks.schema.json)

`lyrics` 可接收 `track_id`、`lyrics_id`，`cover_art` 可接收 `album_id`。可选回显的字段形状由适配层校验，内容原样放入 `Lyrics.Echo` 或 `CoverImage.Echo`，核对归调用方。旧插件可以省略回显。
