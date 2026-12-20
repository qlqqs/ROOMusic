# 艺人身份、浏览与别名合同（M5 ⑤）

## 1. 范围与权威

触及人物署名、名字归一、别名、主显示名、拆分作用域、艺人引用或队列时读取。产品裁决为 S 线设计 §5–8、§10–11、§13–15；验收仍以任务门禁为准。

`catalog/internal/artistgraph` 拥有事实解析与派生，`catalog/governance` 拥有四张人工意图表，`personal` 拥有收藏。前端只消费明确ID，不按同名猜人；后端仅按版本化 `textnorm.Text` 同键默认归一，作用域人工拆分优先，不使用相似度。

## 2. 存储与端口

- `0026_artist_catalog.sql`：artists、artist_name_keys/names、artist_credits/effective_credits、artist_profiles/search_names、绑定/作用域/名字覆盖、原始标签证据、候选/忽略、发行完成标记及artist operation targets。三种原别名改为固定种子路由，不制造治理记录；`0027_artist_favorites.sql` 属于 personal。`0028_artist_profile_backfill.sql` 为profiles增加applied_generation，并允许清单的artist subject；不在迁移回算投影。`0029_artist_backfill_indexes.sql`增加`artist_effective_credits(artist_id,name_id,track_id,release_id)`覆盖索引；只改访问路径，不改Version/ready或事实内容。
- 姓名键 SHA-256+版本唯一，命中哈希后必须核对完整键；原写法同键同哈希去重，同样校验全文。单姓名4096字节，规范化键65536字节。艺人身份不物理删除，显示名不唯一。
- `artistgraph.Refresh(ctx, tx, releaseIDs)`：持CATP后从当前事实刷新scan/correction/auto署名（0058起专辑艺人的自动值生成`layer='auto'`的事实，有效署名的层按 修正→自动→扫描 三选一，名字来源`origin`同样多出`auto`，见[自动整理合同](./curation-contracts.md)第8节）、有效关联、主名、搜索名字、候选及本代发行完成标记。`RefreshProfiles(ctx,tx,artistIDs)` 仅覆盖显式传入的保留身份；空集合不操作。在线Refresh仅取变更前后实际关联身份及本次facts新建身份，禁止UNION全库缺profile身份。被M3覆盖而未进入effective的新scan身份也须生成安全空profile、搜索名字与本代marker，不能依赖ready后不再运行的回填补齐。profile、搜索名字与applied_generation在同事务更新；二者不写人工意图/操作记录，不另开事务。
- `artistgraph.Ready(ctx,q)` 在当前读取快照检查状态/代次/规则版本。`Mappings(ctx,q)` 提供原锚点→一跳canonical映射。
- 公开 `catalog.AcquireArtistWriteGate(ctx,tx)` 只取CATP；`NewStore(tx).ResolveArtists(ctx,ids) (map[string]string,error)` 先检查ready，连空ids也不跳过；未知ID无键。`LoadArtistSummaries` 返回canonical安全摘要，单批最多1000；都不读收藏表。
- app 将 `personal.RefreshArtistResolution(ctx,tx,mapping)` 注入治理与 `maintenance.RunOptions.RefreshArtistResolutions`，失败回滚艺人变化/记录或阻止发布。

## 3. 事实、解析、后台与读取

### 解析与主名

事实按稳定release/track UUID和名字存储；不绑定重扫替换的旧credit行。0038按轨/角色/姓名去重，忽略detail。解析顺序：track+key → release+key → 全局binding → initial_artist，再解析redirect。M3专辑艺人修正同时覆盖发行的release_artist/album_artist；清除恢复scan层，其它角色不受影响。

有效present署名每个subject/name一票，跨角色去重；并列原文C排序及name ID。无票取当前归属名字稳定首项，最后initial_name。人工display_name始终优先。0129 把已有人工主名中未列入本人名字的写法补入 `artist_manual_aliases`。手动别名只用于名字列表、默认名候选与目录搜索，按所属艺人和姓名 SHA-256 唯一，合并时通过重定向链汇总，拆分保留原归属。合并保留source主名覆盖，搜索投影可经 `source_artist_id` 读取被重定向身份的主名，不把该名字路由抢到target。

原始重复标签保存在 `artist_tag_evidence`，每轨最多100项、每项4096字节，超限失败诊断，不截掉末项伪造完整集合；扫描继续写入，但不再据此产生同轨同角色候选。投影版本2仅保留发行全部present轨真实单一同键Artist与有效单一AlbumArtist的一一对应信号，新增跨发行括号别名信号；读取按艺人排除同曲同身份共同署名，细则见§9。

### 合辑占位与版本3

`metadata.IsCompilationPlaceholder` 整串比较内置占位词，全角 ASCII/空格折叠、小写、压连续空白；不包含 `unknown/unknown artist/misc/sampler/karaoke`。
scan 层发行 `release_artist/album_artist` 与专辑艺人 correction 层为占位词时均不建事实；曲目艺人与其它角色照常，真实“未知艺术家”仍保留。
`artistgraph.Version=4`，`searchindex.ProjectionVersion=2`（T线只升一次；O/T 两线艺人投影同为3，合并后再升至4），`textnorm.Version` 不变。后台重拆已存原文；解析时已拆好的 credits 与新标签规则在下次扫描生效。
仍命中的名字键保留人工意图；消失的旧键、身份与意图不删除、不迁给新名字，无 present 参与后从列表消失。必需验证：发行与 correction 占位无 refs，曲目同名仍有 refs。

