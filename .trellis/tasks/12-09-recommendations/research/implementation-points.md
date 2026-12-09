# 实现挂点（2026-12-09，路径相对 backend/ 或 frontend/src/）

## 声音分析与分类头
- effnet ONNX（`discogs-effnet-bsdynamic-1.onnx`）输出 `embeddings`（n×1280）与 `activations`（n×400 流派 sigmoid）；`cmd/roomusic-embed/runtime.h:37` 现在只取 `embeddings`，`main.go:78-89` 求均值写出 1280×f32。
- 分类头（Essentia classification-heads，输入 1280，均有 .onnx）：mood_relaxed、mood_happy、mood_sad、mood_aggressive、mood_party、mood_acoustic、mood_electronic、danceability、voice_instrumental、tonal_atonal、gender、mtg_jamendo_moodtheme（56 类）、mtg_jamendo_instrument（40 类）。genre_discogs400 分类头只有 .pb，流派改取 effnet 自带 `activations`（400 类标签见 effnet 的 json）。
- `track_embeddings`（迁移 0171）：model 字段区分重分析；工作者候选过滤按 `sonic.Model`（`playback/analysis_worker.go:201-204`），进度 `AnalysisProgress(ctx, version, sonic.Model)`。
- 镜像：`deploy/production/Dockerfile:87-114` 下载 ORT 与模型（带 checksum），包装脚本固定 `--model`。

## 管家卡片
- 工具调用落库 `steward_tool_calls`（`steward/runtime/messages.go:181,210,245`），刷新后 `turnsFromMessages`（`features/steward/run/reduce.ts:290`）还原；单次结果上限 64 KiB（`steward/tool/registry.go:15`）。
- 按工具名挑卡片：`features/steward/components/thread.tsx`（`reportsOf:33`、`playbackZoneOf:47-58`、`TurnView:65-107`）；工具标签 `tool-labels.ts`。
- app 层插槽：`features/steward/context/host.tsx:25-36`，实现 `app/routes/steward-references.tsx`，注入 `app/shell/steward-host.tsx:131`。
- 交给管家：`StewardHandoffButton`（`features/steward/index.ts:11`，`handoff-button.tsx:30-34`）= startBlankConversation + saveDraft + 打开停靠面板，只填不发。

## 歌单
- 列表 `features/personal/components/playlists-view.tsx`（新建按钮 :95、:111），详情 `playlist-detail-view.tsx`（删除 :240、改名 :306、拖拽 :393）；保存对话框 `create-playlist-dialog.tsx:92`（支持 trackIds、initialName）；加入歌单选择 `add-to-playlist-dialog.tsx:79`。
- 唯一写入口 `personal/playlist_retry.go:29 Execute`，`:74-83` 读出歌单后可统一拦截非 create/import 命令；Web 错误 `personal/httpapi/handlers.go:110-136`；Subsonic `subsonic/httpapi/playlists.go`（:96-104、:126-170、:172-184），错误映射 `browse.go:43-55`；管家工具 `personal/stewardtools/tools.go:63-78,154-159`。
- 配额计数 `personal/playlists.go:26`；列字段 `personal/playlist_types.go:5,26`；Subsonic Playlist 结构 `subsonic/protocol/personal.go:7-18`，构造 `subsonic/httpapi/playlists.go:19-25`（未输出 readonly/validUntil）。

## 跳过
- 手动操作都走 `zones.Service.Command`（`zones/commands.go:26`）→ `applyCommandPlan`（`:147`）；visit 在此被清空或替换。自然前进不经过 Command（`render_events.go:214-222,447-448,500-506`，`outputs.go:301-302,353-358`）。
- listen tracker：门槛 `zones/listen_tracker.go:25-28`，累计 `:41-57`，只在 time 事件更新（`render_events.go:568-617`），`PlayRecorder` 端口 `ports.go:129-132`，装配 `app/app.go:269`。
- transfer（`transfer.go:73-75`）清 visit，不算跳过。音箱、浏览器、管家播放工具、jukebox 都走 Command；Subsonic 客户端自播放不经过。

## 时区与概览
- 只有实例时区 `ROOMUSIC_TIMEZONE`（默认 Asia/Shanghai），解析为 `settings.Backup.Location`（`platform/config/backup.go:48-55`），扫描调度沿用（`app/app.go:435`）。
- 概览主栏 `app/routes/overview-page.tsx:37-43`；新卡片放 ResumeCard 与 RecentPlays 之间；可复用 `Panel`、`useShelf`、`QueryContent`，播放沿用 `{kind:"playlist"}`（`playlist-detail-page.tsx:25`）。
- 后端双语：`platform/i18n`，请求头 `X-ROOMusic-Locale`，账号语言 `users.locale`（`.trellis/spec/backend/i18n-contracts.md`）。
