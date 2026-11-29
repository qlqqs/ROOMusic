# 技术设计：跨子任务的约定

各子任务的设计写在它们自己的 `design.md` 里。这里只记几件事：涉及两个以上子任务的约定、共用组件，以及部署时一次性发生的变化。

## 共用组件与归属

| 组件 | 归属 | 使用方 |
| --- | --- | --- |
| `metadata.MediaFamily`（去掉碟数前缀后归到介质家族） | `checker-and-attention` | 核对器、修正写入；扫描的 `nCD` 写法另走 `folderMediaPattern`，两者不共用 |
| `metadata.AlbumTypeSynonym` | `checker-and-attention` | 核对器、修正写入 |
| 群星名单判断（专辑艺人名单与全部曲目艺人一一对应） | `scan-small-fixes`（`metadata`） | 扫描组织器、核对器守卫 |
| `curation.FillVerifyVersion` 与 `ReverifyCorrections` | `checker-and-attention` | 扫描子任务的守卫在两个子任务同批部署时不另递增版本 |
| `video_media_absent` 差异码 | `match-and-progress` | 识别三个入口、前端整理文案 |

识别侧的 `program/localMediaFamily` 不改成 `MediaFamily`。原因是一旦给它加上 dvd、bluray，原来靠文本相等匹配上的版本就会变成不匹配。

## 迁移编号

本批共三个迁移，都带 down：核对器子任务两个（`verify_version` 列、关注项函数），扫描子任务一个（封面来源 `folder_fallback`）。识别子任务没有迁移。编号在合入时按顺序取 0132 之后的号。

## 部署时一次性发生的变化

这几项会在同一次升级里发生，外部请求只增加一次：

- 扫描：`GroupingVersion` 改为 12，排一次全库增量扫描，重写全部候选，解析缓存照常命中。
- 识别：`ReleaseDigest`、`GapDigest` 去掉媒体字段后，所有发行的摘要都会对不上，于是重算一次投影。`MatchRuleVersion` 改为 118，按默认范围重查。这两件事落在同一轮里。器乐曲外部歌词的撤下也在这一轮投影中算出。
- 模型修正：`FillVerifyVersion` 改为 2。已完成的范围按新规则重新核对，不调用模型。扫描值变化的范围会因为来源摘要变化而重新调用模型（例如含 feat. 的曲目、OKUMA 的专辑艺人），这是常规行为。
- 关注项：迁移刷新全库，“模型与外部不一致”这一类被清掉。

## 前端

前端改动由主代理完成，共两处：
- 整理文案新增 `video_media_absent`；
- 治理页删除“模型与外部不一致”分类。

后端子代理不改 `frontend/`。