### 规范化版本 2 的名字路由

`textnorm.Version=2` 折叠空白后删除 Unicode P 类标点两侧的空格。“Mr. Children”和“Mr.Children”默认归入同一身份。艺人投影版本 6 从原文生成保留词间空格的规范搜索键，以及分隔式和删除式的去标点键，扫描识别已知主名与别名时按名字键比较。后台艺人投影在 CATP 下分批升级旧键，在线写者遇到尚未升级的名字时，在自身事务中执行相同的组内转换。

- 每组复用一个旧键作为 V2 默认入口。已有全局人工归属或受人工治理的身份优先，其次优先旧规范文本恰好与 V2 相同的键，再按键 ID 升序。保留所有姓名、身份、名字键 ID 和人工操作的快照。
- 无独立决定的自动身份一跳重定向到默认入口的有效艺人。若旧身份还有独立名字路由，只调整本组键的初始归属。发布时按原锚点刷新收藏。
- 保留其余 V1 键作历史路由。相同 V1 键的老写法和新写法都按原键解析，曲目覆盖、发行覆盖、全局绑定依次优先。两个旧键有不同人工决定时各归原身份。重复艺人页的忽略对和整理系统的否定对也保留各自身份。全新的 V1 写法使用 V2 默认入口。
- 重建保留原绑定、作用域拆分、主名、忽略对及写入者，不生成治理操作。自动归一后可以按别名或专辑拆开。已有人工合并、改名、忽略仍按原操作撤销；已有人工拆分可通过重新合并纠正。一个组的转换随事务提交，失败回滚，重试复用已完成的入口。

### 曲目艺人修正

扫描、人工修正与自动值分别生成 `track_artist` 事实。按曲目、角色、名字及层去重，同一名字可以同时出现在三个层。有效署名依次选择该曲目现有的 `correction`、`auto`、`scan` 层。作曲、指挥等角色的扫描事实按下述标签拆分规则生成。写入、清除或撤销曲目艺人修正时，在同一事务内刷新所在发行的署名与该曲目的搜索投影。重扫从各层重新构建事实，扫描显示艺人的规范化仅写回基础列。验收覆盖同名跨层、清除后下一层生效，以及艺人页与曲目 `artist_refs` 一致。

每个署名取值（发行或曲目某一角色、某一层的一个取值，角色标签按每条来源计）只用原顺序的前 100 个名字生成事实，超出部分丢弃并记录 Warn 日志 `catalog.artist.name_budget_truncated`，投影刷新和扫描继续执行。

### 角色署名列表（艺人投影版本 7）

每条角色标签按曲目、角色、标签键、出现次序和原文查找当前范围操作中尚未撤销的拆分。命中时按核准段建事实。其余署名先按 `CanonicalArtistNames` 切段，每段再按半角逗号加空格、全角逗号、两侧有空格的半角 `&`、全角 `＆` 和紧凑斜杠拆人。紧凑斜杠沿用 `SplitCompactCreditNames` 的相邻字符判定。半角及全角圆括号内保留原文，程序保留 `and`。已有发行艺人、专辑艺人或曲目艺人事实的名字键，以及有 MusicBrainz 对应的艺人名字，保护整段。只作角色署名的名字键不足以保护整段。

程序在本次事务内同时考虑新建的主署名。旧扫描已切开的斜杠署名可由标签证据还原，歌词署名和单独保存的乐器细分继续沿用扫描记录。重建只调整艺人事实与其派生，沿用原事实集合比对、旧新关联刷新及目录可见性规则。

### 在线构建

全库身份派生由独立artist_profiles清单阶段有界补齐（含孤立种子、空署名、旧代次），不得借在线扫描/M3或发布事务补全库。旧进行中build即使manifest已封闭仍补登记新阶段；当前代次已由在线写者完成的跳过，发布前只检查缺口，缺口另开修复清单。0028不改变算法内容，既有完整ready不因新增marker触发全量重建；下一轮构建按新目标代次补齐。

启动仅登记目标，不等待整理；单maintenance worker持专用CATM选主锁，先搜索后艺人，短批CATP下重读/跳过已由实时写者完成的代次。固定发现清单加发布前缺口修复，不依赖UUID高水位遗漏新对象；批次提交即保留断点，每批释放gate并记录进度。发布前刷新收藏解析、验证完整性后原子改变状态与epoch。启动、播放、旧目录、group/track收藏及歌单继续可用。

写锁顺序：OPER幂等/必要旧operation锁 → CATP → 发行UUID序 → 组UUID序 → 艺人/名字/派生 → 本人收藏state。扫描终态先CATP再scan_run；不在gate内反向拿旧operation锁。扫描只写事实与派生。遇到待升级的 V1 键时可在同一 CATP 事务内完成上文的自动路由转换，自动重定向的写入者为空。扫描保留所有人工绑定、作用域覆盖、主名、重定向写入者、候选忽略及 edit_revision。

### 有界回填的实现与验证约束

有效署名按本批发行级与轨级两条互斥入口读取，不能跨表OR后才过滤全库。名字只在本次原文集合按256项预取，未命中仍走原ensure创建；哈希只定位、完整键与原文不等必须失败并回滚，不能缓存全库或截断第257项。主名计票可用全部轨subject/name去重票减非present票，但必须丢弃零票，与原present计票等价；作用域别名沿覆盖索引按name_id严格递增枚举到耗尽，不设名字候选上限。主名与搜索名字共用完整归属读取，同事务批量写profile/搜索/代次。

