# 设计：Subsonic 补齐

## 边界

- 后端：
  - `backend/internal/subsonic/httpapi`：新接口；
  - `backend/internal/subsonic/auth`：apiKey 认证；
  - 新迁移：密钥表；
  - 用到的已有能力：`zones`（队列读写）、`catalog`（浏览、流派）、`library`（扫描）、`personal`（收藏）。
  - 依赖方向要遵守 `TestPackageDependencyDirections`。subsonic 只通过已有的端口或服务接口调用这些包，不直接写它们的表。
- 前端：`frontend/src/features/subsonic`（账号页 Subsonic 一组），新增密钥管理。

## R1 播放队列

- `savePlayQueue(id[], current, position)`：
  - 用 `c` 参数找到或登记这台 Subsonic 设备（沿用现有设备识别），拿到它的播放区；
  - 用 zones 已有的队列替换命令写入曲目、当前项和位置（毫秒换算成秒）；
  - `id` 为空时清空队列。
  - 位置只保存，不触发出声：Subsonic 设备在客户端本地播放，服务端只记状态。
- `getPlayQueue`：
  - 在该成员所有播放区里，按最近变化时间（`position_saved_at`、`last_played_at`、队列修订时间里最新的那个，实现时以 zones 已有字段为准）选出一个非空队列；
  - 返回 `entry[]`、`current`、`position`（毫秒）、`changed`、`changedBy`（设备名），`username`。
- ByIndex 版本：`currentIndex` 替代 `current`。在 `getOpenSubsonicExtensions` 里加上 `indexBasedQueue`。

## R2 旧版接口

- ID 沿用 ID3 接口的艺人、专辑、曲目 ID，按前缀区分类型（以现有 `entities.go` 的 ID 规则为准）。`getMusicDirectory` 接受艺人 ID 和专辑 ID。
- `getIndexes`：复用 `getArtists` 的分组，外层用 `indexes`，带 `lastModified` 和 `ignoredArticles`。
- `getMusicDirectory`：
  - 艺人 ID 返回 `directory`，子项是专辑（`isDir=true`）；
  - 专辑 ID 返回 `directory`，子项是歌曲（`isDir=false`，带 `parent`）。
- `getStarred`、`getAlbumList`、`search2`、`getArtistInfo`、`getAlbumInfo`：调用 ID3 版的同一份数据，换旧版外层元素名（`starred`、`albumList`、`searchResult2`、`artistInfo`、`albumInfo`）。专辑和艺人对象按旧版的 child/artist 结构输出。

## R3 流派与扫描

- `getSongsByGenre`：沿用 `getGenres` 的流派来源；分页默认 10 条，上限 500。
- `getScanStatus`：从 library 读当前扫描状态和曲目总数。
- `startScan`：
  - 管理员调用 library 已有的“手动扫描”入口（和网页端同一个）；
  - 已经在扫描时直接返回当前状态；
  - 普通成员返回 50。

## R4 apiKey

- 迁移（号先占 0146；另一个任务占 0145，上传分支也有 0145，合入时按 main 当前值加一调整）：

  ```
  subsonic_api_keys(
    id uuid PK,
    user_id uuid FK users ON DELETE CASCADE,
    name text NOT NULL (1–64),
    digest bytea UNIQUE NOT NULL,
    ciphertext bytea NOT NULL,
    created_at,
    last_used_at
  )
  ```

  - `digest` 是 HMAC-SHA256，密钥沿用 `platform/secret` 的派生方式，用于登录查找；
  - `ciphertext` 用 `platform/secret` 加密，用于本人取回。
- 认证：
  - 请求带 `apiKey` 时，按摘要查找，确认成员没被停用，再更新 `last_used_at`（节流到每分钟一次）；
  - 同时带 `u` 时返回 43；
  - 查不到时返回 44；
  - 错误码实现时对照 OpenSubsonic 文档核对。
  - 在 `getOpenSubsonicExtensions` 声明 `apiKeyAuthentication`。
- 成员接口：
  - `GET /api/v1/me/subsonic/api-keys`：列表，不含明文；
  - `POST /api/v1/me/subsonic/api-keys`：生成，body 为 `{name}`，返回包含明文；
  - `GET /api/v1/me/subsonic/api-keys/{id}/secret`：取回明文；
  - `DELETE /api/v1/me/subsonic/api-keys/{id}`：吊销。
  - 写操作沿用现有的同源校验。
  - 这些接口不进管家工具，在 `apitools` 登记为排除，理由是凭据。
- 日志、错误信息和缓存键里都不出现明文或摘要。

## 接口样本

以下各录一份：
- 密钥列表（空、两把）、生成结果、取回结果；
- `getPlayQueue`（有队列、空）；
- `getIndexes`、`getMusicDirectory`（艺人、专辑）；
- `getScanStatus`。

## 回滚

down 迁移删除密钥表。其余都是新增接口，回滚镜像即可。
