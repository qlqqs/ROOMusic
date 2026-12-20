# scan-fix-library-scan 实现报告（实现代理）

## 1. 改动文件

| 文件 | 说明 |
|---|---|
| backend/internal/library/scan_pipeline.go | R2：scanAudio 新增按值复制的 writebackBase，worker 只读它；youngUntil 改收基线值。L4：parseAudio 非阻塞打开并对句柄核对普通文件 |
| backend/internal/library/writeback.go | R2：新增 writebackDirectory.baseline()（nil 安全的按值取基线）；matchesWrittenTags 改用 OpenRegularAt |
| backend/internal/library/root_write.go | L4：新增导出 OpenRegularAt（从 tagwriteback.regularAt 原样下移），及包内 openRegularPath、readRegularFile |
| backend/internal/library/sidecar_lyrics.go | L4 + L8a：读歌词改用 readRegularFile；文件名匹配改用 parser.ExternalLyricsIndex，删掉本地 key 函数和 map |
| backend/internal/library/scanner.go | L4：目录封面默认读取改为 readFolderArtwork（安全打开、16 MiB 上限），readFolderArtworkFile 去掉先 Lstat 的步骤和 name 参数；抓轨日志改用 openRegularPath |
| backend/internal/library/attachments.go | L4：附件图片改用 openRegularPath |
| backend/internal/library/parser/cue.go | L4：CUE 非阻塞打开，非普通文件返回 fs.ErrInvalid |
| backend/internal/library/parser/tags.go | R12a：流派改为增量累积（addGenres，maxGenres=64）；删除死代码 addObservationCredits |
| backend/internal/library/parser/scan_tags.go | R12a：scanTagInput 新增 genreKeys、credits 两个已见集合 |
| backend/internal/library/parser/credits.go | R12a：appendObservationCredit 由逐个比较改为已见集合 |
| backend/internal/library/parser/tag_finalization.go | R12a：CanonicalCredits 改写署名后清空已见集合 |
| backend/internal/library/parser/lyrics_sidecar_name.go（新） | L8a：共用的 ExternalLyricsIndex（Add/Lookup）与 NFC + SimpleFold key |
| backend/internal/library/content_fingerprint.go（删） | 死代码：library.ContentFingerprintOf 没有调用方 |
| backend/internal/library/httpapi/root_operations.go | L12：循环后检查 rows.Err，失败回 503 database_error |
| backend/internal/tagwriteback/filesystem.go | L4：删掉 regularAt，改用 library.OpenRegularAt；L8a：hasLyricsFile 改为读目录条目并用 parser.ExternalLyricsIndex 判断 |
| backend/internal/tagwriteback/prepare.go、recovery.go | regularAt → library.OpenRegularAt（只换调用名） |
| backend/third_party/taglib/taglib.go | S-TagLib1/2：去掉文件编译缓存；内存上限 4096 页；调用超时；只挂载单个文件 |
| backend/third_party/taglib/taglib_internal_test.go | 编译修复：newRuntime 不再有参数（见第 4 节） |
| backend/third_party/taglib/SOURCE.md | 记录 Go 运行时改动 |
| .trellis/spec/backend/genre-contracts.md | 流派增量累积、64 条上限、署名线性去重 |
| .trellis/spec/backend/library-scan-pipeline.md | worker 只读基线副本；音频与 CUE 非阻塞打开 |
| .trellis/spec/backend/lyrics-contracts.md | 外置歌词改用安全打开；同名规则只在 ExternalLyricsIndex 定义 |
| .trellis/spec/backend/tag-writeback-contracts.md | 同名 .lrc 按扫描规则判断；恢复时不要求单链接 |
| .trellis/spec/backend/library-scan-grouping.md | 删掉“播放经 ContentFingerprintOf 重算”的过时说法（播放只核对大小和修改时间） |
| docs/install-nas.md | 硬链接跳过补上“补完中断的写回”例外 |

## 2. 各需求改法与取舍

### R2 写回基线 map 并发读删
- prepareAudio 在 pending Flush 之后、构造 scanAudio 时用 `writebacks.baseline(relative)` 取一份基线值存进 `scanAudio.writebackBase`；worker 里的 youngUntil 只读这份副本。prepare 阶段（调用方协程）的 youngUntil 也走同一个按值入口。
- `writebacks` 指针保留，只给 apply 协程里的 recognizeWriteback 用（读、删 map 都在 apply）。
- 判定结果不变：零值基线 `modified.IsZero()`，matches 恒为 false，等同原来 writebacks==nil 或 map 里没有这个键。副本取在 Flush 之后，和 worker 原来看到的 map 状态一致：同一路径更早的在途槽位会先被 Flush 应用。
- 没有加锁（按 design）。

