# 设计：管理员网页上传音乐

## 1. 边界

- 归属 library 能力：新增子包 `backend/internal/library/upload`（服务与持久化）和 `backend/internal/library/httpapi/uploads.go`（接口）。扫描沿用 `library.Service.StartScan`，不另起扫描路径。
- 前端放在 `frontend/src/features/library/upload/`：接口与解码、模块级上传队列、标签页组件。曲库页 `library-page.tsx` 新增 `tab=upload`。
- 只有管理员能用，沿用现有的管理员守卫与来源校验。成员接口和 Subsonic 不变。

## 2. 上传目录

- 容器内路径固定为 `<ROOMUSIC_DATA_DIR>/uploads`（生产环境是 `/data/uploads`），不新增环境变量。
- 第一次需要时（打开上传页的状态接口或创建批次）由程序 `MkdirAll(0755)` 建目录，并在 `library_roots` 登记一个上传根：
  - 新增列 `library_roots.kind text NOT NULL DEFAULT 'library' CHECK (kind IN ('library','upload'))`，并给 `kind='upload'` 建部分唯一索引，保证只有一个上传根。
  - 上传根不经过 `ROOMUSIC_ALLOWED_LIBRARY_ROOTS` 校验，因为路径由程序决定。登记动作沿用现有的根登记事务与操作记录，操作人为当前管理员。
  - 上传根不允许“改路径”，接口返回冲突，前端菜单里隐藏这一项。停用、恢复、排除文件夹与普通根相同。
  - 上传根停用时，上传页显示“上传目录已停用”，附一个跳到“目录与扫描”的链接，不自动恢复。
- 可写性检查：状态接口在上传目录里创建再删除一个探测文件，同时用 `statfs` 返回剩余空间。不可写或空间不足时，前端显示状态 ⑤。
- 权限：目录 0755，文件 0644。进程 umask 由镜像决定；创建时显式指定权限，必要时再 `Chmod`。

## 3. 暂存与原子发布

- 暂存放在上传目录内的 `.roomusic-staging/<batch_id>/`。它和目标在同一个文件系统，`rename` 是原子的。扫描器跳过以 `.` 开头的名字（`backend/internal/library/scan_filter.go:39`），暂存内容不会被扫到，实时监听也不会对它触发入库。
- 每个文件分块上传，单块上限 32 MiB，原因是 Cloudflare Tunnel 等反向代理限制单次请求体大小（常见上限 100 MB）。服务端按偏移顺序追加，同时累计 SHA-256。块的偏移不连续时返回 409，并附上当前偏移，前端从该偏移续传。
- 文件传完后（服务端已写入字节数等于清单里的大小），在 `fsync` 之后判断目标位置：
  - 目标不存在：标记为可发布。
  - 目标存在且 SHA-256 相同：标记为“内容相同，跳过”，删除暂存文件。
  - 目标存在但内容不同：标记为冲突，等管理员选择覆盖或跳过。
- 一个文件夹的所有文件都有结论、冲突也处理完之后，按文件依次 `rename` 到目标位置，必要时先 `MkdirAll` 中间目录，然后删除该文件夹的暂存目录。覆盖就是 `rename` 替换原文件。
- 清理：服务启动时，以及之后每小时，把超过 24 小时没有任何进展的批次标记为 `interrupted`，删除它们的暂存目录。

## 4. 路径规则（输入边界）

- 清单里的相对路径用 `/` 分隔，经过 `path.Clean` 后必须仍是相对路径，不能含 `..` 段、空段、NUL 或控制字符，每段不超过 255 字节，全长不超过 1024 字节。
- 第一段是分组文件夹名。零散文件由前端放进 `YYYY-MM-DD` 文件夹，日期取浏览器本地时间。
- 任何一段都不能以 `.` 开头，避免写进暂存区或产生被扫描器忽略的文件。
- 写入前对目标路径的每一层做 `Lstat`，遇到符号链接就拒绝。
- 只接受以下扩展名：
  - 音频：扫描器支持的格式与候选格式的并集（`scan_filter.go:62-78`）。
  - 附件：`.pdf .jpg .jpeg .png .gif .bmp .tif .tiff .webp`，与 `attachments.go:55` 一致。
  - 其他：`.lrc .cue .log`。
  
  前端先过滤一次，并在提示里写明略过的文件；服务端再校验一次。

## 5. 数据模型（迁移 0145）

