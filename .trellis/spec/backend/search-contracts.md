# 搜索规范化与在线投影合同（M5 ④）

## 范围与所有权

管家 `search_library` 带 `where` 时直接筛选目录显示字段，关键词按字面 ILIKE 叠加，专辑按代表版本标题、曲目按专辑标题和碟号曲序排列，返回精确总数。条件查询不经过搜索索引。

目录搜索由 catalog 拥有，PostgreSQL 是唯一权威，搜索表仅为可重建派生。④只有专辑、曲目两栏；不安装艺人实体、别名治理或第三栏。已裁决设计见任务 `11-04-classical-m5-search/design.md` §2–§4、§9。

- `catalog/textnorm`：纯规范化叶子，无内部依赖；仅标准库及既有 `golang.org/x/text`。
- `catalog/internal/searchindex`：投影写入、代次/版本状态及 SQL 辅助。
- `catalog/internal/writegate`：`Lock(ctx, tx)`，目录写者共同的事务级 CATP advisory gate。`BatchContext(tx)` 让同一事务里串行的多次写入共用一把锁：首次 `Lock` 时才真正取锁，仍遵循原操作锁序，之后同事务的 `Lock` 直接返回。整理队列与批量刷新统一用它（外部经 `governance.CatalogWriteBatchContext`），不另设事务级锁封装。
- `catalog/maintenance`：短初始化、专用连接单 worker、持久清单与后台续跑。
- catalog 核心负责查询及安全摘要；HTTP 层只校验、鉴权、呈现；app 在启动扫描之前初始化目标版本并装配 worker、取消及等待。

## 规范化与许可

`Text(raw string) string` 顺序为 NFKC → 完整 casefold → NFD 后仅去拉丁基字附加符并 NFC → 对应片假名转平假名 → 固定逐字繁转简 → Unicode 空白折叠 → 删除与 Unicode 标点（P 类）紧邻的空格。保留假名浊点、半浊点、长音与扩展小假名；不音译 Ł，不做拼音、分词或相似度。

普通搜索使用 `SearchText(raw)`，执行上述通用规范化到 Unicode 空白折叠，保留标点旁的词间空格。

`CatalogNumber(raw string) string` 在通用规范化基础上移除空白、Unicode Pd 和 U+2212；姓名与标题不移除连字符。普通键为空时空结果；编号键为空时关闭编号分支，不能用空 LIKE 匹配全库。

普通搜索从 `SearchText(raw)` 同时生成删除式与分隔式两种键。删除式 `SearchCompact` 沿用 v1，直接删除 Unicode 标点、符号及 U+02BC，再折叠剩余空白。分隔式 `SearchLoose` 将标点、符号和修饰字母撇号 U+02BC 作为分隔，再折叠空白。斜杠与句点沿用简称写法，去掉符号并保留原有空格，例如 `AC/DC → acdc`、`S.H.E → she`。`Guns N’ Roses` 与 `Guns Nʼ Roses` 的去标点键均为 `guns n roses`，`Earth, Wind & Fire` 对应 `earth wind fire`。编号使用 `Loose(CatalogNumber(raw))`，去掉标点和符号。艺人主名、别名、发行和曲目索引与查询共用搜索规则。身份和归组继续使用自己的比对键。

`Don't Stop` 兼有 `dont stop` 和 `don t stop` 两个搜索键，`Spider-Man` 兼有 `spiderman` 和 `spider man`。查询任一写法都能命中同一条原文。

固定 OpenCC `ver.1.1.9`、提交 `556ed22496d650bd0b13b6c163be9814637970ae`；原始 ST/TS 文件、Apache-2.0 LICENSE 及中文来源/哈希说明随 `textnorm/data/opencc` 内置。TS 第一候选为目标，ST 仅补 TS 未覆盖且收敛后无歧义的逆映射；不做无向闭包，不合并“炼”和“链”。解析验证 UTF-8、单 scalar、重复键、坏行和非自环循环，最终函数幂等。

`Version=2`，`LoadEmbedded() error` 使用 `sync.Once` 保存结果和错误。所有生产入口先成功预检才调用 Text/CatalogNumber；误用此前置条件属于编程错误，可 panic，不能返回半规则字符串。无 init panic。加载失败禁发投影、保留旧目录与搜索，结构或数据库失败仍按真正故障处理。

## 持久化与写入