### R12a 流派平方级
- 每条值调用一次 SplitGenres，结果并入已见 GenreKey 集合（scanInput.genreKeys）；更高优先级的键替换时，同时清空列表和集合，和原逻辑一致。
- 上限：每个文件 64 个不同流派，超出丢弃。理由：真实文件很少超过 10 个；整理决定只保留 20 项（chooseGenres），64 留了余量；同包现有上限是标识符每类 32、艺人证据 100。
- 截断标记：解析结果里没有现成的截断字段；parser 包也不写日志，而且 setAudioTag 拿不到文件路径，日志没法定位。所以按现有标识符上限（maxIdentifiersPerKind）的做法静默丢弃，不加字段也不记日志。
- 同类问题：appendObservationCredit 每加一条都扫一遍全部 Credits，同样是平方级、而且没有上限，改成已见集合（scanInput.credits，首次使用时从现有 Credits 建；finalizeTags 规整改写 Credits 后清空集合）。其他多值字段：标识符每类 32 项封顶；艺人证据 100 项封顶（artistEvidenceDisplay 每次重算，最多 100×100）；Comments、AlbumTypeTags 直接追加，本来就是线性。这些都没改。
- 署名没有加条数上限，避免改变入库结果；数量受 FLAC 元数据块 16 MiB 约束。

### L4 先 Lstat 再按路径打开
- 写回包已有的 regularAt（O_NOFOLLOW、O_NONBLOCK、O_CLOEXEC，fstat 确认普通文件）原样下移为 `library.OpenRegularAt`，写回、恢复、扫描共用，tagwriteback 里那份已删。
- 扫描侧按路径读取的地方用 `openRegularPath`：以 O_DIRECTORY 打开父目录，再调用 OpenRegularAt。需要整读的用 `readRegularFile(path, limit)`（读到 limit+1 字节，超出就报错，不返回截断内容）。
  - 侧车歌词：上限沿用 parser.MaxExternalLyricsBytes（256 KiB）。读出 0 字节时放弃，和原来 size==0 的判断一致。
  - 目录封面：上限沿用 16 MiB（命名为 maxFolderArtworkBytes）。Lstat 预检整个删掉；空内容仍然报错；符号链接现在由打开时的 ELOOP 报错，原来是自定义的错误文字，结果都是读取失败。
  - 抓轨日志和附件图片：同一类“按路径打开会跟随符号链接、碰到 FIFO 会卡住”的写法，一起改了。
- 音频（parseAudio）和 CUE（parser.ParseCueSheet）：规范写明媒体节点“解析 symlink 后 Stat”，也就是要跟随符号链接，所以没有加 O_NOFOLLOW，只加了 O_NONBLOCK 并对句柄核对普通文件，防止 Stat 之后文件被换成 FIFO、卡住 worker 或遍历协程。这样写的理由：OpenRegularAt 固定带 O_NOFOLLOW，不适用于这两处。
- 没有动 library/upload/filesystem.go 的 fileAt：逻辑和 OpenRegularAt 相同，但创建权限是 0644、错误值也不同，而且它不属于扫描读取。留作遗留项。

### L8a 同名歌词规则
- `parser.ExternalLyricsIndex`：Add 只收扩展名不区分大小写为 .lrc 的名字；Lookup 先找精确的“主名.lrc”，否则找 NFC + SimpleFold 后主名相等的唯一项。.lrc 扩展名规则和 key 函数都只在这一处定义。
- 扫描：sidecarLyricsIndex 每个目录建一次索引（和原来一样），读取时调用 Lookup，再套用扫描过滤和安全读取。
- 写回：hasLyricsFile 用另开的目录句柄 Readdirnames（不移动 dir 的读取位置），建索引后调用 Lookup。只在这次要写 LYRICS 时才列目录。
- 有意的行为变化：
  - `Song.flac` 旁有 `song.lrc`、以及 NFC/NFD 写法不同的文件名，现在会判为有外挂歌词（这是本需求的目标）。
  - 原来按 8 种大小写枚举，只要存在任一项就算有外挂，即使同时有 `song.lrc` 和 `SONG.lrc`、却没有精确的 `Song.lrc`。现在按扫描规则判为歧义、没有外挂，所以写回会写内嵌歌词；扫描同样不会采用这两个文件，两边一致。
  - 写回只看文件名，不检查是不是普通文件、能不能解码，也不套用扫描过滤。扫描在读取失败时会静默回落到内嵌歌词，所以“名字匹配但内容不可用”的 .lrc 仍会挡住写入，比扫描保守。

### S-TagLib1 编译缓存
- 选内存缓存（实际做法是不配置 CompilationCache：运行时是进程内单例，编译结果本来就常驻）。
- 理由：wasm 只有 393 KB，本机实测编译约 160 ms；磁盘缓存几乎没有收益，却要从组合根把数据目录传进 third_party，还要维护一个可执行机器码目录。旧的 `$TMPDIR/go-taglib-wasm-<uid>` 不再使用，也不迁移。

