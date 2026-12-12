# 设计：整理结果手动写入文件标签

调研依据见 `research/tag-library.md`、`research/infrastructure.md`、`research/effective-values-and-scan.md`。

## 1. 规则修订（新 ADR 0016）

- 新 ADR `docs/architecture/adr/0016-manual-tag-writeback.md`：只有本功能的专用写入操作可以改音乐文件，且只改标签、封面、歌词，不改音频数据、不改名、不移动、不删除；扫描、自动整理、模型修正、管家通用接口仍不碰文件。
- 同步修订：`.trellis/spec/guides/product-goals.md:153`、ADR 0002 :209 与 ADR 0003 :172、附录 :13 加指向 0016 的修订注、`.trellis/spec/backend/agent-and-operation-guidelines.md:96-98,168-170`、README :170。

## 2. 写入内容

### 2.1 取值

- 取每个字段当前生效值（`catalog_field_layers` 的 shown 行，`release_effective` / `track_effective`）。
- 跳过：待核实模型值（`trustedCurationField` 同款条件，流派逐项）、插件待核实封面和歌词（`unverified_plugin_version`）、编号图片兜底封面（`fallback:true`）。被跳过的字段保持文件原值。
- 只写与文件当前标签不同的键；一个文件没有差异就不碰它。
- 有效值为“显式空”而文件有值时，删除该键。

### 2.2 字段映射（TagLib 通用属性名，由 TagLib 转成各格式写法）

| 有效值字段 | 标签键 |
|---|---|
| 发行 title | ALBUM |
| album_artist | ALBUMARTIST |
| release_date（无则 year） | DATE |
| first_release_date | ORIGINALDATE |
| genre（多值） | GENRE |
| label | LABEL |
| catalog_number | CATALOGNUMBER |
| barcode | BARCODE |
| album_types | RELEASETYPE |
| media_type | MEDIA |
| country | RELEASECOUNTRY |
| 曲目 title | TITLE |
| artist | ARTIST（展示串）+ ARTISTS（按 artist_credits 顺序的多值） |
| track_number / disc_number | TRACKNUMBER / DISCNUMBER |
| isrc | ISRC |
| works | WORK |
| role_credits | 按角色：COMPOSER、LYRICIST、ARRANGER、CONDUCTOR、PERFORMER、REMIXER 等，多值 |
| lyrics | LYRICS（文件旁已有同名 .lrc 时不写） |
| artwork | 前封面图片（替换原前封面，其余图片保留） |

不写：edition、source_type、album_title、alias、duration_ms、recording_title、只有外部层的包装与碟 ID 等，以及只有扫描值的字段（不会有差异）。

### 2.3 跳过整张专辑或文件

- CUE 分轨专辑：整张跳过（曲名艺人以 .cue 文本为准，改内嵌标签无效）。
- 所在目录未授权写入，或不可写（只读挂载，按 `probeTarget` 试写）。
- 格式 TagLib 打不开或写失败；DSF/DFF 先用合成样本核实，不行则列为不支持。
- 每项跳过带原因代码，进汇总。

### 2.4 目录授权

- `library_roots` 加列 `tag_writeback_enabled boolean NOT NULL DEFAULT false`，迁移后所有目录（含 `/music`）未授权。
- 管理员同源 `PUT /api/v1/library-roots/{id}/tag-writeback`，严格单字段 `{"enabled":true}`，仿 `scan-interval`（`library-folder-contracts.md` “曲库目录的扫描方式”）。开启时用 `probeTarget` 试写，写不进返回 409 `root_unwritable`；停用、注册中的目录返回 409。`GET /api/v1/library-roots` 带出该字段。
- 写入与恢复的每批在 `FOR SHARE` 锁住目录行时复核授权；撤销授权后剩余文件跳过，原因 `root_not_authorized`。
- 授权接口登记进管家接口排除表（`steward/apitools/exclusions.go:12`），管家不能开关。

## 3. 写文件流程（单个文件）

