# 管理员音乐上传合同

## HTTP 接口

所有路径相对于 `/api/v1/library/uploads`。集合路径带或不带末尾斜线均可。

认证按请求头分流（`library/httpapi/uploads.go` 的 `authenticate`）：

- 带 `Authorization` 头：只走访问令牌，不认 Cookie，也不做同源校验。由 `app` 装配的 `TokenAuthenticator`（实现是 `steward/token/bearer`，与 MCP 共用同一实例和来源限流）处理来源（带 `Origin` 时）、限流、解析与校验，失败时已写出 401/403/429/503。令牌所属用户须是管理员，否则返回 403 `forbidden`；范围须是 `read_write` 或 `upload`，否则返回 403 `forbidden`（“此令牌没有上传权限。”）。头格式不对按 401 处理，不回落到 Cookie。
- 不带该头：管理员会话，写请求使用同源守卫（原有行为）。

`library` 不引用 `steward` 包：接口 `TokenAuthenticator` 与 `TokenCaller{User,TokenID,TokenName,CanUpload}` 定义在 `library/httpapi`，由 `app/steward.go` 的 `accessTokens` 适配。标识是 UUID，时间为 RFC 3339，大小和偏移的单位为字节。

| 方法和路径 | 请求 | 成功响应 |
| --- | --- | --- |
| GET `/targets` | 无 | 200，`items` 数组，每项含 `root_id,name,path,writable,available_bytes` |
| POST 集合 | JSON 清单，最多 1 MiB | 201，完整批次 |
| PUT `/{batch}/files/{file}?offset=N` | `application/octet-stream`，最多 32 MiB | 200，当前文件 |
| DELETE `/{batch}/folders/{folder}` | 无 | 200，取消指定组后的完整批次 |
| DELETE `/{batch}` | 无 | 200，取消后的完整批次 |
| GET `/{batch}` | 无 | 200，完整批次 |
| GET 集合 `?page=1` | 正整数页码，默认 1 | 200，`{items,pagination:{page,page_size,total}}`，每页 10 条 |

目标只列启用中的登记根，按登记路径排序。管理员可见完整路径，名称取路径最后一段。探测在目标顶层创建并删除隐藏文件。剩余空间来自文件系统，无法读取时返回 0；可写性独立探测。没有目标时返回空数组。

## 清单与响应

```json
{"root_id":"00000000-0000-4000-8000-000000000001","folders":[{"name":"专辑","files":[{"relative_path":"专辑/CD1/01.flac","size":12}]},{"name":null,"files":[{"relative_path":"单曲.mp3","size":20}]}]}
```

- 每组必有 `name` 和至少一个文件。命名组的路径以该组名加斜线开头。零散文件组以 null 表示，一批最多一组，每个路径只有文件名。零字节文件发送 offset=0 的空 PUT。
- 路径在所选根内，以斜线分隔，每段最多 255 字节，全长最多 1024 字节。拒绝绝对路径、反斜线、空段、隐藏段（含点和双点）、控制字符。组名不可重复，全批文件路径不可重复，文件不可同时作为父目录。大小必填、非负，批次总大小使用 int64。
- 扩展名忽略大小写。音频复用扫描器的支持及候选格式；附件复用附件扩展名表，另接受 lrc、cue、log。其他格式拒绝。
- 完整批次字段为 `id,status,root_id,root_name,created_at,updated_at,finished_at,scan_id,scan_status,token_name,folders`。`token_name` 是用令牌建批时的令牌名称快照，网页上传为 null，始终输出。每组含 `id,name,status,track_count,total_bytes,files`，其中 `track_count` 为组内清单音频数，`total_bytes` 含附件。每个文件含 `id,relative_path,size,received,state,error`。删除登记根后，`root_id`、`root_name` 均为 null。未结束时 `finished_at` 为 null。
- 最近上传按创建时间及 ID 倒序，含全部批次字段（除 folders）及 `folder_names,loose_count,track_count,failed_count,skipped_count`。名称列表按清单顺序排，仅零散文件时为空数组。`track_count` 只统计本批 `state=published` 的音频文件。零散计数含组内附件，失败数、跳过数按对应文件状态计。
- `scan_id` 和 `scan_status` 在没有关联扫描时均为 null。关联后使用扫描本身的状态：running、succeeded、incomplete、failed 或 canceled。

## 状态与持久化