串行prepared计划也需取证，不能只用新连接的custom计划证明热门性能。主名按本批身份轨级署名作4097行策略探测：不超过4096沿稀疏关联，超过时先MATERIALIZED非present轨集合避免generic逐署名探测tracks；探测只选择等价SQL，不限制完整计票、别名或输出。4097是符合条件行的消费界限，不是物理扫描上限；密集分支可能读取全tracks过滤非present，成本必须计入CATP，不能称无全库读取。不得用planner/JIT开关强制计划。密集轨票按身份LATERAL完整聚合，避免低可见页时将整批热门署名合并外部排序；入口必须先按数据库uuid类型DISTINCT，不能用文本去重替代旧ANY的集合语义。回归用独立热门身份触发dense，再以同一目标的发行票与轨票竞争证明混合大小写ID不重复乘轨票；仅对纯轨名字比较不足以抓住同比翻倍。扫描显示署名仅在实际变化时按128项批量更新，再经searchindex.RefreshTracks同事务刷新；未变化轨不得推进搜索revision。

`artistgraph.ArtistInputNameCost(raw string) int`提供原始输入的保守名字成本（拆分数量至少1），仅供调度；maintenance不得直接导入metadata或复制拆分规则。发行批在CATP内读当前marker后，按待办UUID连续前缀估计本批输入：起步10轨/64名字，最多50轨/256名字，并与发行数自适应并用；missing轨计入，按当前发行/轨索引入口查询，不依赖未生成effective。已完成项不消耗刷新预算；首个超预算subject仍完整执行，不能饿死或标假完成。估计提前结束必须标不完整，不能用估计代替真实graph/marker；估计或刷新失败整批回滚。profile阶段独立，批间释放gate后与搜索worker共用自适应让出：正的整批实测耗时小于200ms时取十分之一、最低10ms；无有效耗时或至少200ms时保守50ms。耗时含取锁等待和COMMIT，长批/争用因此仍多让出；context可中止等待。日志yield_ms是计划值（yield_status=planned），不是实测等待或CATP持有。该调度不是保证200ms的数学上限，超大完整subject及COMMIT尖峰必须计入整轮分布和最大值归因，历史I8按完整分布判定而非单次尖峰中断；用户I9已接受该轮回填结果，不再测量或优化回填。

必需回归：跨256项预取/新名字/全文哈希不一致/回滚；超过256个作用域别名不截断；全missing零票回退、跨角色一票、人工主名/seed/redirect/被M3遮盖的新身份；真实输入估计/连续前缀/超大missing主体完整/零署名续跑/估计SQL失败不提交进度。性能证据必须区分诊断集合预置与空投影生产回填，同SQL有无索引对照、索引大小和写放大不得隐去。

### REST

所有GET先鉴权与参数校验。`GET /artists`：q≤200字节，initial=A–Z/kana/#，role九项白名单（release_artist、album_artist及下列七种曲目角色），sort=name/album_count，分页1/50、最大100。只列有present参与且未重定向的身份。`role=album_artist`匹配发行级release_artist或album_artist任一；`role=release_artist`仍只匹配本身，DTO同词表。名字按首字母分组、有效名列表键的 C 顺序、ID；专辑数排序不分组。列表键由 catalog_list_sort_key 去标点、折叠变音和大小写、压空白，并把词首英文 The 移到末尾。artist_profiles.list_sort_key 供列表与首字母使用，sort_key 仍供搜索。改名或撤销时刷新两键。首字母采用固定Unicode17 Unihan kMandarin首音表，不扩为拼音搜索。

`ArtistSummary={id,name,initial_group,album_count,track_count,roles,available,image}`，数字为全角色去重可见group/present轨数，role筛选只筛身份。发行级署名的曲目参与取其全部轨。摘要读取先按身份/来源去重，再将发行级展开的present轨与轨级present轨取完整并集，按当前归组计数；九项角色分别做present存在性判断，避免先物化“角色×曲目”再重复去重。不能由去重轨集合丢弃角色，也不缓存可能过期的参与数；详情含missing参与明细仍用原完整参与关系。

- `GET /artists/{id}`：artist/revision/name_source/names/names_pagination/role_counts/redirect_artist_id；首批20名字；旧重定向ID仍200，保留安全摘要，子路由解析canonical；空身份available=false而不是404。
- `/names` 分页返回 `{id,key_id,name,is_display_name,origin}`。署名行的 `key_id` 是拆分所用的名字键。手动别名行的 `origin="manual"`、`key_id=null`，`id` 是删除接口所用的别名 ID。详情的首批 `names` 采用同一结构。与有效主名文字相等的行标记 `is_display_name=true`。
- `GET /api/v1/artists/{id}/albums` 调用 `ListArtistAlbums`。省略 `participation` 时返回任一可见版本有该艺人有效 `album_artist` 署名的组，响应省略 `roles`。`participation=any` 返回所有角色的 present 参与组，附非空的九项词表 `roles`。`participation=appears_on` 从 `any` 集合排除默认模式的组，沿用 `any` 的 `roles` 和 `credited_release_id`。
- 三种模式均按组去重，代表版本按全组规则确定。`q` 按组内任一可见版本的有效专辑标题作 ILIKE 字面包含，转义 %/_/~，代表版本、署名版本与排序沿用同一规则。分页默认 50、最大 100。空、未知或重复 `participation` 返回 400 `invalid_artist_participation`，非法或重复 `q` 返回 400 `invalid_query`。
- `/tracks`：track_artist/lyricist/composer/arranger/conductor/performer/producer必填角色，含missing；发行标题、发行ID、碟/轨序、轨ID稳定排序。
- `/queue`：order=album/random，random要求UUID seed；所有角色轨并集去重，present优先筛选，随机 `md5(seed||':'||track_id)` 全体排序后LIMIT10000，不能先限再随机。完整摘要同快照每1000一批，精确total/missing_total/returned、limit/truncated，格式支持由前端判断。

