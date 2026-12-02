# 设计：管理员网页上传音乐

2026-12-02 第二版：上传到选定的音乐目录，取代第一版的独立上传目录。第一版已经写好的分块续传、暂存、原子发布、过期清理、上传队列与界面大部分保留，本文只写最终形态。

## 1. 边界

- 归属 library 能力：子包 `backend/internal/library/upload`（服务与持久化）和 `backend/internal/library/httpapi/uploads.go`（接口）。扫描沿用 `library.Service` 的范围扫描，不另起扫描路径。
- 前端放在 `frontend/src/features/library/`（`upload-*.ts`、`api/uploads.ts`、`components/upload-*.tsx`）。曲库页 `tab=upload`。
- 只有管理员能用，沿用现有的管理员守卫与来源校验。成员接口、Subsonic、管家工具不变（上传接口登记在 `steward/apitools/exclusions.go`）。
- 曲库根目录本身不变：不加 `kind` 列，没有特殊的上传根，“改路径”等根操作对所有目录一致。第一版对 `library_roots`、根操作、排除规则、根列表 DTO 的改动全部撤回到 main。

## 2. 上传目标

- 目标就是一个启用中的曲库根目录。批次创建时指定 `root_id`，之后整批都写这个目录。
- `GET /targets` 列出所有启用中的根目录，顺序与“目录与扫描”的列表相同。每项：`root_id`、`name`、`path`、`writable`、`available_bytes`。
  - 可写检测：在目录顶层创建并删除一个以 `.` 开头的探测文件（扫描器和实时监听都跳过点开头的名字）。
  - 剩余空间：`statfs`；读不到时为 0，前端此时不拦大小。
- 停用或被移除的目录不能建批次。上传途中目录被停用或移除：后续的块和发布都被拒绝，批次可以取消，暂存照常清理。
- 路径边界：一切写入都在 `<根目录>/` 之内；目标路径的每一层做 `Lstat`，遇到符号链接就拒绝。

## 3. 暂存与原子发布

- 暂存在 `<根目录>/.roomusic-staging/<batch_id>/…`，和目标在同一个文件系统，发布用改名完成。批次结束（完成、取消、中断）后删除这个批次的暂存目录；`.roomusic-staging` 空了也删掉，不在用户的音乐目录里留东西。
- 分块：单块上限 32 MiB（反向代理常见 100 MB 请求体上限）。服务端按偏移顺序追加并累计 SHA-256；偏移不对时返回 409 `offset_conflict`，`details.offset` 为服务端已收到的字节数。
- 文件传完、`fsync` 之后判断目标位置：
  - 目标不存在：`staged`，等待发布。
  - 目标已存在且 SHA-256 相同：`same`，删除暂存文件。
  - 目标已存在但内容不同：`skipped`，删除暂存文件，`error` 为空，前端列出这些文件。
- 一个文件夹的所有文件都有结论后自动发布：按文件做“不替换”的改名（Linux 上 `renameat2(RENAME_NOREPLACE)`，其他平台 `link` + `unlink`），中间目录按需 `MkdirAll(0755)`。发布那一刻目标已被别人占了（例如另一批刚发布），就再比一次内容：相同记 `same`，不同记 `skipped`。**任何情况下都不替换、不修改、不删除已有文件。**
- 权限：新建目录 0755、文件 0644，创建时显式指定。
- 清理：服务启动时以及之后每小时，把超过 24 小时没有进展的批次标为 `interrupted` 并删除暂存。

## 4. 清单与路径规则（输入边界）

- 清单：`{"root_id": "...", "folders": [{"name": "Album" | null, "files": [{"relative_path", "size"}]}]}`。
  - `relative_path` 是相对所选根目录的路径，用 `/` 分隔。
  - 文件夹组：`name` 是顶层文件夹名，组内每个 `relative_path` 的第一段必须等于它。
  - 零散文件组：`name` 为 `null`，组内路径只有一段（文件直接放在根目录顶层）。一批最多一个零散文件组。
- `relative_path` 经过 `path.Clean` 后必须仍是相对路径，不能含 `..` 段、空段、NUL 或控制字符；每段不超过 255 字节，全长不超过 1024 字节；任何一段都不能以 `.` 开头。同一批内路径不能重复。
- 扩展名白名单：
  - 音频：扫描器支持的格式与候选格式的并集（`scan_filter.go:62-78`）。
  - 附件：与 `attachments.go` 一致（`.pdf .jpg .jpeg .png .gif .bmp .tif .tiff .webp`）。
  - 其他：`.lrc .cue .log`。

  前端先过滤一次并提示略过的文件，服务端再校验一次。

## 5. 数据模型（迁移 0145，未合入，直接改写）

