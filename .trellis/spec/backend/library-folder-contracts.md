# 音乐目录浏览合同

## 1. 范围与触发

新增或修改目录浏览的范围、列表、鉴权或响应时读取本合同。文件系统列举归 `library.ListFolders` / `library.ListFoldersWithin`，REST、鉴权与登记标记归 `library/httpapi`；不修改源目录，不递归，与登记目录共用路径校验，不需要迁移。

## 2. 接口签名

`GET /api/v1/library-folders?path=<规范绝对路径>`，仅管理员，只读，不要求 Origin 或幂等键。

```json
{"path":"/","parent":null,"can_go_up":false,"registered":false,"selectable":false,"deployment":"docker","empty":false,"truncated":false,"items":[{"name":"music","path":"/music","registered":false,"selectable":true}]}
```

`path` 必为非空规范绝对路径；普通模式仅 `/` 的 `parent` 为 null，其余字段必传；`items` 无结果为 `[]`。`selectable` 表示当前目录或条目可供选择。普通模式只有 `/` 不可选。`registered` 表示已登记为扫描目录，包含停用状态，不阻止浏览或选择。

`deployment` 表示部署方式，设置了 `ROOMUSIC_BROWSE_ROOTS_FILE` 时为 `"fnos"`（飞牛安装包），否则为 `"docker"`。`empty` 表示当前目录没有任何非隐藏条目，文件和文件夹均计入，名称以 `.` 开头的条目不计入，起点 `/`、浏览根文件列出的首层以及截断结果均为 `false`。

目录内模式：`GET /api/v1/library-folders?root_id=<uuid>[&path=<规范绝对路径>]`，同样仅管理员。`library.ListFoldersWithin(input, rootPath, reservedPaths, limit)` 复用普通模式的根内列举；先鉴权，再校验 UUID、通过 `LoadRootLocation` 查登记根，然后才访问文件系统。

## 3. 输入、输出与安全合同

- 普通模式缺省或空 `path` 等价于 `/`。首层根据 `/proc/self/mountinfo` 只显示非伪文件系统挂载点所在的顶层目录；忽略容器根自身，挂载信息不可读时列出所有合格的顶层目录。设置 `ROOMUSIC_BROWSE_ROOTS_FILE`（飞牛原生包）时，首层改为每次请求读取该文件：每行一个绝对路径，只列合格、已规范化、真实存在的目录，`name` 与 `path` 都是完整路径；文件不存在时为空列表。飞牛模式下授权列表就是允许范围（2026-12-19 起，上架审核指出可列出宿主 `/tmp`）：`/` 以外的浏览路径、登记与改路径都必须等于列表某项或在其之下，否则在访问文件系统前按下表拒绝；授权目录本身的 `parent` 为 `/`（回到列表），子目录的上一级仍在范围内时照常返回。范围检查在 `registeredRootAvailable`（读取：校验、浏览、扫描、监听、播放、分析）与 `OpenMusicDirectory`（写入）两处，已登记但移出列表的目录随之不可用（扫描记 `root_unavailable`，播放、写回失败），放回列表后不用重启即恢复。Docker 模式（未设置该变量）不受影响。
- 非空输入必须是规范绝对路径。根目录仅供浏览；其他目录均须符合登记条件。系统目录（`/proc /sys /dev /etc /usr /bin /sbin /lib /lib32 /lib64 /libx32 /boot /run /app`）按真实路径排除自身和后代，不存在的跳过。数据、备份目录同时排除自身、后代与祖先。比较按路径段进行。
- 各层使用 `os.ReadDir`，只返回真实、非隐藏、有效 UTF-8 的直接子目录，过滤后按名字字节序返回至多 2000 项。有更多合格目录时标记 truncated。根以下可直接按合格路径浏览，无需它属于挂载点。
- 普通模式仅 `/` 的 parent 为 null，其他目录均可返回父层（飞牛模式下授权目录本身返回 `/`）。目录内模式仅可进入登记根及其子目录，登记根本身不可选，且不能向上导航。
- RequireAdmin 必须在列目录和查登记前执行；通过单条只读查询为当前路径和返回条目补标记，不能扫描全部登记目录或逐条查询。SQL 使用参数数组，无状态过滤；查询消费 request.Context。
- 成功只向管理员暴露允许范围内的绝对路径。`os.ReadDir` 返回权限错误时，错误详情中的 `uid`、`gid` 为进程有效 UID、GID 的十进制字符串。路径错误响应不含路径或操作系统错误原文；DB 失败不能伪装成全部未登记。