`ArtistRef={artist_id,name,display_name}`，`name` 与 `display_name` 均为有效主名，每个引用数组按身份保留首次出现的一项。发行的两个艺人字段以 ` / ` 连接对应主名。曲目和角色署名在原文中从长到短匹配姓名并替换，保留连接词，如 `A feat. B`。同一身份的两段原文可以显示为 `X feat. X`，对应链接数组只有一项。有写法匹配不到或曲目艺人来自路径推断时，以 ` / ` 连接主名。空引用数组保留有效字段原文。读取时生效，字段层、核对依据、编辑框与歌词精确匹配沿用各自原有取值。

ReleaseSummary加artist_refs/album_artist_refs，ReleaseTrack/TrackSummary及每条credit加artist_refs，数组必传、最多100。所有共享摘要须在同一SQL/只读快照里判断ready并读取refs；未就绪返回[]，不读半图。`releasesql.ArtistRefsReady`的目标/已发布规范化版本须取`textnorm.Version`，目标/已发布投影版本须取`artistgraph.Version`，不得硬编码协议版本。catalog延迟敏感只读入口复用readWithLocalJITOff，事务后恢复的集成测试不可省。

作词、作曲、编曲、指挥、演奏和制作署名以字段原文定位角色，再将该处 `credit.name` 和 `artist_refs[].name` 换成主名。曲目级引用从同曲目同角色的有效署名取值，发行级引用汇总该发行现存曲目的同角色有效署名。有效姓名必须等于原文，或等于 `metadata.RoleCreditJoins(name, true)` 边界间的连续片段。保留片段内部连接词，例如 `A & B and C` 可匹配 `A & B` 和 `C`，引用按片段在原文中首次匹配的位置排列。原文为 `B, C` 的署名只与对应片段匹配，同轨同角色的另一条署名 `A` 不进入该组引用。发行内同名不同身份分别保留。读取时以同一快照取得原文、就绪状态和有效署名，超过 100 个匹配引用时返回读取错误。

- 管理员 `GET /api/v1/artist-candidates` 支持 `kind=name|same_external|identity`（省略取 `name`），分页默认 50、上限 100。响应含 `items`、`pagination`、`summary={name,same_external,identity}`，三个计数均为待处理数。当前页与计数来自同一只读快照。空、未知或重复类别、非法或重复 `ignored`、新类别搭配 `ignored=true` 返回 400 `invalid_filter`。
- `name` 每项加 `kind="name"`。待处理与已忽略按艺人对分组，每 100 个名字键对一块。已忽略列表按组内最新忽略时间降序，再按证据数降序。已忽略项带 `ignored:{at,operation_id,by}`，取当前分块最近的忽略操作，时间相同取 UUID 升序。`by` 见[待处理合同](./inbox-contracts.md)。已合并的组合隐藏，同组部分忽略可同时出现在两张列表。恢复时向原忽略接口提交 `ignored:false`。
- `same_external` 的每项是 `{kind,key_pairs:[],same_external:{external_id,artists:[ArtistSummary,ArtistSummary],blocked}}`。同一编号下按两个不同的可见规范身份配对，含重定向来源的对应。名字对已有忽略或艺人对已有合并抑制时跳过该对；外部编号、双方 ID 升序分页。只为当前页核对自动合并证据、分开决定、并列署名及范围预算。`blocked` 为 `{code,message}`，码为 `no_strong_evidence`、`manual_structure` 或 `artist_scope_too_large`；目前满足规则时为 null。
- 同一外部艺人复用人工合并和 `POST /artists/{id}/candidate-ignore`。忽略时传当前双方版本号、`other_artist_id`、本项 `external_id`、`key_pairs:[]`、`ignored:true`。执行器在目录锁内重新验证该组合，写入现有 `artist_merge` 艺人对抑制。按该次操作撤销时只移除该操作写入的标记。其他操作已清除标记时无法再撤销。名字候选继续传非空键对。
- `identity` 每项为 `{kind:"identity",key_pairs:[],identity:{...}}`。内层 `kind=resolve_artist_identity` 给出 `exception_id,artist:{id,name},source,external_id,note,citations:[{url,title}]`，选取仍可见的艺人的 open 建议；沿用管理员例外 accept/decline 接口。`kind=verify_artist_credit|verify_artist_merge` 给出 `pending_item_id,state:undetermined|shelved,artists:[{id,name}],release:{id,group_id,title}`。按待定项和当前可见目标读取，按建议创建或待定项更新时间降序、标识降序排列。

### 艺人图片与简介

列表、搜索、收藏、治理候选等返回的 `ArtistSummary` 均有 `image: string | null`，有值时为内容寻址图片资源 ID。使用 `GET /api/v1/artworks/{id}` 读取。详情的 `artist.image` 与顶层 `image.resource` 指向同一张图。

