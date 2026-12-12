# 可复用的现成机制（2026-12-11 只读调研）

## 规则冲突，需同步修订
- ADR 0003 :172；ADR 0003 附录 :13（源标签写回“当前拒绝且不注册能力”）
- `.trellis/spec/backend/agent-and-operation-guidelines.md:96-98,168-170`（文件类工具须补路径约束、哈希核对、中断、恢复测试）
- `.trellis/spec/guides/product-goals.md:153`；README :170；ADR 0002 :209
- `.trellis/spec/guides/real-music-assets.md:11`：测试只用合成样本，不写 `music/`

## 受治理操作与撤销
- `operations.Run`（`backend/internal/operations/operations.go:291`），Spec :171（Origin、BatchID），Outcome :184（Before/After、AfterCommit）。
- 撤销接口 `operations/kind.go:13`（Type/Revert/Describe，可选 RevertPreviewer :155）；注册 `app/app.go:494-505` 的 operationKinds；类型常量 `operations.go:38-62`；CHECK `operations_type_ck` 最近在 `migrations/0140_verification_decisions.sql:18-23`。
- 合同 `governance-contracts.md` §3、§4.3、§4.4（按批撤销 `POST /api/v1/admin/curation/reverts`，`curation/revert.go:51` RevertScope）；:241 新写操作轻量标准。
- 文件副作用无现成两阶段合同（ADR 0003 :80、:137）。
- 坑：全新重做 reset 会倒序撤销所有非 revert 操作（`curation/redo_reset.go:13-22`），新类型须排除或计为不可撤销（参照 :76）；0156 会删旧操作记录（`migrations/0156_prune_swept_operations.sql:30`），原标签须单独建表。
- `operations/redo_gate.go` GuardRedoWrite：重做期间人工写入 409 redo_running。

## 后台长任务模板：全库重做 RedoRunner（ADR 0013）
- 表 `curation_redo_runs`（`migrations/0132_curation_redo.sql:54-70`）：UNIQUE(requested_by, request_key)，部分唯一索引 state='running'；0155 加 reset jsonb 存游标。
- 执行器 `curation/redo_runs.go:36-72`（5 秒或 Wake），推进 `redo_stages.go:89`（FOR UPDATE）。
- 分批 50 + 游标同事务提交 + SAVEPOINT 单条失败计数：`redo_reset.go:19-140`。取消 `redo_runs.go:299`。
- 接口 `curation/httpapi/handlers.go:71-72`，合同 `curation-redo-contracts.md` §6（:62-80），`GET /redo/preview`。
- 前端 `features/curation/hooks/use-redo.ts`（幂等键）、`components/redo-run-row.tsx`（预览确认、进度）、`hooks/use-curation.ts:124`（运行中 10 秒轮询）。
- 上传逐文件状态与暂存+原子 rename：`migrations/0145_library_uploads.sql`、`library/upload/publish.go:101-154`。后台队列聚合 `app/background_queues.go`、`features/background/`。

## 音乐目录与路径安全
- `library_roots` 表；`library/root_info.go:56` ListRoots；`root_location.go:26,46`。
- 可写探测 `library/upload/service.go:46` probeTarget；activeRoot `FOR SHARE`（:67-77）。
- `library/roots.go:13` ValidatePath；`playback/open.go:66-105` 用 os.OpenRoot 并核对 size+mtime；CUE 虚拟轨映射父文件 `sourceAudioPath` :37；`upload/filesystem.go:41-80` 不跟随符号链接；`catalog/track_source.go:20-39`。
- 写后影响：mtime 变 → 播放 ErrSourceChanged 直到重扫（`open.go:96-99`）；inotify 安静 2 分钟后增量扫描（scan-coordination §10 :269-273）；扫描跳过点开头文件（`library/scan_filter.go:39`）。
- 内容指纹只看音频负载（`parser/fingerprint.go:20`），改标签不改曲目身份。

## 管家工具
- 定义 `steward/tool/definition.go:147`（Scope read/personal/shared，Revertible、Preview 返回 Changes[{field,before,after}]）。
- 写工具范例 `catalog/governance/stewardtools/tools.go:118-152`；撤销工具 `operations/stewardtools/revert.go:17`；注册 `app/steward_tools.go:49-108`；新增步骤 `steward-runtime-contracts.md:479-490`。
- 读写令牌的 shared 工具直接执行（runtime-contracts :1329-1330）；不可撤销或超 20 项转人工（`steward-review-contracts.md:113,163-164`）→ 批量做成“一次调用启动一个运行”。
- 接口排除表 `steward/apitools/exclusions.go:12`（重做启停 :46-47 在表内）；`endpoints.go:88`；`routes.json` 由 `app/steward_routes_manifest_test.go:65` 校验，`ROOMUSIC_UPDATE_API_ROUTES=1` 重新生成。

## 专辑列表筛选
- 前端参数 `features/catalog/album-search.ts:15-20`（q、attention、sort、page）；`api/endpoints.ts:38-48` → `GET /api/v1/release-groups`。
- 后端 `catalog/httpapi/groups.go:14`、`handlers.go:100-144`、`catalog.ListParams`（`catalog/read.go:71`）；无搜索词 `catalog/groups.go:55-80`，有搜索词 `catalog/search_lists.go:54`。
- 缺不分页取全部匹配 ID 的入口；可参考 `catalog/library_filter.go:42` FilterReleaseGroups。

## 专辑详情页
- `app/routes/album-detail-page.tsx:53-90` “更多”菜单“管理”分组；`governance/components/release-admin-actions.tsx:30,64-91` extraActions（:88 先例）。
- `shared/ui/confirm-dialog.tsx:28`；预览参考 merge-release-dialog、edit-release-dialog；撤销 toast `governance/components/undo-operation-button.tsx`；批量撤销 `release-history.tsx:96-233`。

## 与扫描协调
- 扫描 advisory lock，`library/scans.go:174` TryLockScanCoordination（409 scan_running），先例 `root_operations.go:273`；scan-coordination §2、§3。
- 扫描读文件前后 mtime 变则跳过该来源（`library-scan-pipeline.md:34`）。
- 需协调：扫描锁、目录行 FOR SHARE、GuardRedoWrite、备份锁 `postgres.BackupLockHeld`（`scans.go:164`）；写完请求增量扫描（参照 `library/upload_scan.go:73` ScanUploadBatch）。