1. 在登记表写一行 `state='writing'`，含原标签快照（见 §4）和要写的键值。
2. 在同目录复制为点开头的临时文件 `.roomusic-tagwrite-<id>`（扫描会跳过点开头文件，`library/scan_filter.go:39`），保留权限与属主。
3. 用 go-taglib 在临时文件上写标签、封面、歌词。
4. 用本项目解析器重算内容指纹，必须与原文件一致（只改了标签）；不一致则删除临时文件，记失败。
5. fsync 后原子 rename 覆盖原文件，登记写后大小、mtime，`state='done'`。
6. 启动时清理 `state='writing'` 遗留：临时文件在就删除，原文件未被替换则标失败。

后果：rename 换了 inode，硬链接到下载目录的文件会分开（原做种文件不变，曲库这份占新空间）。

路径解析复用 `os.OpenRoot` 与目录描述符不跟随符号链接的做法（`playback/open.go:66-105`、`library/upload/filesystem.go:41-80`）。

## 4. 登记与“认出自己写的”

### 4.1 表

- `tag_writeback_files`：root_id、相对路径、track_id 列表、首次写入前的原标签快照（键值 JSON；原封面存为文件引用，原歌词存文本）、当前已写入的键值、写后 size+mtime、内容指纹、state、更新时间。首次写入的原快照永不被后续写入覆盖；恢复以它为准。
- `tag_writeback_runs`：一次写入或恢复的运行（单张、管家、批量都是一次运行），范围、请求者、来源（ui/steward）、幂等键、state、游标、计数、跳过原因统计。仿 `curation_redo_runs`（`migrations/0132_curation_redo.sql:54-70`）。
- 原封面二进制放数据目录下的专用子目录，按内容哈希命名。
- 不进 `operations` 表：全新重做会倒序撤销操作（`curation/redo_reset.go:13-22`），0156 会清扫旧操作（`migrations/0156_prune_swept_operations.sql:30`）。

### 4.2 扫描识别

- 解析文件时查登记：同一路径有 done 登记，且文件当前标签里每个已写键的值都等于登记的写入值 → 在生成观察之前，把这些键换回原快照的值（封面、歌词同理）。结果：扫描事实、观察、`source_digest`、候选签名都和写入前一样，修正不失效、模型不重跑、不重新识别。
- 文件某个已写键的值和登记的不同（被其他软件改过）→ 这个文件的登记标为 `superseded`，按文件当前标签正常处理，此文件不再可恢复。
- 写入后在同一事务里把按 size+mtime 判断有效性的记录改到新值：曲目扫描快照（播放时的 `ErrSourceChanged` 核对）、解析缓存行、分析有效性快照（`audio-analysis-contracts.md:24-35`）、识别用的文件摘要（`0102_curation_program_match.sql:1-14`）。实现时先列全依赖 size/mtime 的地方，逐一处理。

## 5. 恢复原标签

- 单张专辑恢复、一次批量运行整批恢复（也是一次运行，走同一后台执行器）。
- 恢复 = 按原快照写回：写入时加上的键删除，改过的键恢复原值，原封面放回。标签值与 ID3v2 版本恢复一致，标签帧的排列可能与原文件不同。
- `superseded` 的文件跳过，原因“文件已被其他软件修改”。
- 恢复成功后删除该文件的登记和原封面文件。

## 6. 协调

- 每批写入前：`TryLockScanCoordination`（`library/scans.go:174`），忙则本批稍后再试；`GuardRedoWrite`（全库重做期间不写）；备份锁 `postgres.BackupLockHeld`；目录登记行 `FOR SHARE`。
- 写完不必主动请求扫描（标签已被识别，扫描结果不变）。目录监听仍会因 mtime 变化来扫，命中登记后不产生变化。

## 7. 运行与接口