| 详情字段 | 返回值 |
| --- | --- |
| `image` | 缺失时为 null。有图时返回 `{resource, source, source_url, author, license, license_url, citations}`。来源为 `manual`、`fanarttv`、`theaudiodb`、`commons`、`plugin:<id>` 或 `web_search`。 |
| `bio` | 缺失时为 null。有简介时返回 `{text, lang, source, source_url, license, license_url, citations}`。语言为 `zh` 或 `en`。来源为 `manual`、`wikipedia`、`theaudiodb`、`plugin:<id>` 或 `web_search`。 |
| `links` | 固定返回对象 `{musicbrainz, wikidata}`。值分别为艺人 MBID 和 Q 号，缺少对应的来源返回 null。 |

简介先按请求语言选取，家族内没有该语言时回退另一种。图片和同一语言的简介先取家族内的人工资料，再取自动资料。自动资料先按有许可来源、插件、网络搜索降序排列。同级优先取有效身份，再取最近并入方，同一合并时刻按艺人 ID 升序。两种外部对应各自依同样的身份顺序取值。旧 ID 的详情保留自身摘要和 `redirect_artist_id`，资料及对应解析到有效身份。艺人的全部曲目暂时缺失时仍可读取资料。

`citations` 始终是数组。网络搜索资料返回 1 至 5 个 `{url,title}` 网页引用，标题为至多 500 个 UTF-16 码元的纯文本，允许空串。其他来源返回 `[]`。管理员可通过 `GET /api/v1/artists/{id}/web-search` 查看手动查找的 `configured/can_start/can_stop`、队列位置 `queue`、本项用量 `usage` 和待确认候选。单艺人 POST 返回 202，全量队列使用 `/api/v1/admin/curation/artist-web-search`。候选用原有例外 accept/decline 处理，候选引用保留网址并返回空字符串标题，成员请求返回 403。

人工图片的 `source_url`、`author`、`license`、`license_url` 均为 null，人工简介的 `source_url`、`license`、`license_url` 均为 null。自动资料带来源页面链接，署名和许可等可选字段有值时为字符串。拆分艺人时，人工和自动资料以及艺人外部对应都保留在写入时的有效身份上。

### 管理员写入资料与对应

以下接口均以 `/api/v1/artists/{id}/` 为前缀，要求同源管理员会话。四个写接口要求 `Idempotency-Key`，并通过 `expected_revision` 校验有效身份详情的 `revision`。版本变化返回 409 `revision_conflict`。请求的艺人 ID 已被并入时，成功响应的 `artist_id` 为有效身份。四种写入成功返回 HTTP 200 及 `{operation_id, artist_id, revision}`，其中 `revision` 为处理后的人工版本。

| 方法与路径 | 输入 | 用途 |
| --- | --- | --- |
| `PUT image` | multipart 的文本字段 `expected_revision` 为整数，唯一文件字段 `image` 为 JPEG、PNG 或 WebP，最多 16 MiB | 设置或替换人工图片。 |
| `GET bio?lang=zh\|en` | 只取指定语言，按详情的家族排序 | 200 `{"bio":对象或null}`，没有时不回退。语言缺失或无效返回 400 `invalid_input`，成员返回 403，艺人不存在时与详情相同。 |
| `PUT bio` | JSON `{expected_revision, text, lang}`，正文去首尾空白后为 1–4000 个 Unicode 码点，`lang` 为 `zh` 或 `en` | 仅替换指定语言的人工简介，撤销也只恢复该语言的旧快照。 |
| `POST media/reject` | JSON `{expected_revision, field, lang}`，`bio` 必须传 `zh` 或 `en`，`image` 禁止传 `lang`，否则 400 `invalid_input` | 标记该语言当前显示的简介或当前图片不对。回执另带 `layer`，值为 `manual` 或 `auto`。 |
| `POST link-preview` | JSON `{url}`，值为 MusicBrainz 艺人链接、裸 MBID、Wikidata 条目链接或裸 Q 号 | 预览确认所需的条目及名字匹配信息，无需幂等键。 |
| `PUT links` | JSON `{expected_revision, source, external_id}`，`source` 为 `musicbrainz` 或 `wikidata`，`external_id` 为该源条目标识 | 确认该艺人的外部对应。 |

预览成功返回 HTTP 200。对象中的 `source`、`external_id` 和 `name` 为字符串，`description` 为短语或 null，`musicbrainz` 为 MBID 或 null，`wikidata` 为 Q 号或 null，`name_matches` 为布尔值，表示条目名或别名与本地姓名归一化后相同。无效输入返回 400 `invalid_input`，条目不存在返回 404 `not_found`，来源关闭或不可用返回 409 `source_inactive`。

图片文件的格式或尺寸无效返回 400 `invalid_input`，文件超过 16 MiB 或 multipart 请求超过 17 MiB 返回 413 `invalid_input`。

## 4. 治理与错误矩阵

艺人身份操作包括 artist_merge、artist_split、artist_rename、artist_candidate_ignore、artist_alias_add 和 artist_alias_remove；全部接 operations.Run，target_type=artist。双方revision、幂等指纹与scope basis须在CATP后重检；100000轨预算与预览计数均取发行级署名展开全部轨、轨级署名的去重并集（含missing），不能只数非空track_id；重放已有成功回执先于准备态判断。按专辑拆分保存发行快照+既有track覆盖，未来同发行新轨跟随，新入组版本不跟随；restore只恢复当前redirect到本人的旧ID。

