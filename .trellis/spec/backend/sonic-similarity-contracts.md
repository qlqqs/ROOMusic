# 声音相似曲目合同

## 1. 范围与所有权

`backend/internal/similar` 提供进程内索引与选曲，供 REST、Subsonic 和播放区自动续播共用。 `backend/internal/catalog/similar.go` 拥有目录查询与代表发行版口径，`backend/internal/app/{app,analysis}.go` 装配分析优先端口与续播适配器。向量生产与存储见[后台音频分析合同](./audio-analysis-contracts.md)。

## 2. 签名与索引

```go
func (s *Service) Query(ctx context.Context, start Start, count int) ([]string, error)
func (s *Service) WeightedTracks(ctx context.Context, tracks []WeightedTrack, exclude []string, count int) ([]string, error)
```

| 入口或数据 | 合同 |
| --- | --- |
| `Start` | 单起点用 `Kind`、`ID`，加权起点用 `Tracks`。 `Exclude` 是排除的曲目 ID，`OmitStart` 控制曲目起点是否占列表首位。Subsonic 可省 `Kind`，由目录按曲目、专辑组、艺人查找身份 |
| `WeightedTrack` | `ID string`、`Weight float64`。只用已入索引且权重为正的项 |
| `ReadSimilarEmbeddings` | 流式加载每个专辑组当前代表发行版中在场、根目录启用的曲目，向量须为当前模型、快照匹配、状态 `done`。使用 `browseReleases` 的代表版口径，见[默认版本合同](./default-version-contracts.md) |
| `SimilarRevision` | 每次查询按需检查，读取向量表的行数、最大 `analyzed_at`、`xmin` 之和，以及 `tracks`、`media`、`releases`、`release_groups`、`library_roots`、`artist_effective_credits`（`track_artist`）、`catalog_projection_state` 的 `xmin` 之和 |
| `refreshIndex` | 首查或修订变化时完整重载，成功后发布只读索引。并发查询通过 singleflight 共用当轮修订检查和重载。读取或解码出错时向调用方返回错误 |
| 索引项 | 曲目 ID、专辑组 ID、主艺人键、规范化标题、1280 维 `int8` 向量及逆范数。每个向量按自身最大绝对值缩放至 ±127，用 int32 点积乘两端逆范数计算余弦 |

主艺人取已就绪的有效 `track_artist` 署名首项（按位置及艺人 ID 排序），缺少时用 `name:` 加小写有效曲目艺人名作为内部键。标题先折叠全半角，再做 NFC、小写和空白折叠，保留标点及版本名。实现见 `backend/internal/catalog/similar.go` 和 `backend/internal/similar/{service,index}.go`。

## 3. 起点、配额与消费方

| 起点 | 起点向量 | 结果约束 |
| --- | --- | --- |
| 曲目 | 索引内对应向量 | REST 把起点放第一位，并计入数量与配额。Subsonic 省略起点，两者均排除与起点同主艺人、同规范化标题的曲目 |
| 专辑 | 该专辑组代表版中已有向量的曲目等权合成 | 排除起点专辑组 |
| 艺人 | 以该艺人为主艺人的已索引曲目等权合成 | 本人最多 10 首 |
| 加权曲目 | 按调用方权重合成已有向量 | 排除 `exclude` 中的曲目 ID |

合成时以各量化向量的单位方向做加权和，再对和量化。候选按余弦降序排，同分按曲目 ID。依次选入满足同歌去重（主艺人键加规范化标题）、每专辑组最多 2 首、每艺人最多 4 首（艺人起点本人 10 首）的前 `3 × count` 个候选。按余弦加权无放回抽取所需数量，抽中后保持排名顺序。最低余弦为负时整体平移权重，剩余权重全为零时等概率抽样。候选不足时按实际数量返回。

- 起点存在而索引没有可用向量时，`Query` 返回 `ErrPending` 并调用 `AnalysisWorker.Prioritize`。曲目传本身，专辑与艺人取各自最多 50 首在场、根目录启用的代表版曲目。专辑或艺人有一首向量即可查询。起点身份不存在或与指定类型不符时返回 `ErrNotFound`。
- `WeightedTracks` 供自动续播调用。没有可用起点向量时将传入起点 ID 交给同一优先队列并返回 `ErrPending`。缺少分析优先端口时返回 `ErrUnavailable`。 `app.zoneAutoplay` 将这两个状态映射成空结果，由播放区结束本次尝试。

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
| 503 | `sonic_unavailable` | 声音分析不可用 |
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

## 7. 正确、基线与错误案例

- 正确。以专辑组 ID 查询，已有任一代表版曲目向量即可合成起点，返回其他专辑组的曲目。
- 基线。曲目起点请求 50 首，REST 以起点占首位，其余至多 49 首。Subsonic 省略起点，仍可返回至多 50 首。
- 错误做法是传单个发行版 ID 或 `type=release`。正确的专辑起点为 `type=album` 加专辑组 ID。