### S-TagLib2 超时、内存与挂载
- 内存：`WithMemoryLimitPages(4096)`，即 256 MiB。估算：一张 16 MiB 的内嵌封面在读文件、解析帧、拷出结果时约有 4 到 6 份副本，再加 TagLib 自身数 MiB。wasm 本身没有声明 max（实测 min=2）。
- 超时：`WithCloseOnContextDone(true)`；读取模块每次调用 1 分钟，写入模块每次调用 10 分钟；`_initialize` 实例化也用同样的超时。写入的估算依据：填充不足时要重写整个文件，NAS 机械盘上几 GiB 的 WAV 或 DSF 需要几分钟。超时后 wazero 关闭实例并返回 ExitError；后面 defer 里的 mod.close() 再关一次会返回 nil，不会 panic。
- 挂载：新增 singleFileFS，只放行挂载目录里的目标文件名和“.”，支持 OpenFile、Stat、Lstat，其他操作一律 ENOSYS（借 UnimplementedFS）。读取用 `sysfs.ReadFS{DirFS}`（只读）；写入用 DirFS，但只能打开目标文件。原来会把整个 `/proc/self/fd` 读写挂进实例。
- 公开 API（ReadTags、WriteTags 等）签名不变。调用方的 context 没有接进来；接入需要改全部调用方，不在本次范围。

### L12
- root_operations 在循环后检查 rows.Err，失败回 503 database_error，和 Scan 失败时一致。同包另一处（folders.go）原来就有检查。

### 文档与死代码
- 硬链接：代码不改。规范第 5 节改为“原文件仍为普通文件时重做写回（这里不要求单链接……）”；install-nas.md 补上例外说明。ADR 0016 第 7 条只写了“有硬链接的文件跳过”，属于决策记录，没有改（PRD 只列了这两处）。
- 死代码：parser/tags.go 的 addObservationCredits 和 library/content_fingerprint.go 都已删除，删前 grep 全仓确认没有调用方（包括测试）。规范 library-scan-grouping.md 的过时说法也一并改了。

## 3. 验证（都在 backend/ 下，本轮实际运行）

- `mise exec -- gofmt -l <改动的 .go 文件>`：输出为空（唯一的报错是已删除文件不存在）。
- `mise exec -- go build ./...`：通过。
- `mise exec -- go vet ./internal/library/ ./internal/library/parser/ ./internal/library/httpapi/ ./internal/tagwriteback/ ./third_party/taglib/`：通过。
- `mise exec -- go test ./internal/library/ ./internal/library/parser/ ./internal/library/httpapi/ ./internal/tagwriteback/ ./third_party/taglib/ -count=1`：全部 ok。matchesWrittenTags 改动后，又单独重跑了 go build、vet 和 `go test ./internal/library/`：ok。
- `mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`：ok（tagwriteback → library/parser 不违反依赖方向）。
- `-race`：跳过。本机没有 gcc，CGO 不可用（`cgo: C compiler "gcc" not found`）；安装属于系统依赖改动，没有做。R2 的竞争验收要交给测试代理或 CI（有 gcc 的环境）跑 -race，或者用最小复现确认。
- 集成用例（TestPostgreSQLTagWriteback* 等）：没有跑，按约定交给测试代理。

## 4. 交给测试代理的事项与遗留问题

- 编译修复：third_party/taglib/taglib_internal_test.go 的 TestNewRuntimeUnwritableCacheDir 只把 `newRuntime(filepath.Join(file, "cache"))` 改成了 `newRuntime()`。它测的“缓存目录不可写时回落内存”已经没有意义，建议测试代理删除，或改成断言不再落盘、内存上限与超时生效。
- 可能因有意行为变化需要改的既有用例（单元测试全部通过；以下是集成用例或可能的断言点，需测试代理确认）：
  - 写回同名歌词：断言“`song.lrc` + `SONG.lrc`（没有精确名）时保留原歌词、kept=sidecar_lyrics”的用例会失败，新行为是会写内嵌歌词。用 `grep -rn "sidecar_lyrics\|\.LRC\|\.Lrc" backend/internal/tagwriteback` 查找。
  - 目录封面：断言错误文字“is not a safe bounded regular file”的用例（grep 没有找到，单元测试也已通过）。
  - 抓轨日志：Lstat 与打开之间被换成符号链接或 FIFO 时，现在记 rip_log_unreadable；原来是跟随符号链接，或者对 FIFO 静默返回 false/卡住。
- 建议补的用例：流派上万条注释（R12a，含 64 上限和 selectTag 替换后清空集合）；署名大量重复（线性）；侧车歌词、目录封面、抓轨日志、附件是 FIFO 或符号链接；音频或 CUE 在 Stat 之后被换成 FIFO（非阻塞，不卡住）；`Song.flac` 加 `song.lrc` 以及 NFC/NFD 文件名在写回与扫描两侧判断一致；TagLib 超时（可以临时把 readTimeout 改小，或改成包级变量后注入）和单文件挂载（实例不能打开同目录的其他文件）；root_operations 的 rows.Err。
- 范围外、未动的发现：
  - library/upload/filesystem.go 的 fileAt 和 OpenRegularAt 重复（权限 0644、错误值不同）。可以另行统一。
  - TagLib 公开 API 不接收 context，调用方取消时无法中止，只能等超时。
  - ADR 0016 第 7 条的硬链接说法没有写恢复例外。