迁移 `0025_catalog_search.sql` 建空投影和状态/清单/进度表，启用 `public.pg_trgm`，一般文本 trigram GIN、短一/二 scalar `short_grams` GIN；不执行存量转换。角色、字段、原文 4096 字节、规范键 64 KiB、subject 二择一均由约束或写入边界校验；不截词。扩展在 database 级 public schema，不装进测试的临时 schema。

迁移 `0040_search_punctuation.sql`（合入编号）给两张搜索表加 `loose_value TEXT`、`loose_grams TEXT[]`，及 trigram/short-gram GIN、md5 exact 部分索引。非 NULL 键限 1–65536 字节，两列空值须配对；仅保存非空且不同于原键的去标点键与 `ShortGrams`。全部写入入口（含作品字段）共用规则。迁移不回算；`.down.sql` 删除新增结构。

迁移 `0109_search_compact_keys.sql` 给两张搜索表增加删除式键 `compact_value`、短片段 `compact_grams` 及对应的部分索引。分隔式仍用 `loose_value`。删除式非空且与原键、分隔式键都不同时才额外保存，重复键共用已有列。编号仍只写原有的编号投影。升级与回退的 DDL 不改动原文或身份。

当前版本为搜索投影 4、艺人投影 6、名字规范化 2。前两项升版后由已有后台流程从原文重建搜索值和艺人搜索名。发布前搜索沿用 legacy，艺人栏返回整理期 503。

搜索值逐字段保存实际有效原文、规范键、normalization_version、projection_generation，不复制 group ID 或封面。subject 完成标记额外保存同事务更新的 `search_title`（空标题也有行），用于窄表排序，不能脱离完成代次单独更新。搜索常量/原文保留，不改标签或显示写法。发行字段从 `release_effective` 读取；曲目角色来自六类 credits。

曲目 credit 角色及顺序为 `lyricist → composer → arranger → conductor → performer → producer`（0038 放宽角色 CHECK）。
搜索只匹配姓名，不按细分 detail 或 source 匹配；`match.role` 增加 lyricist/arranger，完整角色序在这六项前保留 release_artist/album_artist/track_artist。
`ProjectionVersion=2` 已由⑥提升，本项不再升；`textnorm.Version=1` 不变。新角色值随重扫写入，仍遵守同事务投影合同。

扫描候选、M3 修正/清除/撤销、claim 双方/撤销，在业务行锁之前取得 CATP，事实/有效值变化、input_revision、目标代次投影及完成标记同事务提交。失败回滚业务，禁止提交后 best-effort。missing 保留索引值并实时 join 状态排除，不为搜索引入额外负向对账。归组不复制到投影，代表/默认版本在读取时按既有规则确定。

### 同事务有界批量曲目刷新

`searchindex.RefreshTracks(ctx, tx, ids)`只接收本事务已实际改变事实的曲目ID集合，调用者已持CATP。先规范ID大小写/去重/排序，一次读取目标state，再按128项处理全部chunk；每个ID只Touch一次input_revision，完整读取当前轨/六角色credit，与Apply共用同一套按块造值、规范化与预算校验，同事务删除/写入搜索值、search_title、完成代次/revision及live_updated。空集合无操作，非法ID仍由参数`::uuid[]`拒绝，不能新增包依赖或放宽allowlist。所有chunk共用外部事务，后段错误/取消必须回滚前段及上层事实更新；不能把128当对象总上限。

艺人可信原文恢复只收集display实际改变的轨，按相同有界块更新tracks.artist，再调用此端口；未变更轨不Touch。单轨RefreshTrack与`Apply(…, ids)`都走同一条按块写入路径，不另立造值规则。必需测试：260项跨chunk与逐轨结果等价、重复ID只递增一次、六credit/多名顺序、missing/空/未知UUID/旧revision、封闭清单live_updated、后段失败与取消全事务回滚、graph130轨恢复而未变化轨revision不变。批量化减少往返不代表串行热计划或完整回填自动达标。

### 古典作品字段（⑧）

0039 的曲目字段 CHECK 增加 `work_title` 与 `work_catalog`；单轨写入、批量刷新和后台回填使用同一造值规则。原文分别取作品名、作品编号片段；作品名走 `textnorm.SearchText`，作品编号走 `textnorm.CatalogNumber`。全部 exact/prefix/contains、稀疏/密集、最佳命中说明的编号分支使用 `field IN ('catalog_number','work_catalog')`，普通分支排除这两项。

