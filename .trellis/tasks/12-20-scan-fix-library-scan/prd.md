# 扫描与写回：并发 map、流派平方级、安全打开、歌词匹配、TagLib

- 父任务：../12-20-scan-fixes/prd.md
- 通用约定：../12-20-scan-fixes/agent-guide.md
- 扫描系统已经够稳，只做小修，用现有行为对照，确认没有倒退。
- 行号基于扫描基线，动手前重新核对。

## 需求

### R2 扫描时写回基线 map 被并发读和删，进程崩溃（中，会致崩溃）

- 位置：
  - 读：`library/scan_pipeline.go:87-88`，worker 协程里的 youngUntil 读 `writebacks.files`。
  - 删：`library/writeback.go:223`，apply 在调用方协程里 delete 同一个 map。同一目录共享一个 *writebackDirectory。
- 触发：写回过的目录又被外部工具改了多首，并且在同一轮扫描里。
- 后果：
  - `fatal error: concurrent map read and map write`，整个服务退出。
  - 删除没有落库，下次扫描可能再崩。
- 要求：worker 不再读共享 map。在 prepare 阶段把该文件需要的基线按值复制进 scanAudio，或用别的方式消除共享读写，保持现有判定结果不变。

### R12a 流派值累积是平方级（中）

- 位置：
  - `library/parser/tags.go:87`：每来一条流派，都对全部已收集的值重跑 `SplitGenres(append(...))`。
  - `flac.go:95`：注释条数没有上限。
- 后果：畸形文件能让扫描工作者卡住数小时，而且无法取消。
- 要求：
  - 改成增量累积，维护已见键集合；
  - 设合理的条数上限，在报告里写明数值和理由；
  - 查同一解析器里其他多值字段（艺人、作曲等）有没有同类平方级写法，有就一起改。

### L4 扫描器先 Lstat 再按路径打开

- 位置：`library/sidecar_lyrics.go:76/80`；`library/scanner.go:1529-1537` 加 `os.ReadFile`。
- 风险：在两步之间，文件可能被换成符号链接、FIFO 或 /dev/zero。
- 要求：
  - 改用播放、写回、上传已在用的安全打开方式：O_NOFOLLOW、非阻塞、打开后 fstat 确认是普通文件、读取设上限；
  - 复用现有函数，不再写第二份；
  - 同包里同类的“先 Lstat 再按路径读”一并改掉。

### L8a 写回判断同名歌词的规则比扫描窄

- 位置：
  - 写回：`tagwriteback/filesystem.go:73-86`，要求主名完全相同，扩展名只列 8 种大小写。
  - 扫描：`library/sidecar_lyrics.go:39-56`，NFC 规范化后不分大小写比较。
- 后果：`Song.flac` 加 `song.lrc`，扫描认作外挂歌词；写回却判断没有外挂，于是把歌词写进内嵌标签，违反规范。
- 要求：两边共用一个匹配函数。放在依赖方向允许的位置，被取代的那份删掉。

### S-TagLib1 TagLib 编译缓存放在共享临时目录（中，安全）

- 位置：`third_party/taglib/taglib.go:354`，缓存目录是 `os.TempDir()/go-taglib-wasm-<uid>`。
- 现状：
  - wazero 的 cache.go 在 mkdir 遇到已存在的目录时，只检查它是不是目录。
  - 飞牛原生包里 cmd/common 没设 TMPDIR，程序以包用户 roomusic 运行。
- 风险：本机其他账户可以预先建好这个目录，往里植入机器码。
- 要求：
  - 缓存放进数据目录，参照 `plugins/store.go:123` 插件运行时的做法；或改用内存缓存。在报告里说明选哪种、为什么。
  - 旧的临时目录不再使用，不做迁移。

### S-TagLib2 TagLib 调用无超时、无内存上限

- 位置：`taglib.go:367-370/418/585`。另外，写回时以读写方式挂载了 /proc/self/fd。
- 要求：
  - 给 wazero 运行时设内存页上限，给每次调用设超时，超时后实例被关闭。上限按最大合理文件（大封面）估算，在报告里写明数值。
  - 挂载范围收窄到实际需要的最小权限：读取只读，写回只放开目标文件。

### L12 目录操作列表读行后没查 rows.Err

- 位置：`library/httpapi/root_operations.go:78-110`。
- 后果：中途断连时回 200 和不完整的列表。

### 文档：写回恢复不查硬链接

- `prepare.go:368` 的 `!recovering && hardLinked(info)` 理由成立：恢复时要把中断的写回改回去。
- `tag-writeback-contracts.md:56` 的“单链接”和 `docs/install-nas.md:158` 的“有硬链接的文件会跳过”要补上恢复时的例外。只改文档，不改代码。

### 死代码

- `library/content_fingerprint.go:13`
- `library/parser/tags.go:146`

删除前用 deadcode 或 grep 确认没有调用方。

## 范围

- 允许改：
  - `backend/internal/library/`，不含 `library/upload/chunks.go`，它属于数据库子任务；
  - `backend/internal/tagwriteback/`；
  - `backend/third_party/taglib/`；
  - 共用匹配函数需要落位的包；
  - 对应的规范与 docs。
- 不改：curation、catalog、playback。

## 验收

- [ ] worker 协程不再访问共享的写回基线 map。用 `-race` 跑扫描相关的单测，或做最小复现，确认没有竞争。
- [ ] 流派累积为线性，有条数上限。给一个上万条注释的合成文件，解析在毫秒到秒级完成。
- [ ] 侧车歌词与 scanner 读取的文件路径：符号链接、FIFO 都不会被跟随或阻塞。
- [ ] 写回与扫描对同名歌词的判断一致，`Song.flac` 加 `song.lrc` 时不写内嵌歌词。
- [ ] TagLib 编译缓存不在共享临时目录；调用有超时和内存上限。
- [ ] root_operations 检查 rows.Err。
- [ ] 硬链接相关文档与代码一致；死代码已删除。
