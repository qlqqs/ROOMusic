# Subsonic 个人数据读取省查询

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/subsonic-personal.md` 与 backlog P8、P12、P16、P18。

## 目标

收藏多、歌单大的账号在 Subsonic 客户端同步时，查询次数随“要返回多少”增长，而不是一页一页地重复计数、重复读摘要；播放流的每个分段请求不再读整份曲目摘要。各接口返回的内容、次序与错误不变。

## 现状（快照 0197dae7，路径省略 `backend/internal/`）

- P8 `subsonic/httpapi/favorites.go:25-100` `getStarred2`：艺人、专辑、曲目三种收藏各按每页 100 条循环调用 `personal.Favorite*`，每页一个只读事务、一次总数查询，再按页读专辑或曲目摘要；2 万首收藏曲目要 200 轮。各页用 `page.Revision` 钉住同一个修订号。
- P12 `subsonic/httpapi/playlists.go:33-52` `getPlaylists`：按每页 20 个歌单循环调用 `personal.Playlists`（`personal/playlist_reads.go:43-69`），每页一个事务、一次总数、一次统计（`playlistPageStatsSQL`），再为封面读最多 80 个专辑组摘要（`projectPlaylists` 的 `LoadReleaseGroupSummaries`）；Subsonic 响应只用歌单状态和时长，不用封面。
- P16 `subsonic/httpapi/browse_cover.go:49-58` `getCoverArt` 的 `pl-`：调用 `personal.Playlist` 读整份歌单详情，`projectSinglePlaylist`（`playlist_reads.go:309`）按批走完全部条目算统计，只为取第一张封面。封面规则：按条目顺序取在场曲目所属的前 4 个不同专辑组（`playlist_statistics.go:29-50`），其中第一个有封面的组。
- P18 `subsonic/httpapi/audio.go:47-60` `audio`：`stream`、`download` 的每个请求（含每个 Range 分段）都调用 `LoadTrackSummaries` 读整份摘要（发行摘要、署名等），实际只用在场状态和音频来源事实。

## 要求

### R1 getStarred2 一个快照内大批读取（P8）

- 三种收藏在同一个只读快照里读出全部条目（不分 100 一页、不逐页计数），摘要按每批 1000 个读取。结果与改前逐条相同：次序、不可用专辑的占位写法、曲目的有序映射都不变。
- 快照代替原来的 `page.Revision` 钉住修订号。

### R2 getPlaylists 一个快照内取全部，不读封面摘要（P12）

- 新增只给 Subsonic 用的读取：在一个只读快照里取该用户全部歌单（次序与 `readPlaylistPage` 相同），统计按每批最多 200 个歌单执行 `playlistPageStatsSQL`，不读封面组摘要。返回的状态与时长与改前逐条相同。
- 网页端 `Playlists` 不变。

### R3 歌单封面只找第一张（P16）

- 新增 `personal` 只读方法：按条目顺序分批读在场曲目，凑满前 4 个不同专辑组或读完为止，再按次序取第一个有封面的组；不算统计、不读其余条目。结果与改前 `CoverGroups` 规则得到的资源 ID 相同，找不到时同样返回未找到。

### R4 播放流只读必要的曲目事实（P18）

- `audio` 改用只读在场状态与音频来源事实（`TrackAudioFacts` 用到的列）的轻查询；判定“不存在”“不在场”的条件与 `LoadTrackSummaries` 完全相同（可见性、`track_effective` 的规则照搬，不另写一套）。实现前先核对 `audio` 及其调用链实际用到的摘要字段，写进报告。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| PR-B1 | 歌单列表、收藏不加进程内缓存，只合并查询 | 合并后查询次数随返回量线性增长，已足够；缓存要处理个人修订号与目录修订号两重失效，收益不抵复杂度 |
| PR-B2 | 播放流的轻查询与摘要共用可见性规则 | 判定条件只定义一处，避免两套规则在后续改动中分叉 |


## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| PR-C1 | 接受歌单封面按窗口当即核对新出现的组，不先凑满四组 | 组按出现次序核对，前面的组没有封面才看后面的，结果与凑满再找相同；整张歌单同属一张有封面的专辑时只读首个窗口 |
| PR-C2 | 接受歌单列表的时长统一走列表聚合，一页只有一个歌单时也不再走单歌单统计 | 两条路径对同一组条目做库内求和，改前的相加次序本来就不固定；测试代理要用含缺失曲目、未知时长、重复条目的单歌单夹具核对两条路径得到的秒数相同 |
| PR-C3 | 接受翻页途中收藏变化不再返回错误 0 | 改前是分页读取的副作用；改后一个快照读完，结果一致，属于改进 |
| PR-C4 | 不可用收藏专辑在 `getStarred2` 里名称为空串（改前就有）不在本任务修 | 本任务要求输出逐字节不变，混入行为修改会让对照失去意义；列入交付遗留 |
| PR-C5 | `PresentTrackAudio` 由主代理登记进 `catalog-summary-contracts.md` | 实现代理受改动范围限制没有登记；只是补一行说明 |

## 验收

- 集成：
  - `getStarred2`：250 个收藏艺人、1,200 张收藏专辑（含不可用的）、2,500 首收藏曲目，响应与改前逐字节相同（同一夹具对照改前的循环写法，参照实现写在测试里）；只读事务数为 1（或语句计数显著少于改前）。
  - `getPlaylists`：45 个歌单（含系统歌单、空歌单、含缺失曲目的歌单），响应与改前逐字节相同；不执行组摘要查询。
  - `getCoverArt pl-`：前 4 个组都没有封面、第 3 个组才有封面、歌单为空、首批全是不在场曲目各一例，结果与改前相同；1 万条的歌单只读到找到封面为止。
  - `stream`、`download`：不在场、不存在、CUE 虚拟轨、原始 FLAC 各一例，状态码与响应头与改前相同；每个请求不再执行摘要查询。
  - 现有 Subsonic 收藏、歌单、封面、音频相关用例通过。
- 规范：`subsonic-endpoints-contracts.md`（四个接口的读取方式）、`personal-contracts.md` 里新增的只读方法。

## 不做

- 不改网页端接口、分页参数与前端。
- 不改收藏、歌单的写入。