present 子轨的两个作品字段与 track_title 一样传播到发行，再按可见成员归组；只命中某轨作品不能使其兄弟轨命中。`match.field` 增加 `work_title|work_catalog`，其它 match 形状与角色空值语义不变，界面说明为“作品”“作品编号”。单轨标签作品即使 work_index 为空也进入投影；没有作品则不造值，重扫清空会删除旧值。

`BWV 1007/bwv1007`、`Op. 67/op.67` 可按现有编号键匹配；`op67` 自⑬起通过编号去标点键匹配 `Op. 67`，不升 `textnorm.Version` 或已为2的 `ProjectionVersion`。down 删除两个新字段值并恢复旧 CHECK，不留下旧代码不认识的字段。

验证须覆盖：编号原文与规范键、单轨与批量投影一致、present 传播专辑而不传播兄弟轨、missing 不出现、重扫替换，以及严格 API 样本中的两个新枚举；SQL 行为须用隔离 PostgreSQL 验证，编译与跳过数据库的测试不替代集成证据。

## 在线回填与发布

`Initialize` 只登记版本/代次、关闭不匹配的读能力；不发现对象、不等待回填。服务 ready 不依赖投影完成。`Run` 使用专用连接维护 advisory lock 选主，各批事务在同一连接上；该选主锁不排斥扫描/M3，CATP 只保护短批。

CATM 会话租约与 CATP 事务写锁均使用 `(命名空间, hashtext(current_schema()))`：同一 schema 仍互斥，不同 schema 的隔离测试互不争锁。CATM 在取锁语句中保存实际键，释放时使用保存值，不因 `search_path` 改变而解错锁；清理失败仍丢弃物理连接。单 schema 生产实例的互斥、事务和取消语义不变。

后台一致快照建立含 missing 的持久清单及固定分母。只预取 ID，CATP 后重新读当前事实、有效修正和 input_revision；已完成目标代次且 revision 相等则跳过。投影、subject 完成标记、清单进度同事务。新增对象由实时写者维护，不会因 UUID 落在游标前漏掉；大库分批，提交释放CATP后按整批实测耗时自适应让出（正耗时小于200ms时取十分之一、最低10ms；无有效耗时或至少200ms时保守50ms），取消回滚未提交批，重启续跑已提交清单。

最终在短 gate 中校验 build/目标代次、封闭清单、当前对象覆盖和 revision；仅全部满足才原子更新 published 版本/代次、ready 与 epoch。开始构建和发布递增 epoch，批次不递增。查询只在目标/发布元组全部相等、当前二进制版本相等且 ready 时读取新投影，否则完整走 legacy；不拼接半成品。

旧构建清理：搜索和艺人投影都已发布后，同一维护连接删除不属于任何当前构建（`catalog_projection_state` 各行的 `build_id`）的工作行和阶段行，当前构建的行不动。旧构建从 `catalog_projection_phases` 找，工作行的外键保证它们都有阶段行，没有旧构建时不读工作表。每批在 CATP 内按对象编号次序删至多 1 万行，提交后按 `batchYield` 让出；一个阶段的工作行删光后再删阶段行，记事件 `catalog_projection_stale_phase_purged`。中断后重启继续，失败按维护循环退避重试，不影响已发布的投影。

逐批日志事件 `catalog_projection_backfill_batch`，包含 build_id、目标代次/版本、phase、completed/total、batch_size、written、skipped_current、batch_ms、elapsed_ms。禁止原文、路径或凭据。失败退避重试，不把失败伪装为发布成功。进程取消后等待 worker 退出，再关闭 DB。

## REST

所有新增接口认证成员可读、`Cache-Control: no-store`：

- `GET /api/v1/catalog/status` → `{epoch,search_mode,artists_state}`。④ `artists_state="unavailable"`，search_mode 为 legacy 或 normalized。
- `GET /api/v1/search/suggestions?q=&limit=`，默认 5、范围 1–8；返回 query、catalog_state、available_types（albums/tracks）与 artists/albums/tracks 三节，每节 `{items,has_more}`，artists 为 []。每栏 limit+1，不执行实体总数探测。
- `GET /api/v1/search?q=&type=albums|tracks&page=&page_size=`，默认 1/50、最大 100；返回 query、type、catalog_state、items、pagination。type=artists 返回 `400 unsupported_search_type`，缺失/未知为 `400 invalid_search_type`。