- 管理员以 `Idempotency-Key` 请求 `POST /api/v1/artists/{id}/aliases`，正文为 `{expected_revision,name}`。先按 `NormalizeArtistName` 规范输入，与本人或合并来源已有写法相同返回 409 `alias_exists`。其他身份可以有同名别名。
- `DELETE /api/v1/artists/{id}/aliases/{alias_id}` 的正文为 `{expected_revision}`。请求的别名与当前有效主名相同返回 409 `alias_in_use`，别名不属于此身份或 ID 指向文件写法返回 404 `alias_not_found`。
- 增删均在目录锁和艺人行锁内核对版本，成功返回 200 `{operation_id,artist_id,revision,alias_id,name}`，同事务递增艺人版本、刷新搜索并记录 `changes={kind,name}`。工具为 `api_add_artist_alias` 和 `api_remove_artist_alias`。
- `PATCH /api/v1/artists/{id}/name` 沿用 `{expected_revision,mode,name?}`。设定列表外的名字时，在同一个改名操作中添加别名。恢复自动时省略 `name`。响应仍含 `operation_id,artist_id,revision,display_name,name_source`，记录仍使用 `changes={kind:"artist_rename",from:{name,source},to:{name,source}}`。

`operations_artist_targets` 保存主/次艺人目标，GET operations新增artist_id，与release/group取并集再分页。记录显式artist nullable，坏state只使changes=null，不能拖垮整页；旧类型撤销不变。

| 情况 | HTTP/code |
| --- | --- |
| 未登录/普通成员治理 | 401 unauthorized / 403 forbidden |
| 已登录艺人读取、候选、split-preview未ready | 503 artist_catalog_preparing，Retry-After:3 |
| 新治理及艺人收藏写未ready | 409 artist_catalog_not_ready |
| 新显示名空/控制字符/超限 | 400 invalid_artist_name |
| 同ID合并/重定向ID提交 | 409 same_artist / artist_redirected |
| revision / 幂等异义 / scope依据变动 | 409 revision_conflict / idempotency_conflict / artist_scope_changed |
| 超100000轨、1000名字键、10000显式覆盖 | 409 artist_scope_too_large，整个事务回滚 |
| 无变化/撤销拆分或撤销记录 | 400 no_changes / 409 not_revertible |
| 撤销遇到后续修改或历史状态损坏 / 重复撤销 | 409 revert_conflict / already_reverted |
| 候选`ignored`不是true/false或重复 | 400 invalid_filter |
| 真实依赖失败 | 安全503 database_unavailable，不混淆整理专码 |

### 艺人撤销

`ArtistOperations(g *ArtistGovernance, s ArtistSuppressionWriter)` 注册上述六种操作。合并、改名、增删别名与忽略候选沿用 `POST /api/v1/operations/{id}/revert`。目录就绪即可处理缺失艺人。拆分保持不可撤销，需要时可以重新合并。

- 合并恢复每条名字绑定的原归属和原操作，原来无行的键回到初始路由。按发行或曲目及名字键恢复作用域覆盖，同时恢复来源艺人和被扁平化身份的原重定向及其操作 ID。来源与目标各递增一次版本，在同一事务内刷新受影响发行的署名、艺人资料、搜索名和按原锚点解析的收藏。
- 撤销添加别名时核对写入者与行快照，再删除该行。撤销删除时，原行及同一归属下的同名别名须仍然缺失，恢复其原 ID、归属、写入者与创建时间。两者均受后续生效操作限制。
- 改名撤销时一并移除该操作补建的别名，并恢复原 `display_name` 和 `name_operation_id`，递增版本并刷新署名和艺人资料。恢复自动名称时显示当前派生名。合并和改名撤销后清除四列意图均空的覆盖行。
- 忽略和恢复提示均可撤销，仅对该操作实际改变的名字键对删除新行或重插带原操作 ID 的忽略行，两位艺人的版本各递增一次。
- 列表与执行器核对写过的意图及写入者，合并还要求目标仍未重定向。按 `operations_artist_targets` 检查全部涉及的身份，只要有按 `(created_at,id)` 排在其后的生效操作就拒绝。排除撤销和已撤销记录。A→B 后又 B→C 时，先撤 B→C 再撤 A→B，两次撤销各自递增版本。
- 撤销记录保存写回前和刷新后重读的快照，两边保留原 `changes` 和原操作类型，按全部涉及艺人可查。来源为 `curation` 的合并撤销在同一事务写 `artist_merge` 标记，目标为两个 ID 中较小者，值为另一位的 `{artist_id,name}`。标记写入失败则全部回滚。

| 必需测试 | 断言 |
| --- | --- |
| `TestPostgreSQLArtistMergeRevertRestoresIntent`、`TestPostgreSQLArtistMergeRevertAfterRescan` | 原有及隐式绑定、发行与曲目作用域、扁平化身份与写入者、署名、主名、搜索名、收藏解析和合并来源逐项恢复；重扫新轨随路由恢复 |
| `TestPostgreSQLArtistMergeRevertChainReverseOrder`、`TestPostgreSQLArtistMergeRevertBlockedByLaterDecision`、`TestPostgreSQLArtistRenameRevertChain`、`TestPostgreSQLArtistCandidateIgnoreRevertMixedPairs` | 倒序撤销、后续决定冲突、原显示名及写入者、仅恢复实际改动的忽略对 |
| `TestPostgreSQLArtistRevertDescribeMatchesExecutor`、`TestPostgreSQLArtistRevertConcurrent`、`TestPostgreSQLArtistRevertCatalogNotReady`、`TestArtistSplitNeverReverts` | 列表和执行一致、并发只生效一次、目录状态和拆分限制 |
| `TestPostgreSQLMigrationRollbackRoundTrip`（0066）、`TestPostgreSQLArtistRevertUsesInsertOrder` | 升级与回退的操作时间默认值；事务开始顺序倒置时仍拦截后续决定 |
| `TestStewardArtistToolRevertibility`、`TestPostgreSQLStewardC6ArtistTools`、`TestPostgreSQLStewardReviewArtistTools`、`TestReviewPolicyRulesMatchSpec` | 管家工具登记、对话审查及艺人证据、操作列表撤销、策略文本同步 |

