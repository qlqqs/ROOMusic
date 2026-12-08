# 设计：移除曲库目录

## 接口

`DELETE /api/v1/library-roots/{id}`

- 同源、管理员、必需 `Idempotency-Key`；请求体 `{"expected_revision": n}`（沿用停用接口的 JSON 体约定）。
- 成功 `200`：`{"id": "<小写 id>", "path": "<安全 basename>", "status": "removed", "revision": n}`，其中 `revision` 为删除前版本。
- 错误：`400 invalid_id` / `invalid_input`；`404 not_found`；`409 revision_conflict`（版本不符或状态不是 `disabled`）；`409 scan_running`（扫描协调锁被占，新错误码，文案“扫描进行中，请等扫描结束后再移除。”）；`409 idempotency_conflict`。
- 幂等：`beginRootOperation(actor, "remove", key, fp)`，指纹 `{"root_id":<小写 id>,"expected_revision":n}`。操作记录在删除目录前插入，`root_id` 随后被 `ON DELETE SET NULL` 置空；`before_state` 存 `{"root_id","path","status","revision","track_count","release_count"}` 留审计。回放只依赖 `response` 列，不受置空影响。
- 迁移：`library_root_operations.operation_type` 检查约束加 `remove`；`apicontract`、前端解码器、操作历史标签同步。迁移编号在实现时取当时最新号（同仓库另有 12-08 扫描任务可能加迁移，合入前核对）。

## 服务层：`Service.RemoveRoot`

放在 `backend/internal/library/root_operations.go` 旁的新文件；目录校验与幂等沿用现有函数，曲库数据删除放在 catalog 包内（与 `cleanupReplacedSources` 同包或同层），library 只调用一个入口，避免 library 直接拼大量 catalog 表 SQL。

事务内顺序（READ COMMITTED，`beginRootOperation` 开启的事务）：

1. `TryLockScanCoordination(tx)`；未取得 → `scan_running`。持锁期间新扫描无法开始。
2. `SELECT path,status,revision FROM library_roots WHERE id=$1 FOR UPDATE`；校验存在、版本、`status='disabled'`。
3. 收集删除集合到临时表（ON COMMIT DROP）：
   - `removed_tracks`：`tracks.source_root_id = root`。
   - `removed_releases`：`releases.source_root_id = root`，加上 `removed_tracks` 所在发行中删除后不剩曲目的发行。实现时先用断言查询确认“root 的发行里是否可能含其他目录曲目”；若存在，这类发行在删除本目录曲目后仍有曲目，则不能删除，且 `releases.source_root_id` 外键会阻止删除目录——此时整体返回 `operation_failed` 并记录诊断，不做部分删除（预期不会发生，测试中断言）。
   - `removed_groups`：`removed_releases` 的组中删除后不剩发行的组。
4. 按治理锁序加锁：发行升序 `FOR UPDATE` → 组升序 → 曲目升序（同 `cleanupReplacedSources`）。
5. 删除 RESTRICT / NO ACTION 引用（外键不会级联的）：
   - 曲目：`favorite_tracks`、`rating_tracks`、`play_history`、`playback_queue_entries`、`personal_playlist_items`、`personal_playlist_undo`（`track_id` 或 `previous_track_id`）、`artist_assignment_overrides`（`track_id`）。
   - 发行：`release_merges`（任一侧）、`artist_assignment_overrides`（`release_id`）。
   - 组：`favorite_albums`、`rating_albums`（仅 `removed_groups`）。
   - 目录：`scan_diagnostics.root_id`。