```
upload_batches   id uuid PK, created_by uuid FK users, created_at, finished_at NULL,
                 status text CHECK (status IN ('uploading','finished','cancelled','interrupted')),
                 scan_id uuid NULL FK library_scans, updated_at
upload_folders   id uuid PK, batch_id FK, name text, position int,
                 status text CHECK (status IN ('pending','uploading','done','cancelled','failed')),
                 track_count int, total_bytes bigint
upload_files     id uuid PK, folder_id FK, relative_path text, size bigint, received bigint,
                 sha256 bytea NULL,
                 state text CHECK (state IN ('pending','staged','same','conflict','overwrite','skipped','published','failed','cancelled')),
                 error text NULL
```

“最近上传”从 `upload_batches` 读，按 `created_at` 倒序，每页 10 条。每批显示文件夹名列表、曲目数（只统计音频）、结果和对应扫描的链接。结果分三种：全部成功显示“已入库”；有失败显示“N 个失败”；扫描还在进行显示“扫描中”。

## 6. 接口（`/api/v1/library/uploads`，仅管理员）

| 方法与路径 | 作用 |
| --- | --- |
| `GET /status` | 上传根（id、状态）、是否可写、剩余字节 |
| `POST /` | 带清单创建批次，返回批次、文件夹与文件的 id；空间不够时返回 507 |
| `PUT /{batch}/files/{file}?offset=N` | 上传一块（`application/octet-stream`，不超过 32 MiB）；偏移不对时返回 409 并附当前偏移 |
| `POST /{batch}/files/{file}/resolution` | 冲突的处理：`{"action":"overwrite"\|"skip"}` |
| `DELETE /{batch}/folders/{folder}` | 取消一个文件夹，删除它的暂存 |
| `DELETE /{batch}` | 全部取消 |
| `GET /{batch}` | 批次的当前状态，供刷新页面后对账 |
| `GET /?page=` | 最近上传 |

- 一个文件夹全部有结论后，服务端自动发布。整批都有结论后，对本批发布过的目录发起一次范围扫描（模式为增量，`prepare` 限定在上传根和这些目录），并把 `scan_id` 记进批次。如果扫描已在进行，就沿用现有的扫描协调机制，不另做排队。
- 错误按 `error-handling.md` 的分类返回，日志遵守 `logging-guidelines.md`，不记录文件内容。

## 7. 前端

- 模块级上传队列（`upload-queue.ts`，放在 React 外部，通过 `useSyncExternalStore` 读取）。切换路由时上传继续；队列不为空时注册 `beforeunload` 提醒。
- 两个文件同时上传，块按顺序发送。一块失败时，用指数退避重试 3 次，仍失败就把该文件标为失败，所在行显示重试按钮。
- 拖放用 `DataTransferItem.webkitGetAsEntry()` 递归读取文件夹；选择文件夹用 `<input webkitdirectory>`。分组规则：拖入或选择的顶层文件夹各成一组，零散文件归入日期组；同名的组合并。
- 状态与示意图 ①–⑤ 一一对应（`.trellis/tasks/12-02-admin-music-upload/ui-mock.html`）。完成时通过现有的 `ToastViewport` 弹出提示，附“查看”链接到 `/settings/library/scans/<scan_id>`。图标和文字按 `ui-icons-over-text` 约定，按钮功能写在 `title` 和 `aria-label` 里。
- 刷新页面会丢掉浏览器端持有的文件对象，未完成的批次无法续传。前端加载时用 `GET /{batch}` 对账，把还在 `uploading` 的批次显示为可取消的残留；服务端 24 小时后自动清理。

## 8. 部署与兼容

- `compose.prod.yaml`：
  - app 服务增加 `"${ROOMUSIC_UPLOAD_DIR:-./data/uploads}:/data/uploads"`。
  - postgres 服务增加同一宿主路径挂到 `/prep/uploads`。准备脚本对 `/prep/uploads` 只做“属主为 root 时改归 PUID:PGID”，不改权限位。
  - 准备脚本里对 `/prep/data` 的 0700 改为 0755；`secrets`、`backups` 仍为 0700。
- `deploy/nas/compose.yaml`：沿用字面路径的写法，加一行注释掉的可选挂载与说明。不挂载时上传落在数据目录里。
- `.env.prod.example` 增加注释掉的 `ROOMUSIC_UPLOAD_DIR=`。
- 老部署（旧 Compose、只做 pull）：上传落在 `./data/uploads`，可以使用；`./data` 仍会在每次启动时被改回 0700。
- 文档：`docs/install-nas.md`、`README.md` 与 `README.en.md` 的功能列表；架构原则第 5 条（`docs/architecture/architecture-decisions.md:191`）与 `README.md:140` 的“只读”表述；`deployment-environment-contracts.md:47`；library 扫描合同新增上传根一节。
- 回滚：迁移 0145 带 down 脚本（删除三张表和 `kind` 列）。上传的文件留在磁盘上；回滚后上传根作为普通根继续存在，可以手动停用。
