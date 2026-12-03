# 设计：插件资源核对与管家收尾

主体见父任务 [design.md](../12-03-plugin-source-curation/design.md) 第 4 节。本文补实现边界。

## 封面

- `backend/internal/curation/program/enrich_media.go:23` 的 `artworkGap`：对应条件加“有插件的 `release` 对应”。
  - 证据里另加插件对应的字段，`catalog/curation_evidence.go` 原来只连 MB；MB 的 `ExternalID` 含义不变。
- `artworkFrom` 拆成两段：
  - **插件对应**：先读快照里的封面地址，由宿主下载、校验，算精确；没有时按先后问声明了 `cover_art` 的插件，带 `album_id`。
  - **MB 对应**：沿用现有逻辑，插件结果按回显核对。
- 封面队列的摘要加上插件对应，确保对应变化会重新排队。

## 歌词

- `lookupLyrics`：
  - 曲目有插件对应、快照里该曲有 `lyric_refs` 时，先对同一插件调 `lyrics(lyrics_id, track_id, …)`；
  - 回显编号一致时直接接受，不再比较标题、艺人、时长；
  - 其余照现有流程。
- 插件结果的 `sources.Lyrics` 改为携带回显：
  - 有回显时用回显填 `Title`、`Artist`、`DurationSeconds`，让 `candidateLyrics` 真正核对；
  - 没有回显时标记 `Unverified`，跳过比较直接接受，并生成未核对问题。

## 未核对问题

- 迁移：`catalog_attention_items.kind` 加 `plugin_unverified`，带回退 SQL，号取 main 当前值加一。
- 生成：写外部封面、歌词时如果结果标了 `Unverified`，在同一事务生成问题行。
  - 问题键：封面为 `plugin_unverified:artwork`；歌词为 `plugin_unverified:<track_id>:lyrics`。
  - 依据：记来源、外部编号、插件版本。
- 读取：`backend/internal/catalog/governance/issue_read.go` 的计数与筛选加这一类，与 `model_unverified` 同等。管家工具 `list_release_issues` 的类别枚举同步加。
- 核对：`issue_review.go` 允许这一类核对与取消核对；核对的依据令牌包含外部编号，内容变了就重新提醒。
- 撤销：沿用外部封面、外部歌词的撤销；资料撤下后问题自动消失。

## 管家

- **接口**：`GET /api/v1/admin/curation/releases/{id}/plugin-candidates?source=plugin:<id>&title=&artist=`
  - 管理员会话；来源须已启用且声明了 `album_search`；
  - 默认用发行的有效专辑名与艺人，可用参数覆盖；
  - 返回候选摘要，加本地碟数、曲数，以及每条候选的碟数、曲数对照。
  - 写进管理接口清单，管家的通用接口工具自动可用。
  - 录样本：有候选、无候选、来源暂不可用三种状态。
- **写入**：`backend/internal/curation/stewardtools/match_external.go`
  - 输入加 `source`，默认 `musicbrainz`，保持旧调用兼容；
  - 插件来源时：
    - 读 `album_tracks`（读不全也可以，按已读部分对位）；
    - 写插件对应（专辑级、曲目级按位置）与 D3 字段集，不做结构核对，沿用“管家选定的不核对”；
    - 写入经 `operations.Run`，可撤销；
    - 之后触发封面、歌词排队。
  - 审查分类：`steward/runtime/review.go:215` 已把这个工具列入，确认插件来源同样适用。
- **技能**：`backend/internal/steward/skills/` 下的 `admin-queues`、`album-curation` 补用法：
  - 先查插件候选，按碟数、曲数和名字判断，再选定写入；
  - 拿不准时忽略并写理由。