q 去首尾空白后最多 200 UTF-8 字节；新接口拒绝非法 UTF-8 与非空白控制字符为 `400 invalid_query`。单字符可搜，空白返回空数组、精确 0。limit 非法为 `400 invalid_limit`；分页沿用首值与偏移溢出校验。查询/安全补全失败整页 `503 database_unavailable`，不回传半页。

专用分页 `{page,page_size,total,total_relation,has_more}`：在完整匹配关系按实体去重后探测 LIMIT 1001；≤1000 返回精确值与 eq，≥1001 返回 1000/gte。`GET /releases`、`/release-groups`、`/tracks` 带 q 时用同一计数与分页字段（`SearchPagination`），无 q 时总数精确、`total_relation=eq`。页查询独立取 page_size+1 决定 has_more；第 21 页以后仍可浏览，空页仍返回全局下界。不替换其他接口的精确 total。

专辑项 `{group:ReleaseGroupSummary,matched_release_id,match}`；曲目项为完整安全 TrackSummary 加 match。match 必传 `{kind,field,role,original,artist_id,alias,release_id,track_id}`，nullable 项显式 null；④ artist_id/alias 恒 null。原文来自命中的有效字段，不返回规范键、路径/rootID/指纹或 HTML。

## 查询语义

字面完整字段包含，不分词、不用 similarity。普通字段用 `n=SearchText(q)`、`SearchLoose(n)`、`SearchCompact(n)`；`catalog_number|work_catalog` 用 `c=CatalogNumber(q)`、`lc=Loose(c)`。先规范化再转义 `% _ ~`，用户参数全部绑定。

每种键独立判断去标点分支：去标点键非空，且与原键相同或去空格后至少 2 个 Unicode scalar，才启用。完整匹配为：

- N：`short_grams` 预筛，`normalized_value` 对原键作字面包含。
- L1：每个启用的去标点查询键都与已存的分隔式、删除式键匹配，使用对应的短片段预筛及字面包含复核；`acdc` 可命中 `AC/DC`。
- L2：按每个不同的去标点查询键，仅在该键与原查询不同的情况下，用 `short_grams` 预筛及原值对去标点键的包含匹配；`ac/dc` 可命中 `ACDC`。

以上分支各保留一/二 scalar 预筛及 LIKE 残差；艺人主名/别名及传播共用此规则。空普通键返回空结果，空编号键关闭编号分支；空或变化后仅 1 字的去标点键只关闭 L1/L2，不新增错误码。

各分支取 exact/prefix/contains 等级 0/1/2，`rank=等级×2+偏移`（N=0，L=1），两种去标点写法同级，值及实体取所有命中中最小的 rank。六层顺序为原值完全相同 → 去标点完全相同 → 原值开头相同 → 去标点开头相同 → 原值包含 → 去标点包含；`match.kind` 仍按 `rank/2` 返回 `exact|prefix|contains`，`original` 保留实际命中原文。legacy 仍使用原三等级。六层同层按规范化标题 COLLATE C、稳定 ID。说明同等级按自身标题、署名、厂牌、编号与固定角色序打平。发行命中来自有效发行字段或 present 子轨标题/艺人/六类 credit；曲目命中来自自身字段或所属发行字段，某轨 credit 不传播到兄弟轨。专辑按可见成员命中后按 group 去重；代表仍是既有默认/年份规则，matched_release_id 另给实际命中成员。

状态、路径选择、计数、分页及补全使用同一只读 RR 快照；对这类速度敏感的查询按[统一数据库规范](./database-guidelines.md)在事务内局部关闭 JIT（`SET LOCAL jit = off`），不改变数据库全局设置。legacy 下旧两路由匹配/排序不变；新专辑栏复用旧发行谓词，曲目栏只查原表标题/艺人及有效发行标题/艺人/专辑艺人。新投影发布后旧两路由有 q 时默认按相关性排序；组列表显式 `sort=added_at_desc` 保留 F 线的加入时间顺序，仍按完整规范化匹配过滤。无 q 保留原序及精确总数；三个列表带 q 时总数有界，规则同上文专用分页。搜索组摘要同时保留全部可见成员最早的 `added_at`，不能误用代表版本时间。