## 5. 基准与反例

- 周杰伦/周杰倫同规范化键；Jay Chou是明确种子别名，管理员拆开后扫描不重种。
- 同名两人按专辑拆开，已选轨移至另一发行仍按track覆盖；以后新入组版本不自动跟随。
- 缺失/不可用艺人保留身份和本人收藏；恢复旧ID后原收藏重新分开。
- 真实标签叫“未知艺术家”是署名；只有inferred或旧证据不足的占位不建人，不能字符串全局黑名单。

## 6. 必需验证

治理幂等/双方revision/冲突/全事务回滚/拆分不可撤销；重扫前后四意图表与revision快照；按专辑作用域、移动、未来新轨/新版本；候选仅两信号、忽略名字键对长期有效；整理期间503/409且播放旧能力可用；回填中断重启、实时写先后交错与原子发布；ready后M3遮盖的新scan身份仍有空profile/搜索名字/本代marker且不捎带无关身份；合并双方收藏去重/取消/恢复旧ID；已忽略候选的列出、恢复、合并后两边都不出现、最近忽略在前与分页（`ArtistIgnoredCandidates*`）；真实handler样本（含`governance/artist-candidates-ignored`、`-ignored-empty`、`artists/errors/invalid-candidate-filter`）；队列10001先全量随机再限10000。

搜索规模保留100000present+10000missing、10000发行/约8000组、至少20000艺人、2艺人/4credit、20%别名、50000轨倾斜。2026-11-05用户I9/I10取代历史性能门槛：回填以I8正式运行结果判定达标，不再测量或优化；前台仅“周杰伦”“周杰倫”的建议与三栏首屏各5次预热/30次测量，p95≤1秒。单字、深页及10000首队列等只照实记录。保留同一规模夹具供失败定位和仅热门词复测，不以缩小规模或截断候选提速；原始证据仓外。历史300/1000ms、36分钟、CATP p95/p99及前台回填数字保留历史报告，不再作为本轮门槛。正确性、不跳对象、不提前发布及ready/播放可用合同不变，详见S设计§15.2b I9/I10。

## 7. 错误与正确

错误：单曲扫描捎带两万孤立profile，使在线写者持CATP阻塞M3与worker；先分页收藏再去重；改名把同键别人归属抢来；后台读旧值后无锁覆盖；先成功提交治理再异步刷新收藏。

正确：在线只刷新旧/新有效关联及本次facts新建身份，历史孤立身份由独立有界后台清单处理；personal聚合resolved_artist_id/MAX(created_at)后精确分页；显示名仅覆盖标题；CATP内重读当前事实；同事务调用收藏owner端口并一起提交或一起回滚。


## 8. 实施裁决 I1 / I4：管理员恢复来源与成员批量摘要

依据S设计§15.2a。`GET /artists/{id}/merged-sources`仅管理员可读，返回`{items:[{artist_id,name,revision,name_key_ids,operation_id,merged_at}]}`。只列当前直接重定向到本人、按§7.3可恢复的旧身份；从明确merge持久快照追踪该身份最近一次主动合并，不解析changes显示文本。链式合并回溯属于该身份的旧redirect operation；恢复后再次合并只用新事件。名字键为那次移入的binding/assignment键且当前全局canonical仍为本人，空时必须`[]`；不借历史scope抢回第三人的键。读不写意图、revision或操作记录。HTTP未登录401、普通成员403，参数/未知ID按艺人读取约定，未ready为503 `artist_catalog_preparing`。

治理只读入口`governance.ReadArtistMergedSources(ctx, database catalog.ReadTransactionBeginner, artistID)`经`catalog.ReadWithLocalJITOff`公开适配复用同一私有只读RR helper；事务内off/提交后恢复和失败回滚仍须测试，不复制另一套JIT策略。

`POST /tracks/summaries`是成员可读的POST查询，强制同源；`{track_ids:[UUID...]}`逐项校验、规范小写后按首次出现去重，1–1000个。空/null/无效UUID/超限为400 `invalid_input`，无Origin/跨源403、有效同源未登录401。响应`{items:[TrackSummary]}`按首次输入顺序，未知省略、missing仍返回`present=false`。复用`LoadTrackSummaries`安全字段及artist_refs；艺人preparing时refs为[]而不是整请求503。坏目录投影或真实依赖失败安全503，不暴露SQL/路径。详情见catalog-summary-contracts。

必需断言：真实merge→chain→restore→remerge历史选择及空键；普通成员不能读取恢复来源；any专辑组跨角色去重、q仅专辑名且字面转义、默认响应不新增roles；album_artist角色筛选并集与release_artist精确；1000/1001、重复UUID/顺序/unknown/missing、same-origin、整理期refs；真实handler样本的独立`artists/adjudication`所有权，不能被旧recorder删除。

