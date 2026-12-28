# 声音相似曲目合同

## 1. 范围与所有权

`backend/internal/similar` 提供声音索引、选曲和标签查询，供 REST、Subsonic、播放区自动续播、每日推荐与管家共用。`backend/internal/catalog/similar.go` 拥有目录查询与代表发行版口径，`backend/internal/app/{app,analysis}.go` 装配分析优先端口与续播适配器。向量与标签的生产和存储见[后台音频分析合同](./audio-analysis-contracts.md)。

## 2. 签名与索引

```go
func (s *Service) Query(ctx context.Context, start Start, count int) ([]string, error)
func (s *Service) WeightedTracks(ctx context.Context, tracks []WeightedTrack, exclude []string, count int) ([]string, error)
func (s *Service) SeededTracks(ctx context.Context, seeds []Seed, allow map[string]bool, exclude []string, count int) ([]string, int, error)
func (s *Service) TagMatches(ctx context.Context, conditions []TagCondition) ([]TagMatch, error)
func (s *Service) TagCounts(ctx context.Context, threshold float64) (map[string]int, error)
func (s *Service) WithBackground(lifecycle context.Context, dataDirectory string, logger *slog.Logger) *Service
func (s *Service) Run(ctx context.Context)
func (s *Service) Refresh(ctx context.Context) error
```

| 入口或数据 | 合同 |
| --- | --- |
| `Start` | 单起点用 `Kind`、`ID`，加权起点用 `Tracks`。`Allow` 为候选允许集合，`nil` 表示不限，空集合无候选。`Exclude` 是排除的曲目 ID，`OmitStart` 控制曲目起点是否占列表首位。Subsonic 可省 `Kind`，由目录按曲目、专辑组、艺人查找身份 |
| `WeightedTrack` | `ID string`、`Weight float64`。只用已入索引且权重为正的项 |
| `SimilarTracks` | 按曲目 ID 升序逐首给出每个专辑组当前代表发行版中在场、根目录启用的曲目及其主艺人、标题、分析时间与行版本，向量须为当前模型、快照匹配、状态 `done`。使用 `browseReleases` 的代表版口径，见[默认版本合同](./default-version-contracts.md)。给出曲目 ID 时只为这些曲目所在的专辑组选代表版，条件不变 |
| `SimilarVectorVersions` | 按曲目 ID 升序给出当前模型全部成功向量的分析时间与行版本，不核对成员资格 |
| `ReadSimilarVectors` | 按曲目 ID 流式读取向量，只为新增、变了且索引文件里没有的曲目调用。标签仅在 `tags_version` 为当前值时返回，旧版本或缺少标签的成功行仍可参与向量查询 |
| `SimilarRevision` | 读取 `catalog_read_versions` 的 `catalog` 与 `sonic` 两个版本，随目录写入、分析写入一同提交。`library_roots` 的变化记在 `sonic`，所以刷新时另比对启用中的根目录集合（`SimilarActiveRoots`） |
| `SimilarPriorityTracks` | 从起点自身的专辑组，或该艺人的 `track_artist` 署名出发，只为涉及的专辑组选代表版，不展开全库 |
| 索引项 | 曲目 ID、专辑组 ID、主艺人键、规范化标题、分析版本、1280 维 `int8` 向量及逆范数，可附当前版本的 505 个 `uint8` 标签值。每个向量按自身最大绝对值缩放至 ±127，用 int32 点积乘两端逆范数计算余弦 |

主艺人取已就绪的有效 `track_artist` 署名首项（按位置及艺人 ID 排序），缺少时用 `name:` 加小写有效曲目艺人名作为内部键。标题先折叠全半角，再做 NFC、小写和空白折叠，保留标点及版本名。实现见 `backend/internal/catalog/similar.go` 和 `backend/internal/similar/{service,index}.go`。

### 存放

- `Index` 发布后只读，各项元数据是按曲目 ID 升序的连续数组，专辑组与艺人键换成编号，按 ID 二分查找。堆里只留元数据，每首约 100 字节，240 万首约 0.25 GB，刷新时新旧两版并存。
- 向量与标签在 `<DATA_DIR>/cache/similar/` 的一个文件里，依次是头部、全部键（ID、分析版本、逆范数）、全部向量、全部标签，各段定长、按曲目 ID 升序，用 `ReadAt` 按块读取，只占系统页缓存。选曲不读标签段。每首 1825 字节，240 万首约 4.4 GB，重写期间新旧两份并存。
- 文件是派生缓存，可随时删除，不进备份。文件名含格式版本、模型、维度与标签版本，任一变化都换名，旧文件在打开时清理。头部、文件大小或键的校验和不符时丢弃重建；查询中读出错时标记损坏，重建后重查一次；每日推荐经 `WithRecommendationIndex` 走同一条规则。
- 文件之后新增或变化的向量留在进程内（`delta`）。还没有文件，或进程内超过 max(5 万首, 文件记录数的 10%) 时，刷新直接写出新文件：写临时文件、fsync、改名，向量边读库边落盘，不在内存里攒齐。旧文件由在途查询继续读，没有索引引用后由运行时回收时关闭句柄。
- 目录写不进去时记一次 `similar.index.cache_unwritable`，进程内不再重试，向量全部留在内存，功能不变。

