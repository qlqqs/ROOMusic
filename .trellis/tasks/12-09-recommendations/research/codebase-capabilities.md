# 仓库现有推荐相关能力（2026-12-09，路径相对 backend/）

## 播放历史
- 只有 `play_history`（user_id、track_id、played_seconds、played_at、started_at），按用户记录（`migrations/0016_play_history.sql:7`、`0144_member_scrobbling.sql:1`）。
- 计次门槛 min(时长/2, 240s)（`listening/threshold.go:15`），未达门槛不入库；播放区由服务端计次（`zones/listen_tracker.go:16-57`），Subsonic scrobble submission=true 写入（`subsonic/httpapi/scrobble.go:64`）。
- 没有跳过记录；队列运行时区分自然结束与手动切歌（`zones/queue/advance.go:9`）但不保存。
- 读取：按曲目汇总 `listening/history.go:43`，最近专辑 `listening/recent.go:40`，专辑 recent/frequent `listening/albums.go:19`。

## 收藏与评分
- `favorite_tracks/albums`、`artist_favorites`；`rating_tracks/albums/artists` 1–5 分；均按 user_id（`migrations/0021`、`0027`、`0082`）。Web `/api/v1/me/favorites/*`、`/api/v1/me/ratings/*`；Subsonic star/setRating 已实现。

## 歌单与用户
- `personal_playlists` / `personal_playlist_items`，只属于个人，无智能/规则歌单（`migrations/0022_playlists.sql`）；每人 1000 个、每个 10000 首（`personal/httpapi/handlers.go:126-132`）。写操作经 `personal/playlist_retry.go:29`。Subsonic 歌单五个接口已实现。
- 用户角色 admin/user，多用户。

## 概览页与 Subsonic 列表
- 概览主栏：继续播放、最近播放（`/api/v1/me/plays/recent-releases`）、最近新增（`/api/v1/release-groups/recently-added`）（`frontend/src/app/routes/overview-page.tsx:28-58`）。没有推荐、随机、常听分区。
- getAlbumList2 支持 newest/random/byYear/byGenre/highest/recent/frequent/starred；getRandomSongs 已实现；getTopSongs 未实现；getSimilarSongs(2) 已实现。

## 声音相似（internal/similar）
- `Query(ctx, Start, count)`、`WeightedTracks(ctx, []WeightedTrack, exclude, count)`（`similar/service.go:80,120`）；错误 ErrUnavailable/ErrPending/ErrNotFound。
- int8 常驻内存，xmin 修订变化整表重载；多种子加权平均（`similar/index.go:74-105`）、排除集合（`:129`）；取前 3N 加权抽样，同名去重、专辑 ≤2、艺人 ≤4（`:114-186`）。
- Web `GET /api/v1/similar` 只接受单起点。

## 管家
- 对话 `/api/v1/me/steward/conversations[...]`，MCP `/api/v1/mcp`；前端 steward 页面与侧边面板，`steward-host.tsx` 注入当前页面和正在播放。
- 模型每个用户自己配（openai/messages/responses 三种协议，多家预设）；没有实例级共享模型，未配返回 409 `steward_not_configured`；后台 LLM 任务只能用管理员开启者的设置。成员可用（`members_enabled` 默认开）。
- 工具定义 `steward/tool/definition.go:147`（MinRole、Scope read/personal/shared、Revertible…），汇总 `app/steward_tools.go:57-106`。shared 写操作要确认方案；personal 写操作直接执行。
- 已有成员工具：播放区（get_playback、get_queue、control_playback、play_tracks、edit_queue…）、收藏评分歌单（create_playlist、add_playlist_tracks…）、播放历史（list_play_history…）、曲库检索（search_library、list_albums、get_track、list_artist_tracks…）。没有相似、随机、推荐类工具。

## 元数据
- 流派只有专辑级 `releases.genres`；年份 `releases.year` 与 scan_tags 日期；语言/文字在 `release_scan_values`；响度在 `track_analyses`；类型 `releases.album_types`。没有 BPM、调性、情绪标签。

## 定时
- 没有通用 cron；参照 `library/scan_scheduler.go:42`（每天几点 + 时区，时钟可注入，`app/app.go:435` 启动）。