- 一个后台执行器，仿 `RedoRunner`（`curation/redo_runs.go:36-72`、`redo_reset.go:19-140`）：每批 20 个文件，游标与本批结果同事务提交，单文件失败计数后继续，可取消，重启续跑。同一时间一个运行。
- 接口（管理员）：
  - `GET /api/v1/admin/tag-writeback/preview?release_id=` 单张预览：每个文件 旧值→新值，跳过项与原因。
  - `POST /api/v1/admin/tag-writeback/preview` 范围汇总：scope = library | root(root_id) | filter(q, attention)；返回专辑数、文件数、各字段改动数、跳过数（按原因）。
  - `POST /api/v1/admin/tag-writeback/runs` 启动（幂等键）；`GET .../runs/current`；`POST .../runs/{id}/cancel`；`POST .../restore`（release_id 或 run_id）。
- 筛选范围需要一个不分页取全部匹配 release_group ID 的读取，复用 `catalog/groups.go:55-80` 与 `catalog/search_lists.go:54` 的条件。

## 8. 管家工具

- `tag_writeback_preview`（read）：单张或指定专辑列表的预览。
- `tag_writeback_write`、`tag_writeback_restore`（shared）：只接受明确的专辑列表，一次调用启动一次运行；整库或整目录只能在界面发起。
- 写文件不能用通用撤销，标为不可撤销：assistant 模式需用户确认；steward 模式转人工，不自动送审通过（`steward-review-contracts.md:113,163-164`）。
- 新路由登记：管家具名工具或排除表（`steward/apitools/exclusions.go:12`），重生成 `routes.json`。

## 9. 界面

以 `research/ui-design.html` 为准（2026-12-12 确认，目录授权用方案 A）。下面是原规划，与稿不一致处按稿。

- 设置页曲库目录列表每行加“允许写入文件标签”开关（与扫描方式同处），只读目录开关禁用并提示原因。
- 没有任何已授权目录时，写入入口的对话框提示先去授权并带链接。
- 专辑详情“更多”菜单“管理”组加“写入文件标签”（`release-admin-actions.tsx` extraActions）：对话框列出每首 旧值→新值与跳过项，确认后执行；结果用顶部提示，带“恢复”。已写过的专辑菜单里有“恢复原标签”。
- 专辑列表工具条加“写入文件标签”入口：选范围（整个曲库 / 某个音乐目录 / 当前筛选结果）→ 汇总 → 确认 → 后台运行，进度进后台任务面板（`features/background/`），运行中可取消，完成后可整批恢复。
- 界面按项目设计规范，先出设计稿给 qlqq 看，确认后实现。

## 10. 依赖

### 10.1 MP3 保持原 ID3v2 版本

- go-taglib 的 C++ 胶水（`taglib.cpp`）用 `file.save()`，TagLib 2 默认写 ID3v2.4，Go 接口不能选版本。
- 做法：把 go-taglib 以源码引入仓库（`backend/third_party/taglib/`，保留 LGPL 许可证与来源说明），改胶水层：保存 MPEG、WAV、AIFF、DSF 时先读已有 ID3v2 头的主版本，原为 4 写 v4，原为 3、2 或没有时写 v3；其他格式不变。用 wasi-sdk 重编 `taglib.wasm`，仓库内放构建脚本并记录工具链版本与产物 SHA-256，提交构建产物。
- 实现时先核实 TagLib 2.1.1 对 WAV、AIFF、DSF 的 save 是否接受版本参数，不接受的按实际情况记录。
- v2.3 没有标准多值：多值键（GENRE、ARTISTS 等）由 TagLib 合成单值写入，预览里如实显示合成后的值。

### 10.2 模块


- 新增 Go 模块 `go.senan.xyz/taglib v0.15.1`（LGPL-2.1，内嵌 Wasm，经 wazero 运行；它要求 wazero v1.11.1 的 2026-04-28 伪版本，本项目已有 v1.12.0，最小版本选择取 v1.12.0，需跑插件与写标签测试确认兼容）。依赖门禁按 `merge-run-dependency-gate` 要求登记。