### 装入与刷新

- 还没有索引时，查询等待一次装入，同时到达的请求共用。装入使用服务的生命周期，不因某个请求断开而作废；失败时向等待的请求返回错误。文件仍有效时只重读元数据，不从数据库读向量。
- 已有索引时，查询直接使用当前索引并唤醒 `Run`，不等待刷新，因此结果可能滞后一个刷新间隔。两次刷新至少相隔 max(30 秒, 上次耗时的 5 倍)；间隔内的变化到点后补刷，版本没变时只查一次版本。没有查询就不刷新。
- `catalog` 版本或启用中的根目录变化时重读全部成员的元数据，与文件的键归并。只有分析结果变化时改为比对向量版本，只对变化的曲目查成员资格、元数据与向量。有向量但不是成员的曲目会记住版本，目录未变时不重复核对。
- 刷新失败记 `similar.index.refresh_failed` 并保留现有索引。`Run` 随生命周期退出，返回时没有仍在进行的装入，停机等待并入 `App.WaitForScanScheduler`。
- 结果可能含刚移除的曲目。REST、Subsonic 与管家工具展开摘要时丢弃，自动续播在 `app.zoneAutoplay` 过滤（播放区入队遇到不存在的曲目会整批拒绝），每日推荐在保存事务里过滤。
- `Refresh` 立即核对一次，供每日推荐的后台调度在生成前调用。

## 3. 起点、配额与消费方

| 起点 | 起点向量 | 结果约束 |
| --- | --- | --- |
| 曲目 | 索引内对应向量 | REST 把起点放第一位，并计入数量与配额。Subsonic 省略起点，两者均排除与起点同主艺人、同规范化标题的曲目 |
| 专辑 | 该专辑组代表版中已有向量的曲目等权合成 | 排除起点专辑组 |
| 艺人 | 以该艺人为主艺人的已索引曲目等权合成 | 本人最多 10 首 |
| 加权曲目 | 按调用方权重合成已有向量 | 排除 `exclude` 中的曲目 ID |

合成时以各量化向量的单位方向做加权和，再对和量化。候选按余弦降序排，同分按曲目 ID。依次选入满足同歌去重（主艺人键加规范化标题）、每专辑组最多 2 首、每艺人最多 4 首（艺人起点本人 10 首）的前 `3 × count` 个候选。按余弦加权无放回抽取所需数量，抽中后保持排名顺序。最低余弦为负时整体平移权重，剩余权重全为零时等概率抽样。候选不足时按实际数量返回。

点积按 `GOMAXPROCS` 分块并行，协程在查询返回前全部结束。`Ranking` 用堆逐名取出候选，边取边去重和计配额，只为取到的名次付排序代价，次序与整表排序逐位一致。

- 起点存在而索引没有可用向量时，`Query` 返回 `ErrPending` 并调用 `AnalysisWorker.Prioritize`。曲目传本身，专辑与艺人取各自最多 50 首在场、根目录启用的代表版曲目。专辑或艺人有一首向量即可查询。起点身份不存在或与指定类型不符时返回 `ErrNotFound`。
- `WeightedTracks` 供自动续播调用。没有可用起点向量时将传入起点 ID 交给同一优先队列并返回 `ErrPending`。缺少分析优先端口时返回 `ErrUnavailable`。 `app.zoneAutoplay` 将这两个状态映射成空结果，由播放区结束本次尝试。

### 多种子相似

`SeededTracks` 供成员工具 `similar_tracks` 调用。每个 `Seed` 指定 `track`、`album`（专辑组）或 `artist`，省略权重按 1。各自生成同上表的起点向量，按正权重合成。任一种子不存在或类型不符返回 `ErrNotFound`，没有可用向量返回 `ErrPending`，缺少分析优先端口返回 `ErrUnavailable`。待分析的种子不会走 `Query` 的优先调度分支。

候选先套用 `allow`、`exclude`，并排除种子曲目和种子专辑组内曲目，再用相同的相似度抽样与去重配额。单曲种子还排除同主艺人同规范化标题的曲目。仅单艺人种子的本人配额为 10 首，多个种子用普通每艺人 4 首的配额。第二个返回值是应用集合与 ID／专辑组排除后、标题去重和配额抽样前的候选数。