## 已实装的查询策略（内部细节）

- 保留 trigram/short-gram GIN，另用 `md5(normalized_value)` 定长索引定位完全相同层，之后仍比较完整规范键；哈希不是身份判定或安全校验，碰撞不能形成误命中。避免把可达 64 KiB 的键放进 B-tree。
- `catalog_projection_subject_state.search_title` 与值表/完成标记同事务生成；`catalog_projection_title_order_idx` 用前 128 scalar 作增量排序前缀，SQL 后续仍比较完整标题和 UUID，不截词。组排序标题仍来自当前代表发行，归组/默认版本不复制到该列。
- 依上述六层依次求完整排序的 top(offset+limit+1)。更高层填满所需窗口时不展开低层；未填满说明该层已完整耗尽，低层仅排除这些已命中的实体。这是精确分页等价变换，不是固定候选上限。深页仍可遍历全部匹配。
- 逐层探测覆盖该层完整匹配；1,001 实体及原始值探测覆盖 N∪L1∪L2。每层最多读取 `rawHitProbeLimit+1` 条原始搜索值来**选择稀疏/密集 SQL 路径**（`rawHitProbeLimit`＝65,536，计数、分层取页与加入时间排序共用这一个常量）。阈值按几万行取：作曲家名这类词原始命中几万、涉及的实体只有几百，走密集路径凑不满一页会扫完全库；不是结果候选、实体总数或页数上限。稀疏路径从 GIN 命中出发；密集路径按完整实体标题序做参数化 EXISTS，并在完整语义下取得该页。建议没有 1,001 实体总数探测，但允许这一内部执行策略判定。重复命中超过阈值、跨各等级/深页及超长同前缀标题有专门集成反例。
- Subsonic `search3` 带词搜索用同一套分层 SQL，并打开 `searchPlan.representativeOnly`：只认各组当前可见代表版本本身的命中。专辑要代表有发行级命中，或代表上有命中的在场曲目；歌曲只取代表上的在场曲目，自身或代表发行命中。稀疏路按命中组各选一次代表，再核对它是否在命中的发行里（`representativeEntitiesSQL`）；密集路沿标题索引逐个判断是否为代表，只对这一个发行做匹配。开关关闭时不拼接任何额外片段，网页搜索、计数和三个列表仍是任一可见成员命中。验证：`internal/catalog` 的 `TestPostgreSQLBrowseSearchMatchesReference`（与改前写法逐页对照、成员与等级相同、稀疏密集两路）与 `TestPostgreSQLBrowseSearchPlans`（探测上限、沿标题索引、代表按命中组各选一次）。
- 有界计数取前 1,001 个实体。稀疏路径只在同一快照探测确认原始命中不超过 `rawHitProbeLimit` 后物化**完整原始命中**，不 LIMIT 该集合，避免关系索引让 planner 反向逐轨扫描值表；专辑、发行从唯一实体基表做 IN 判断，曲目从命中传播（`matchingTracksCTE`：曲目命中直接取，发行命中经介质展开，UNION 去重），不从全部曲目逐行判断。密集路径沿实体基表逐个匹配，找满就停。原始策略探测不参与 `total`/`has_more`。精确计数只用于歌曲页播放队列，从全部命中传播。
- 歌曲页带 q 按加入时间、艺人排序也按探测分两路：稀疏时只给 `matching_tracks` 里的曲目算排序键（`OFFSET 0` 边界），再排序取页；密集时沿排序索引逐首匹配，凑满就停。不能写成“排序索引扫描 + 与命中集合半连接”，规划器会为凑满一页对每行重扫命中集合。旧搜索只走前一路。
- 专辑页带 q 按加入时间排序（`addedAtPageSQL`）用同一探测：稀疏时从命中传播出组，只为这些组算可见成员最早的 `created_at`；密集时沿 `releases_created_idx` 倒序走发行，只在组内最早的可见成员处产出该组，再做完整匹配，凑满就停。两路都按 `added_at DESC, group_id DESC`，摘要由 `loadSearchGroups` 按页读取。
- PostgreSQL 在当前 locale 中用 `[[:alnum:]]{3}` 分别判断一般键、编号键及两者去标点键是否具备连续三个字母/数字（可提取 trigram 的保守充分条件）。不足时使用 short-gram GIN，并把完整 LIKE 保留为残差；不在 Go 中仅凭 rune 数猜词法。这样避免复用的通用计划对不可提取 trigram 的短词做整棵 trigram 索引扫描。普通与编号的原键、去标点键分别相同时合并重复分支，未启用的 L1/L2 不展开；参数仍绑定。
- 密集路径的关联 EXISTS 先按 track_id/release_id 读取当前来源的全部字段（子查询 `OFFSET 0` 保留边界），再应用完整匹配残差。不能让通用计划把全局热门词 GIN 命中重复执行数千次；语句复用后的 HTTP 热测及来源边界单测同时覆盖。
- 搜索与浏览缓存的重建共用 catalog 的 `readWithLocalJITOff`，只在只读 RR 事务内 `SET LOCAL jit = off`；没有全局 JIT、`enable_*`、`plan_cache_mode` 或最短查询长度开关。语句复用后的热测同样纳入验收，不能只用新连接的单次 EXPLAIN 声称达标。
- 密集专辑候选沿发行规范标题索引流，只保留各组按既有默认/年份/创建时间/ID规则选出的当前可见代表；完整匹配仍检查全组成员。最后同标题按 **group ID** 打平，不误用发行 ID。`releases(group_id,id)` 支持局部成员查找；可见性 EXISTS 按发行早停，避免首屏之前聚合十万轨。
- top-k 的 OFFSET 加 `limit+1` 采用先判断剩余额度的 bigint 安全加法；极大但合法的页码仍返回空页与正确总数，不能变成 503，不能收紧旧分页合同。
- 仅对已选页补最佳命中说明与安全摘要。专辑说明分别读取发行值和 present 曲目值，避免对每首兄弟轨重复读取发行值；六类 credit 不传播到兄弟轨。
- I10热门艺人说明按track与release两条来源分支分别定位后UNION ALL，保持专辑发行值只在发行来源行读取、轨级署名不传播兄弟轨；来源先取齐字段再匹配，不限制候选。0030为有效署名新增身份＋track/release覆盖索引，避免每个页内来源重扫热门身份全部署名。原值归属仍须唯一artist且名字原文一致。歌曲页播放队列的精确计数从完整命中来源传播再按实体去重，不做1001截断。