`appears_on` 的验证涵盖仅有曲目署名的组、组内另一可见版本有 `album_artist` 署名的组，以及只有缺失版本有 `album_artist` 署名的组。前后两种返回，中间一种排除。以整组为单位先做差集再计数和分页，并对照 `any` 核对保留组的 `roles`、`credited_release_id`、`q` 与排序。HTTP 验证合法值和非法值的响应。

反例：前端按操作记录文本猜可恢复者、把q命中曲目当专辑名、先LIMIT再去重、逐发行读队列摘要。正确：后端明确恢复来源、同快照按组筛选/计数/分页、单批安全摘要与首次输入顺序。


## 9. 重复艺人规则（投影版本2，0031）

### 1. 范围与触发

修改候选生成、读取、忽略或迁移时适用。`artistgraph`拥有括号解析与刷新，`governance`拥有候选读取；删除`same_track_role`，保留`album_track_one_to_one`。

### 2. 签名与存储

- `bracketAliases(normalizedKey string) []alias`返回`text/part`，`part=outer|inner`；`refreshAliasSignals(ctx,tx,ids)`在现有CATP事务内运行。
- 0031新建`artist_alias_signals`，以`left_key_id,right_key_id,release_id,alias_release_id`唯一；键对按UUID升序，`bracket_key_id`必须是其中一端。两发行外键均`ON DELETE CASCADE`，各有索引；名字键有`normalized_key LIKE '%)'`部分索引。
- 旧表CHECK名为`artist_candidate_signals_kind_check`，已在隔离测试库应用0001–0030后用`\d artist_candidate_signals`确认。

### 3. 合同

规范化键须以`)`结尾、仅一对括号且不在开头；内外去空白后非空且不同。排除词集中在`bracket.go`，并复用乐器表排除中英文乐器写法：合作前缀含`cv`，拉丁版本词按整词、中文版本词按包含匹配；纯数字/标点/空白与解析后不是单一名字的内容不产生别名。别名再经`textnorm.Text`，哈希定位后核对完整键。

刷新删除任一端发行在本批内的别名信号，再按有效署名的名字键/发行汇总最小原写法，重建至少一端在本批内的发行组合。曲目署名须present，发行署名须该发行有present曲目；不依赖扫描先后。

两个候选列表均UNION两张信号表。两端发行都须有present曲目，且两键在任一端存在发行级或present轨级人工覆盖时保守隐藏。按解析后的艺人排除任何present曲目上同身份共同署名；不同身份或仅发行级共同署名不排除。忽略执行器的`resolved`不加共同署名排除，仍可恢复已隐藏的忽略记录。

一一对应信号按 UUID 排列名字键和写法，`role` 标明左侧是 `album_artist` 或 `track_artist`。候选读取按角色提供 `album_artist_name` 和 `track_artist_name`，与两位艺人的 ID 顺序无关。同一组先按理由去重，再取最多三个例子，证据总数保留所有出处。

`ArtistCandidateReason`新增可选`bracket_side=left|right`、`alias_part=inner|outer`，仅`bracket_alias`出现，无`track_id/role`。左右名字跟候选艺人对齐；`release_id`指带括号写法所在发行，`evidence_count`按两端发行组合计数。

### 4. 校验与错误矩阵

| 条件 | 结果 |
| --- | --- |
| 括号内容不符合规则或库中无独立别名键 | 不生成信号 |
| 哈希命中但全文不等 | 返回错误，调用方回滚 |
| 艺人投影版本不一致 | 现有维护入口重新整理，艺人读取暂503；播放不受影响 |

0031先删除旧信号再收窄CHECK，仅允许`album_track_one_to_one`，不改忽略表。回退删新索引/表、放宽CHECK；旧信号由旧版发现版本不一致后重建，不在回退SQL里复原。

### 5. 正确、基准与错误案例

正确：`杨璐（羊鹿鹿）`和另一发行的`羊鹿鹿`配对。基准：专辑与曲目单一艺人的一一对应仍可提示。错误：`甲 (cv. 乙)`、`甲 (Live)`或同曲同身份共同署名的两位艺人被提示。

### 6. 必需测试

`TestBracketAliases`覆盖设计的有效/无效输入与词表；DB验证须覆盖任一端刷新和missing后清理、同曲同身份排除/不同身份保留、忽略保持与恢复、`rollbackFixtures[31]`往返及真实handler样本。实施与测试分工时，不把未运行DB验证当作通过。

### 7. 错误与正确

错误：只刷新带括号端，或只检查两发行中任意一个有present曲目。正确：刷新与有效性判断都覆盖两端，缺失任一端时不保留候选。

返工根因是版本变更传播遗漏：图版本升到2，共享refs门禁仍认1，静态编译无法发现SQL中的数字失配。所有引用门禁必须使用共享版本权威；`TestArtistRefsReadyUsesCurrentVersions`逐项验证四个版本条件，`TestPackageDependencyDirections`约束无循环的包依赖。历史迁移保留原版本，不能为修复运行时门禁而篡改迁移。

## 程序识别规则 105

MusicBrainz 人数与扫描署名不同时，只有完整姓名与连接词拼接等于本地显示文字才拆分。release_match_credit_parts 保存角色、位置、局部原文、艺人编号、具体依据行和操作。扫描文字仍用于显示；依据撤销或原文变化会撤回对应的拆分。人工修正优先。

生效的 MusicBrainz 对应或合并来自身份模型时，艺人详情 links 和合并来源返回 judged_by_model 与 operation_id。程序与人工确立的身份仍按各自操作呈现。