```
upload_batches   id uuid PK, created_by uuid FK users,
                 root_id uuid NULL FK library_roots ON DELETE SET NULL,
                 root_path text NOT NULL            -- 建批次时的根目录路径；暂存清理用
                 created_at, updated_at, finished_at NULL,
                 status text CHECK (status IN ('uploading','finished','cancelled','interrupted')),
                 scan_id uuid NULL FK scan_runs ON DELETE SET NULL, cleanup_pending bool
upload_folders   id uuid PK, batch_id FK, name text NULL（零散文件组）, position int,
                 status text CHECK (status IN ('pending','uploading','done','cancelled','failed')),
                 track_count int, total_bytes bigint
upload_files     id uuid PK, folder_id FK, relative_path text, is_audio bool, size bigint, received bigint,
                 hash_state bytea NULL, sha256 bytea NULL,
                 state text CHECK (state IN ('pending','staged','same','skipped','published','failed','cancelled')),
                 error text NULL
```

不改 `library_roots`。down 脚本删除三张表。

## 6. 接口（`/api/v1/library/uploads`，仅管理员）

| 方法与路径 | 作用 |
| --- | --- |
| `GET /targets` | 可选的上传目录：`{"items":[{root_id,name,path,writable,available_bytes}]}` |
| `POST /` | 带清单创建批次（201，返回完整批次）；目录不可写 503 `upload_unwritable`，空间不够 507 `insufficient_space`，目录停用或不存在 409 |
| `PUT /{batch}/files/{file}?offset=N` | 上传一块（`application/octet-stream`，不超过 32 MiB），只返回这个文件对象；偏移不对 409 `offset_conflict` |
| `DELETE /{batch}/folders/{folder}` | 取消一个文件夹，删除它的暂存，返回完整批次 |
| `DELETE /{batch}` | 全部取消，返回完整批次 |
| `GET /{batch}` | 完整批次，供前端在发布阶段对账 |
| `GET /?page=` | 最近上传，每页 10 条 |

- 完整批次：`{id,status,root_id,root_name,created_at,updated_at,finished_at,scan_id,scan_status,folders:[{id,name|null,status,track_count,total_bytes,files:[{id,relative_path,size,received,state,error}]}]}`。每组的 `track_count` 为该组清单音频数。`root_name` 在目录被移除后为 `null`。
- 最近上传每项：批次信息（同上，不含 folders）加 `folder_names`（零散文件组不计入）、`loose_count`（零散文件数）、`track_count`（本批 `state=published` 的音频文件数）、`failed_count`、`skipped_count`。
- 整批都有结论后，对本批发布过的位置发起一次范围扫描（增量），并把 `scan_id` 写回批次：文件夹组按文件夹扫描；零散文件只覆盖根目录顶层的这些文件，不能退化成整个根目录的递归扫描。扫描已在进行时沿用现有的扫描协调机制。
- 错误按 `error-handling.md` 的分类返回；目录停用/移除优先复用 library 现有的错误码。日志遵守 `logging-guidelines.md`，不记录文件内容。

## 7. 前端

- 上传队列（`upload-queue.ts`）放在 React 外部，通过 `useSyncExternalStore` 读取；切换路由时上传继续；有批次时注册 `beforeunload` 提醒。两个文件同时上传，块按顺序发送；一块失败按 1s、2s、4s 退避重试，仍失败就标为失败，可重试。
- 队列记住目标 `rootId`，选择阶段可以换，开始上传后锁定。上次用过的目录记在 `localStorage`（读写包 try/catch）；记录失效时选第一个可写目录。
- 分组：拖入或选择的顶层文件夹各成一组；零散文件合成一组，名称显示为“零散文件”，`name` 传 `null`，路径只有文件名；同一相对路径重复添加时以后加的为准。
- “上传到”选择器放在拖放区上方：显示目录名、路径、剩余空间；只读的显示“只读”且不可选。
- 状态：① 空闲；② 清单；③ 上传中；④ 完成提示（顶部 toast，附“查看”链接到 `/settings/library/scans/<scan_id>`）；⑤ 不可上传（没有启用中的目录 → 链接到“目录与扫描”；所选目录只读或空间不足 → 说明）。跳过的同名文件在所在组下列出，不提供操作。图标与文字按 `ui-icons-over-text` 约定。
- “最近上传”显示时间、目录名、文件夹名（零散文件显示“N 个零散文件”）、曲目数和结果。

## 8. 部署

- 部署文件回到 main，再做一处改动：`compose.prod.yaml` 与 `deploy/nas/compose.yaml` 去掉 `/music` 挂载的 `read_only: true`。第一版加的 `ROOMUSIC_UPLOAD_DIR`、`/data/uploads` 与 `/prep/uploads` 挂载、`./data` 0755 全部撤掉。
- `scripts/check-production-compose.sh`：回到 main，再把断言改为 `/run/secrets` 只读、`/music` 可读写。
- 文档：`docs/install-nas.md`（运行身份对音乐文件夹要有读写权限；排错表同步）、`README.md` 与 `README.en.md`（只读表述与上传功能）、ADR 原则 5、`deployment-environment-contracts.md`（音乐挂载可读写）。`.env.prod.example` 回到 main。
- 不兼容旧部署：旧 Compose 的 `/music` 仍只读，上传页把这些目录显示为“只读”。
- 回滚：迁移 0145 的 down 删除三张表；上传进去的文件就是普通音乐文件，留在原处。