## 验证

规范化逐类正反例、真实表哈希/幂等/并发 race；回填重启与扫描交错；扫描与修正/撤销/claim 同事务；401/参数/空查询/短词/通配符/分页 1000 与 1001/非代表成员/missing/安全 DTO/真实 handler 样本。隔离十万 present 曲目库记录真实生产 SQL 的 EXPLAIN ANALYZE BUFFERS、回填耗时和首屏 p95；不得用强制索引、最短长度或截候选规避性能目标。

⑬必需验证：去标点键生成表（含 U+02BC）、NULL/非 NULL 投影、N/L1/L2 与六层排序、艺人名字传播、回填发布与名字键不变、0040 往返。正确：`acdc` 依次命中 `ACDC`、`AC/DC`、`ACDC Tribute`、`AC/DC Live`；`夜曲` 同时命中原值与 `《夜曲》`；`c#`、`!!!` 只走 N。错误：改身份键、先排去标点包含或只计 N。无数据库测试通过不代替集成与 I10 证据。

并发回归不能假定所有业务请求同时等待发行行锁：CATP 之前串行化后，后续请求可能等 advisory 锁。测试以测试持锁连接 PID 的 `pg_blocking_pids` 递归阻塞链证明重叠，不误数其他 schema 的请求；失败时先释放测试锁并等待事务完成，再清理 schema。

`TestPostgreSQLWriteGate*` 与 `TestPostgreSQLMaintenanceLease*` 覆盖跨 schema 同时持锁、同 schema 互斥、事务提交/回滚释放、修改 `search_path` 后用原键解锁及解锁失败丢弃连接。集成门禁保留包间并行；`-p 1` 仅供诊断，不能代替该隔离合同的验证。

## P/F/S 合并边界

候选事务先取得 CATP，再捕获反馈前态、写目录事实与搜索投影，最后在独立反馈保存点记录后态并提交。反馈故障可降级，但不能回滚核心搜索投影；投影故障则候选整体回滚，不留下新增报告。F 的全根 missing 入口每批最多 256 个 ID，在核心区域同事务刷新搜索可见性完成标记，再记录反馈，不能只修改已不再被扫描调用的旧 missing 入口。搜索沿用既有 epoch 协议，不因普通扫描额外递增 epoch。

