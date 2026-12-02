# Subsonic 补齐：播放队列、旧版浏览、流派与扫描、apiKey

## Goal

Subsonic 第一版有意没做一批接口，它们对接的都是 ROOMusic 已有的功能。这次补上，让用旧接口的客户端、要跨设备续播的客户端、用 API 密钥登录的客户端都能正常用。

## Background

- 第一版的取舍记在归档任务 `11-25-opensubsonic-api`、`11-25-subsonic-browse`、`11-25-subsonic-personal` 里。当时不做：
  - 按文件夹浏览、`getTopSongs`、`getSimilarSongs`；
  - 播放队列同步、书签；
  - 分享、播客、网络电台、用户管理；
  - `apiKey` 扩展。
- 现有接口的注册表在 `backend/internal/subsonic/httpapi/routes.go`：
  - ping、getLicense、getOpenSubsonicExtensions、getMusicFolders（一个虚拟文件夹）；
  - scrobble、getNowPlaying、getUser、setRating；
  - getArtists、getArtist、getAlbum、getSong、getAlbumList2、getArtistInfo2、getAlbumInfo2、search3、getRandomSongs、getGenres；
  - star、unstar、getStarred2；
  - 歌单五个接口、两个歌词接口、jukeboxControl；
  - getCoverArt、stream、download。
- 每个 Subsonic 客户端登记为一台 `kind='subsonic'` 的播放设备，有自己的播放区（`zones`）。
- 认证在 `backend/internal/subsonic/auth`；扫描在 `backend/internal/library`（`scans.go`、`scan_scheduler.go`）。

## Requirements

### R1 播放队列同步
- 实现 `savePlayQueue` 和 `getPlayQueue`，以及 OpenSubsonic 的 `savePlayQueueByIndex` 和 `getPlayQueueByIndex`；在 `getOpenSubsonicExtensions` 里声明对应扩展。
- `savePlayQueue`：曲目列表、当前曲目和位置写进调用这台客户端自己的播放区（设备按 `c` 参数识别）。网页端和其他设备看这台客户端时，能看到同样的队列。
- `getPlayQueue`：返回这个成员所有设备里最近有变化的播放区的队列、当前曲目和位置。设备包括网页、手机和其他 Subsonic 客户端。
  - `changed` 填最近变化时间，`changedBy` 填设备名。
  - 成员没有任何队列时，按协议返回空。

### R2 旧版与按文件夹浏览接口
- 补上 `getIndexes`、`getMusicDirectory`、`getStarred`、`getAlbumList`、`search2`、`getArtistInfo`、`getAlbumInfo`。
- 按文件夹浏览用虚拟目录：根目录按首字母分组列出艺人；艺人目录列出专辑；专辑目录列出曲目。ID 与 ID3 接口互通。
- 其余接口的返回内容和对应的 ID3 版（`getStarred2`、`getAlbumList2`、`search3`、`getArtistInfo2`、`getAlbumInfo2`）一致，只是外层结构按旧版协议。

### R3 流派取歌与扫描
- `getSongsByGenre`：参数 `genre`、`count`、`offset`、`musicFolderId`，按流派返回曲目。
- `getScanStatus`：所有成员都可调用，返回是否正在扫描以及曲目数。
- `startScan`：只有管理员能调用，触发与网页端“扫描”相同的增量扫描；普通成员返回 50（无权限）。

### R4 OpenSubsonic apiKey 登录
- 支持 `apiKeyAuthentication` 扩展：请求带 `apiKey` 参数登录，不需要 `u`、`p`、`t`、`s`。
  - `apiKey` 和 `u` 同时出现时返回 43；
  - 密钥无效时返回 44。
  - 错误码以 OpenSubsonic 文档为准，实现时核对。
- 每个成员可以有多把密钥，每把对应一个客户端，可以命名、单独吊销。
- 密钥可以随时再次查看和复制：服务端用 `platform/secret` 加密存储，同时存一份摘要用于登录查找。只有本人能取回明文，列表接口不返回明文，取回走单独的请求。
- 账号设置的 Subsonic 一组：
  - 生成（填名称）；
  - 列表：名称、创建时间、最近使用时间；
  - 复制、吊销。
  - 用图标操作，文字放在提示和读屏名里。
- 成员被停用时，他的密钥一并失效。

## Acceptance Criteria

- [ ] AC1 集成测试：一台客户端 `savePlayQueue` 后，另一台客户端 `getPlayQueue` 拿到相同的队列和位置；网页端后改动的队列会成为最新；ByIndex 两个接口一致；扩展里有声明。
- [ ] AC2 集成测试：`getIndexes`、`getMusicDirectory` 三层可以走通，ID 能直接用于 `stream`、`star`、`getAlbum`；旧版列表、搜索、收藏、资料接口与 ID3 版内容一致。
- [ ] AC3 集成测试：`getSongsByGenre` 分页正确；`getScanStatus` 返回内容正确；`startScan` 管理员能触发、普通成员被拒。
- [ ] AC4 集成测试：apiKey 能登录；吊销后被拒；和 `u` 同时出现、密钥错误时按协议报错；停用成员的密钥失效；只有本人的取回请求返回明文，列表、其他响应和日志里都不出现密钥。
- [ ] AC5 前端：密钥的生成、列表、复制、吊销组件测试；接口样本登记进契约测试；浅色、深色、手机宽度截图。
- [ ] AC6 部署后（需授权）qlqq 用真实客户端抽查：
  - 换设备续播；
  - 按文件夹浏览（用支持的客户端）；
  - apiKey 登录。

## Out of Scope

- 书签、分享、相似与热门歌曲、播客、网络电台、聊天、视频、用户管理接口（qlqq 2026-12-02 选定都不做）。

## Decisions

2026-12-02，qlqq 在选择框中选定：
- 补齐四项：播放队列同步、旧版与文件夹浏览接口、流派取歌与扫描接口、apiKey 登录；需要新功能的一律不做；
- `getPlayQueue` 返回最近在用的播放区，含网页端；
- apiKey 每个客户端一把；
- 密钥可以随时再次复制（qlqq 补充，不是只显示一次）。

扫描只让管理员触发，写在 qlqq 当时所选选项的说明里。错误码以协议为准，属于技术细节。

规划批准方式：人工选定。qlqq 的长期偏好是规划完直接实现。