迁移 0145 新增 upload_batches、upload_folders、upload_files。批次保留建批时的 root_path，root_id 外键在根删除后置空；组名允许 null。下行只删除三张上传表。

迁移 0169 给 upload_batches 加 `token_id`（外键 steward_access_tokens，ON DELETE SET NULL）与 `token_name`，CHECK `token_id IS NULL OR token_name IS NOT NULL`：吊销不改两列；令牌行随用户删除时只清空 token_id，名称保留，用来追溯来源。

- 批次从 uploading 进入 finished、cancelled 或 interrupted。组状态为 pending、uploading、done、failed、cancelled。整批取消保留此前发布的文件。
- 文件状态为 pending、staged、same、skipped、published、failed 或 cancelled。每块按持久化偏移追加并 fsync，再记录 received 和累计 SHA-256 状态。批次行锁只用于预留与提交（2026-12-20）：锁内核对偏移与状态后释放，锁外写盘、fsync、累计哈希并比对目标，再取锁核对批次仍在上传、文件仍在该偏移后提交；同一文件的分块由进程内按文件的互斥串行，防止两个请求在同一偏移写入或截断。写盘期间批次被取消或中断时，清掉锁外可能重建的暂存并返回 `upload_state_conflict`。重试使用服务端偏移；终块回执丢失可在 size 处发送空块重新收尾。
- 收齐后，目标不存在则 staged；目标内容相同则 same，不同则 skipped。same 和 skipped 删除暂存、error 为 null。组内无待传或失败文件时自动发布。发布中同名竞争再次比摘要，结果为 same 或 skipped。
- 可重试的文件系统错误记 failed，error 为稳定错误码。组内可单独重试失败文件。取消将未完成文件设为 cancelled。服务启动及之后每小时清理超过 24 小时无进展的批次，未完成文件记 failed 和 upload_interrupted。终态清理失败保留 cleanup_pending 供重试。

## 文件系统与扫描

- 暂存在 `<选定根>/.roomusic-staging/<batch_id>/<folder_id>/<file_id>`。取消单组仅移除该组暂存；批次结束、取消或中断时移除批次暂存，并移除已空的 .roomusic-staging。根已停用、移除或改址时按建批路径清理。
- 建批、接收块及发布在事务内校验并共享锁定根。路径变更后原批次不可继续写。各层使用相对目录描述符检查并禁止跟随符号链接，只允许普通文件。Linux 用 renameat2(RENAME_NOREPLACE)，不支持该调用的文件系统及其他受支持平台使用 link + unlink。只新增文件，新建目录权限 0755，新文件权限 0644。以 root 运行时，新建目录沿用上一级目录的属主和属组，发布的文件沿用目标目录的属主和属组。改属主失败不影响上传。
- 有已发布文件的终态批次发起增量扫描，并在创建扫描的同一事务关联 scan_id。只含 same、skipped 或未发布即取消的文件时没有扫描。扫描协调锁被占用（无论是否有扫描在跑）时保留待处理标记，后台稍后重试，此时 scan_id 暂为 null。
- 命名组按实际发布过文件的顶层文件夹扫描，零散组只访问实际 published 的顶层文件；零散文件不扩展为根的目录覆盖范围。已同步发布且大小、修改时间仍符合批次记录的文件可立即解析。

## 错误合同

| HTTP | code | 含义 |
| --- | --- | --- |
| 400 | invalid_id / invalid_json / invalid_input | 路由标识、JSON 格式、清单、路径、偏移或页码无效 |
| 401 / 403 | unauthorized / forbidden / origin_forbidden | 未登录或令牌无效、非管理员、令牌范围不够或来源被拒 |
| 429 | too_many_attempts | 令牌认证失败过多，与 MCP 合并计数 |
| 404 | not_found | 未找到批次或其指定文件、组 |
| 409 | root_disabled | 所选登记根已停用、不存在或已改址 |
| 409 | upload_state_conflict | 当前状态不能执行这项操作 |
| 409 | offset_conflict | details.offset 为服务端已接收的字节数，十进制字符串 |
| 413 | chunk_too_large / manifest_too_large | 分块超过 32 MiB 或清单超过 1 MiB |
| 415 | unsupported_media_type | 分块类型不符 |
| 503 | upload_unwritable / database_unavailable | 目录可写探测失败、文件系统不可写或上传服务暂不可用 |
| 507 | insufficient_space | 已知空间小于清单大小，或实际写入时空间或配额耗尽 |