加入时间读取入口已有只读 RR 时，在该事务读取状态并调用快照内查询，不嵌套 `searchSnapshot`，不把任意事务视作已满足 RR。共享助手保留 `ErrQuery` 与底层错误链，配置失败必须短路回滚，事务结束恢复连接原 JIT 配置。

## M5 ⑤三栏与别名增量

`artists_state`进入preparing/ready，状态epoch组合两项能力代次。建议页ready时available_types含artists，未就绪不查询半图；艺人结果读取未就绪返回503 artist_catalog_preparing。旧专辑/曲目检索继续服务，所有摘要refs在同快照检查ready。

名字匹配先查artist_search_names，再经有效署名关系传播到发行/曲目；单轨credit不得泄漏到兄弟轨。主名匹配用artist_name，别名为artist_alias并返回明确artist_id/alias及传播role；计数/排序/分页仍沿原1000阈值。艺人数组项目为`{artist:ArtistSummary,match}`。匹配与可见性在请求快照里判断，摘要里的专辑数与曲目数取自[艺人缓存](./subsonic-endpoints-contracts.md#411-浏览缓存)，要在打开快照之前取得；角色与图片现读。

规范化搜索在同一快照为已选页的角色署名命中补充 `match.artist_id`。身份按同曲目同角色的有效署名与原文边界匹配，规则见[艺人合同](./artist-contracts.md)。仅匹配唯一有效身份时返回 ID，其余返回 null；命中原文仍由 `match.original` 提供。

release_artist/album_artist/track_artist多名按保守拆分分别保存有position的搜索值，单条original保持4096字节预算，不截掉整串末端署名。姓名索引原始/规范化字段与generation仍由Go产生；合并源人工主名通过 source_artist_id 派生别名。手动别名的搜索行携带 manual_alias_id，name_id 为空，独立于自动主名的计票、扫描名字匹配、角色整名保护、候选信号和外部整理。完整身份/整理/DTO规则与验收规模见[艺人合同](./artist-contracts.md)，性能结论以任务报告为准。

### 联合回填验收的证据边界

以下保留I8历史测量方法，不是当前门槛。2026-11-05用户I9接受该轮回填结果，本轮不再测量、分析或优化回填；I10仅要求热门艺人“周杰伦”“周杰倫”的建议及三栏首屏5次预热/30次测量p95≤1秒，其余单字、深页和10000首队列只记录。定向夹具保持原规模，失败后在同库定位、仅复测热门词，不重复构建或跑旧路由对照。

`BenchmarkPostgreSQLSearchScale`以真实生产maintenance、原规模及5预热/30测量运行。总context可长于36分钟，但回填墙钟单独计时；按I8对整轮所有已提交应用批CATP持有合并计算p95≤200ms/p99≤500ms；最大值保留归因，不再中途停止，phase统计仅供归因。持有从客户端收到首次CATP获取成功至COMMIT成功返回，排除获取等待，包含提交返回开销；不能拿`batch_ms`或phase p95平均值代替。

应用批由事务内实际成功更新work/phase完成进度及COMMIT识别，提交即入统计，批次日志只做确认。提交后LoadState失败、缺失/重复/错phase确认或`catalog_projection_backfill_failed`必须保留该提交并使验收失败；生产重试不能擦掉第一次失败。回滚/失败COMMIT/清单发现/发布/在线写者不冒充成功应用批。纯回归必须覆盖“应用COMMIT→状态读取失败→失败标记提交→错误重试”的原提交不漏计，以及COMMIT回调失败留证不反锁diagnostics互斥量。

回填期负载要核验真实扫描succeeded及本轮观察/目录事实、M3修订号递增与有效值回读。艺人阶段覆盖同时要求写前及写后状态仍building，避免发布夹在GET revision与PATCH之间造成假覆盖。成功后join负载与采样器、关闭独立monitor及详细在线trace，才开始统计更新与正式只读测量。诊断预填图的SQL计划不能替代从空投影开始的生产回填结果；正式运行完成回填、搜索、EXPLAIN及队列各项测量再统一判定；性能不达标不能抹掉，真实请求/数据库错误仍保留首因并安全停止。回填期M3全部成功且p95≤1s、扫描全部成功、播放/搜索无503。不能只展示重试后的成功分布。