## 4. 校验与错误矩阵

| 情况 | 响应 |
| --- | --- |
| 未登录 | RequireAdmin 的 401 |
| 普通成员 | 403 forbidden |
| 相对路径、含 `..`/`.`/重复分隔符/尾斜杠的非规范路径 | 400 invalid_library_path / 打不开这个文件夹 |
| 越界（含飞牛模式下不在授权列表内）、不存在、非目录、任一层符号链接、路径校验失败或读取目录时发生权限错误以外的错误 | 同上，不泄露路径 |
| 当前目录存在但运行身份无读取权限（`os.ReadDir` 返回权限错误） | 400 `library_folder_permission_denied` / 没有读取此文件夹的权限。`details` 带 `uid`、`gid`（进程有效 UID/GID），设置了浏览根文件时另带 `deployment: "fnos"`（界面改为提示去飞牛授权目录里勾选），不含路径 |

以 root 运行仍被拒绝读取，通常是网络存储把 root 降权了（开了 root_squash 的 NFS），DAC_OVERRIDE 不起作用：文件夹浏览收到 `uid` 为 `"0"` 时，界面改说这种可能并建议把 PUID、PGID 改为音乐目录的属主；扫描诊断在读取时按进程身份生成文字（`scans.go` 的 `scanProcessIsRoot`），root 下 `permission_error`、`walk_error`、`root_unavailable` 补同样的处理办法，非 root 时文字不变。
部署模板的 postgres 准备脚本在 `PUID` 非 0 时把 `data`、`backups` 里属主或属组不对的文件改回 `PUID:PGID`（`chown -h`，改不了只告警），以 root 运行过再改回普通用户时不用手动 `chown -R`；`PUID` 为 0 时不动。
| 目录内模式 root_id 非 UUID / 登记根不存在 | 400 invalid_id / 404 not_found，角色校验先于存在性 |
| 目录内模式路径在登记根外 | 400 invalid_library_path / 打不开这个文件夹 |
| 登记查询失败 | 既有安全 503 数据库错误信封，不返回部分标记 |

响应使用统一 WriteJSON/WriteError，JSON 为 `application/json`、`Cache-Control: no-store`。

## 5. 示例与验证

- 挂载 `/music` 与 `/mnt/downloads` 时，起点列出 `music` 和 `mnt`。进入 `/mnt` 后按普通规则列出真实子目录，两个挂载路径均可登记。
- 测试覆盖挂载信息过滤、不可读时回退、保留目录边界、非规范或符号链接路径、登记状态、按字节排序与截断。登记根内浏览另覆盖角色、非法或未知 ID、根外导航和选择限制。
- API 样本中的临时目录替换为 `/music`。首层条目取决于运行环境，样本不得包含宿主机实际路径。

## 曲库目录的扫描方式

设置页从管理员目录列表 GET /api/v1/library-roots 获取 `scan_watch_mode`、`poll_interval_minutes` 与 `track_count`。后者为该目录当前存在的曲目数，空目录为 0，只随目录列表返回。realtime 表示实时监听，scheduled 表示定时扫描；待基线、注册中、已停用时模式为 null，停用由目录 status 表示。浏览文件夹仍使用 library-folders。

管理员同源 PUT /api/v1/library-roots/{id}/scan-interval 严格接收单字段对象，如 `{"poll_interval_minutes":240}`。合法值为 15、60、240、720、1440；成功以 200 返回该对象。间隔实际改变后重新计算到期时间，重复保存不会推迟执行。非法 ID 或间隔返回 400，未知根 404；鉴权、同源与服务错误沿用目录接口。