### 标签查询

- 阈值及结果按索引中的 `uint8 / 255` 分数比较和输出。只查询有当前版本标签的代表版索引曲目。`TagCounts` 使用 `>= threshold` 计数，范围 `[0,1]`，返回所有 505 个键（含零计数）。计数随索引缓存，换上新索引后重算。
- `TagMatches` 要求至少一个 `{Key, Min?, Max?}`，键必须由 `sonic.TagKeys()` 定义，至少一侧有效区间端点，均包含端点。所有条件同时命中才返回，按首项分数降序、同分按曲目 ID 升序，`Scores` 按请求条件顺序。键或区间非法返回 `ErrTagCondition`。
- 公布给调用者的标签词表、筛曲与多种子入参见[每日推荐与 AI 歌单合同](./recommendation-contracts.md#5-管家只读工具)。

## 4. REST 参数与错误

`GET /api/v1/similar` 需要登录。实现见 `backend/internal/similar/httpapi/similar.go`。

| 参数 | 取值 |
| --- | --- |
| `type` | 必填，单值 `track`、`album`、`artist` |
| `id` | 必填，单个 UUID（大小写统一为小写）。分别为曲目、专辑组、艺人 ID |
| `count` | 可省，默认 50，提供时是单个 1–100 的整数 |

| 状态 | 错误码或响应 | 条件 |
| --- | --- | --- |
| 200 | `{tracks: TrackSummary[]}` | 用 `catalog.LoadTrackSummaries` 展开并保持选曲顺序。仅返回仍在场的摘要，可为空列表 |
| 400 | `invalid_input` | 必填项缺失、重复、类型错误、非 UUID 或数量越界 |
| 401 | `unauthorized` | 未登录 |
| 404 | `not_found` | 找不到指定类型的起点 |
| 409 | `sonic_pending` | 起点尚无可用向量，已走优先调度分支 |
| 503 | `sonic_unavailable` | 声音分析不可用（`sonic_status` 不是 `enabled`，见[运行时设置](./audio-analysis-contracts.md#运行时设置)；暂停时仍可用） |
| 503 | `database_unavailable` | 索引、目录或摘要加载失败 |

## 5. Subsonic 与管家

| 接口或工具 | 调用与返回 |
| --- | --- |
| `getSimilarSongs` | 曲目、专辑组或艺人 UUID，返回 `similarSongs.song` |
| `getSimilarSongs2` | 艺人 UUID，返回 `similarSongs2.song` |
| `api_similar_tracks` | 管家管理员通过 `find_api` / `call_api` 发现与调用的只读具名接口工具。输入 `{type,id,count?}`，走同一 REST 处理器，返回 `{tracks}` 或保留接口错误码 |

两个 Subsonic 接口均以 `LoadBrowseTracks` 及 `ratedEntities` 复用歌曲、评分、收藏映射。 `count` 默认 50、上限 500，可为 0。缺 ID 或非法数量是参数错误。有 ID 但格式无效、查无起点、待分析或分析不可用时返回协议成功的空歌曲列表。待分析共用优先调度。实现见 `backend/internal/subsonic/httpapi/similar.go`，工具入口见 `backend/internal/steward/apitools/endpoints.go`。

## 6. 样本与验证

| 路径 | 核对内容 |
| --- | --- |
| `backend/internal/app/testdata/api-samples/similar/{tracks,pending,unavailable}.json` | REST 的 200、409、503 响应。前端契约测试 `frontend/src/test/api-contract.test.ts` 读取同批样本 |
| `backend/internal/app/testdata/api-samples/subsonic/similar-songs{,2}.json` | 两种 Subsonic 成功外壳与歌曲字段 |
| `backend/internal/similar/index_test.go` | 起点、配额、同歌去重、加权排除、固定随机源的抽样顺序、int8 前十名对照 |
| `backend/internal/app/similar_integration_test.go` | 代表版、同实例修订重载、优先回调、鉴权与错误码、REST 摘要、Subsonic 的 XML／JSON 和空列表 |
| `TestPostgreSQLSonicTagQueries`、`backend/internal/similar/seeds_test.go` | 当前标签版本、上下限和顺序、标签版本旧时向量仍可读、带候选和种子排除的多种子查询 |

## 7. 正确、基线与错误案例

- 正确。以专辑组 ID 查询，已有任一代表版曲目向量即可合成起点，返回其他专辑组的曲目。
- 基线。曲目起点请求 50 首，REST 以起点占首位，其余至多 49 首。Subsonic 省略起点，仍可返回至多 50 首。
- 错误做法是传单个发行版 ID 或 `type=release`。正确的专辑起点为 `type=album` 加专辑组 ID。