6. 删除无外键的多态引用（照 `cleanupReplacedSources` 的列表补全）：`curation_work_states`、`external_links`（track/release/release_group）、`curation_suppressions`、`catalog_projection_work`、`catalog_projection_subject_state`、`scan_added_releases`、`scrobble_love_queue`、`scrobble_remote_loves`、`listenbrainz_msids`、`local_credit_parts`。实现者逐表确认 `target_type`/`subject` 语义后删除对应行。`operations_release_targets` 不删，见下方“操作历史”。
7. 删除 `tracks`（级联约 20 张曲目子表）→ 删除 `releases`（级联约 30 张发行子表，`release_groups.default_release_id` 自动置空）→ 删除 `release_groups`。
8. 调用 `catalog_refresh_attention` 等现有投影刷新入口，覆盖保留下来的组（默认版本、组聚合字段），以及艺人投影（沿用扫描终态后已有的刷新入口，实现时查明并复用，不新写）。
9. 收集被删发行的 `release_artworks.storage_key`、`release_external_artworks.storage_key`（第 7 步之前读出）。
10. 插入操作记录，`DELETE FROM library_roots`（级联扫描状态表，`upload_batches`、`library_root_operations` 置空）。
11. 提交；提交后对第 9 步的每个键调用 `artwork.Store.Discard`（它自己检查引用计数，被其他发行共用的不会删）。`Discard` 失败只记日志，不影响响应。
12. `wakeWatch(service.watch.refresh)`。

### 播放区内存队列

`zones.Service` 把已加载用户的播放区队列缓存在内存（`userRuntime`）。删除事务已删掉 `playback_queue_entries`，提交后 `RemoveRoot` 通过接口调用 zones 的新方法：只处理已加载的 userRuntime，把引用被删曲目的条目从内存队列去掉，当前条目被删时与现有“从队列删除当前条目”的行为一致，递增队列版本并广播；不再写库，不驱逐 userRuntime。library 不直接依赖 zones，由 app 装配。

### 管家

管家通用接口工具会访问未排除的路由，`DELETE /api/v1/library-roots/{id}` 写进 `steward/apitools/exclusions.go`（与全库重扫同类），并更新 `routes.json` 快照。

### 操作记录的目录名

目录删除后 `library_root_operations.root_id` 置空。`GET /api/v1/library-root-operations` 每项增加可选 `root_name`，取记录响应里保存的安全 basename（`response->>'path'`，create 用 `name`），前端在目录已不在列表时用它显示。

### 操作历史

`operations`、`operations_release_targets`、`operations_artist_targets` 是审计记录，不删。撤销（`governance` 的 revert）对已不存在的对象应走现有“目标不存在”错误；实现者用一条测试确认，不加新兜底。

### 并发

- 扫描：协调锁互斥，已停用目录本来也不被调度。
- 整理与维护 worker：第 4 步的行锁让并发写等待；删除提交后它们写入已删对象时按外键失败或找不到行，走各自已有的跳过路径。不为此加新逻辑；集成测试不覆盖并发 worker。
- 规模：单事务同步执行；主 HTTP 服务无写超时。数万首量级耗时可接受，不做异步。

## 前端

- `root-table.tsx`：`status === "disabled"` 的行在“恢复”后加 `{ id: "remove", icon: <Trash2/>, danger: true }`。
- 新 `remove-root-dialog.tsx`：结构照 `disable-root-dialog.tsx`（同一 `useRootCommands` 状态机，加 `kind: "remove"`），正文用曲目数说明后果。
- `endpoints.ts` 新增 DELETE 调用；`decoders.ts` 操作类型加 `remove`；`messages.ts` 中英文：菜单“移除目录”、标题“移除目录“X”？”、正文“将从曲库删除其中的 N 首曲目，收藏、歌单和播放记录里的这些曲目也会一起删除，且无法撤销。磁盘上的文件不受影响。”、成功提示、重试、操作历史标签、`scan_running` 错误。
- 成功后刷新目录列表与概览计数（沿用停用后的失效键）。

## 兼容

- 新接口、新操作类型，无旧数据迁移；旧客户端不受影响。
- 回滚：回滚镜像前若已有 `remove` 记录，旧版本检查约束不含 `remove`——down 迁移需先删除这些记录再恢复约束；`library_root_operations` 只是审计，删除可接受。
