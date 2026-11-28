# 艺人名字在各处的显示来源（2026-11-28 调研）

路径相对 `backend/internal/`，前端以 `frontend/` 开头。

## 两种名字

- 署名写法：`artist_names.spelling`，即文件里的原文。`ArtistRef.Name`（`catalog/artist_refs.go:17-21`）是链接文字，只有路径推断的署名才换成主名（`:80-88`）。
- 艺人主名：`artist_profiles.effective_display_name`，即 `ArtistRef.DisplayName`。手动主名存 `artist_overrides.display_name`（`governance/artist_rename.go`），否则取自动名。

## 用主名的地方

- 艺人列表、艺人详情、艺人搜索结果、管家 `list_artists` / `get_artist`（`catalog/artists_summary_sql.go:22`）。
- Subsonic `getArtists` / `getArtist` 的 name 与 sortName、索引（`subsonic/entities.go:118-119`，`subsonic/httpapi/browse.go:99`），以及 `artists[]` / `albumArtists[]`（`entities.go:25-31`）。
- 操作记录快照与整理队列（`governance/artist_state.go:58`、`artist_describe.go:166`）。

## 用署名写法的地方

- 发行：`decodeArtistRefsForDisplay` 用 `ref.Name` 以 " / " 拼成 artist、album_artist（`artist_refs.go:31-44`，`read.go:523,527`）。覆盖专辑页、专辑卡片、最近添加。
- 曲目：`decodeTrackArtistRefs` 保留 `track_effective.artist` 原文（`read.go:286`，`track_summary.go:101`）；`credits[].name`（`read.go:385-433`）。
- Subsonic：歌曲的 artist / displayArtist、displayAlbumArtist，专辑的 artist / displayArtist（`entities.go:33-38,53,56,106-107`）；歌词接口的 artist（`subsonic/httpapi/lyrics.go:63`）。
- 播放：播放区（`zones/types.go:75,119`）、管家播放输出（`zones/stewardtools/output.go:23`）、UPnP 渲染端元数据（`devices/upnp/didl.go:36`、`output_playback.go:248`）、AirPlay（`output_airplay.go:397`）。没有 UPnP 内容目录服务。
- MCP 与管家接口工具返回同样的目录数据结构。
- 前端：`ArtistNames`（`frontend/src/features/catalog/components/artist-names.tsx:32-46`）用 `ref.name`，不读 `display_name`。用在专辑头部（`album-header.tsx:74,115`）、曲目行（`release-media.tsx:227,241`）、播放条（`player-bar.tsx:70`）、全屏播放（`fullscreen-player.tsx:144,154,197`）。专辑卡片用 `albumArtistOf` 的纯文字（`catalog/format.ts:25`）。

## 自动主名与刷新

- `artistgraph/profiles.go:34-170`：
  - 按出现的曲目数加发行数计票（`:64-82`），票最多的胜出（`:83`）；
  - 同票时取合并身份的外部主名，再取 C 排序最小的写法（`:84-88`）；
  - 再兜底到最小写法和 `artists.initial_name`（`:90,97`）；
  - 有手动主名时以手动为准（`:135-138`）。
- 排序：`list_sort_key`、`initial_group`、`sort_key` 都由有效主名推出（`:97,139,143`）。
- 刷新时机：扫描后 `artistgraph.Refresh`（`refresh.go:12-48`）；合并、拆分、改名、撤销后 `governance.refresh`（`artist_state.go:246-258`）；外部链接变化时 `RefreshMergedArtistProfiles`（`catalog/curation_artist_names.go:11-37`）。

## 搜索别名

- `artist_search_names` 在刷新时整表重建（`profiles.go:183-195`）。来源有三个：本艺人名下的全部写法（`:15-32`）、合并进来的艺人主名（`:93-94`）、有效主名（`:148`）。
- 搜索通过 `catalog/search_aliases.go:7-31` 把命中扩展到这位艺人的署名。
- MusicBrainz 别名只在匹配和依据里临时使用（`sources/musicbrainz/finders.go:182`，`curation/program/artist_links.go:181,230`），不入库。只持久化 `external_links.artist_primary_name`（`migrations/0094`）。

## 前端名字面板与改名

- `NamesSection`（`frontend/src/features/artists/components/artist-detail-view.tsx:147-187`）只读。只有一个名字时隐藏；`is_display_name` 是写法等于主名（`catalog/artists_reads.go:54`），所以不对应任何写法的手动主名不会出现在列表里。
- 改名对话框 `governance/components/rename-artist-dialog.tsx`：
  - 从“修改主名…”打开（`artist-admin-actions.tsx:39`）；
  - 只有一个自由文字框，加一项“改回最常见的写法”；
  - 不能从已有写法里选。

## 操作与撤销的模式

- 执行：`governance/artist_rename.go` 依次锁目录和艺人、比对版本、写覆盖行并记 `name_operation_id`、递增修订号、刷新，最后记录前后快照和 `Changes{kind,from,to}`。
- 描述与撤销：`artist_describe.go:53-93,195-207`、`artist_revert.go:97-101,177-178,322-336`；接线在 `app/app.go:412`。
- 管家工具：`steward/apitools/endpoints.go:119`。新路由加进清单后，管家自动可用。
