# scan-fix-library-scan 测试报告（测试代理）

## 1. 改动文件

| 文件 | 说明 |
|---|---|
| backend/third_party/taglib/taglib.go | **实现修正**：内存上限由 4096 页（256 MiB）调为 8192 页（512 MiB），注释写明实测依据（见第 2 节） |
| backend/third_party/taglib/SOURCE.md | 同步上限数值与依据 |
| backend/third_party/taglib/taglib_internal_test.go | 删除失去意义的 TestNewRuntimeUnwritableCacheDir，改写为 TestNewRuntimeKeepsCompiledCodeInMemory；新增单文件挂载、调用超时、内存上限、大封面读写用例 |
| backend/internal/library/scan_pipeline_writeback_test.go（新） | R2：worker 只读按值复制的写回基线 |
| backend/internal/library/safe_open_test.go（新） | L4：歌词、目录封面、抓轨日志、附件、音频、CUE 遇到符号链接或 FIFO 时不跟随、不阻塞 |
| backend/internal/library/parser/multi_value_growth_test.go（新） | R12a：两万条 GENRE 的线性累积与 64 条上限；替换时清空已见键；署名线性去重，规整后重建已见集合 |
| backend/internal/library/httpapi/root_operations_test.go（新） | L12：读行中途断连时返回 503 |
| backend/internal/tagwriteback/filesystem_test.go | L8a：写回判断同名歌词的规则表与扫描一致 |

## 2. 各验收项的用例与取舍

“改动前失败”都做过变异核对：把对应实现临时改回旧写法后运行用例，确认失败，再还原（还原后与实现代理的 diff 统计一致）。

| 验收项 | 用例 | 改动前的表现 |
|---|---|---|
| R2 worker 不访问共享基线 map | TestScanWorkerReadsWritebackBaselineCopy | 失败：worker 读了 map，把刚写回的文件判为外部新写入 |
| R12a 流派线性且有上限 | TestFLACManyGenreCommentsAreLinearAndCapped（2 万条注释，新写法 0.04 s） | 失败：耗时 2 分 34 秒，超过 5 秒上界 |
| R12a 同类：署名 | TestObservationCreditsDeduplicateLinearly（20 万次追加，新写法 0.08 s） | 失败：耗时 62 秒，超过 3 秒上界 |
| R12a 正确性 | TestGenreHigherPriorityKeyResetsSeenKeys、TestObservationCreditsAfterCanonicalization | 回归保护 |
| L4 符号链接与 FIFO | TestParseAudioRejectsSwappedFIFOAndFollowsSymlink、TestParseCueSheetRejectsSwappedFIFO、TestRipLogSignatureRejectsSwappedFIFOAndSymlink、TestAttachmentReadRejectsSwappedFIFOAndSymlink | 4 个都失败：旧写法 os.Open 在 FIFO 上阻塞，5 秒后报超时 |
| L4 | TestSidecarLyricsIgnoresSymlinkAndFIFO、TestFolderArtworkReaderRejectsFIFOAndSymlink、TestReadRegularFileRejectsSymlinkFIFOAndOversize | 见下方说明 |
| L8a 写回与扫描同名规则一致 | TestWritebackSidecarLyricsFollowsScanRule（10 种情形，与 library 的 sidecar_lyrics_test 同表） | “主名大小写”（`Song.flac`+`song.lrc`）、“NFC 对 NFD”、“NFD 对 NFC”3 个子用例失败：旧写回判为没有外挂，会写内嵌歌词 |
| TagLib 缓存不在共享临时目录 | TestNewRuntimeKeepsCompiledCodeInMemory（设 TMPDIR，运行时创建后目录仍为空） | 旧实现会在 TMPDIR 下建 go-taglib-wasm-<uid> |
| TagLib 超时 | TestModuleCallTimeoutClosesInstance | 失败（去掉 WithCloseOnContextDone 后调用成功返回） |
| TagLib 内存上限 | TestModuleMemoryLimit（申请上限大小的内存直接失败） | 失败（去掉上限后申请成功） |
| TagLib 单文件挂载 | TestModuleMountsOnlyTargetFile（按路径只读、按路径读写、/proc/self/fd 三个子用例） | 3 个子用例都失败：能读到同目录其他文件、能写入其他文件、能读其他句柄 |
| TagLib 大封面 | TestLargeEmbeddedCovers（MP3 64 MiB APIC；FLAC 约 16 MiB PICTURE） | 实现代理的 256 MiB 上限下 MP3 写标签失败 |
| L12 rows.Err | TestRootOperationsReportsInterruptedRows（假驱动读一行后断连） | 失败：返回 200 和不完整列表 |
| 文档与死代码 | 未写用例 | 只改了文档；删除的代码由编译保证没有调用方 |

### 取舍说明

- **R2 选结构断言，没做压力用例。** 做法是在 prepare 之后、worker 运行之前删掉共享 map 里的基线：
  - worker 若读 map，结果就会变；
  - 结果确定，不依赖调度，所以不会偶发失败；
  - 压力用例靠运行时的 concurrent map 检测，改动前也只是概率性崩溃。-race 留给 CI 的 race 作业。
- **L4：哪些情形能确定复现，哪些不能。**
  - “检查之后被换掉”的情形，对音频、CUE、抓轨日志、附件能确定复现：调用方先做 Lstat 或 Stat，读取函数单独接收路径，直接把 FIFO 或符号链接交给读取函数，就等于检查之后被换掉了。
  - 侧车歌词和目录封面的旧代码在同一个函数里先 Lstat 再打开，中间没有可以插入的位置，只能写静态用例（静态的 FIFO 和符号链接，旧代码本来也会拒绝）。另外对新的安全读取函数 readRegularFile 和 readFolderArtwork 直接测了 FIFO、符号链接和超限。这两处的 TOCTOU 本身没有确定的复现用例。
- **TagLib 的读取调用方。**
  - 写回：tagwriteback 的 prepare、preview、filesystem。
  - 扫描：library/writeback.go 的 matchesWrittenTags。它只在核对外部改动过的写回文件时调用，用的是 ReadTags、ReadProperties、ReadImageOptions。
  - 所以内存上限也影响扫描侧的写回识别。
- **TagLib 内存上限的实测数据。** 用 MP3 加 APIC 做合成文件，分别在不同上限下测试：

  | 上限 | 写标签 | 读封面、读标签、读属性 |
  |---|---|---|
  | 256 MiB | 40 MiB 成功，44 MiB 起失败（wasm unreachable） | 80 MiB 仍正常，120 MiB 读封面失败 |
  | 512 MiB | 84 MiB 成功，88 MiB 起失败 | 100 MiB 正常 |
  | 1 GiB | 160 MiB 成功，180 MiB 失败 | — |

  - 写标签时 TagLib 约复制整个标签 6 份。
  - 256 MiB 正好卡在 40 MiB 参考值上，没有余量，所以调为 512 MiB，能容纳参考值两倍的封面。
  - 没有选 1 GiB：NAS 内存常见 2 到 4 GB，单个实例峰值 1 GiB 风险偏高。
  - FLAC 单个 PICTURE 块上限 16 MiB，在 512 MiB 下读写都正常。
  - wazero 按需增长内存，上限只限制增长，普通文件不会多占内存。
- **TagLib 超时用例** 用已经过期的截止时间：wazero 在进入函数前就关闭实例，结果确定。调用中途才超时的情形没有确定的复现方法，没有测。

## 3. 验证（本轮实际运行，都在 backend/ 下，用 `mise exec --`）

- `go test ./third_party/taglib -count=1 -v`：整包通过（改了 taglib.go 的上限，所以跑了整包；TestMemNew、TestMemSameFile 是上游标注为 heavy 的跳过项）。
- 新增单元用例按名字运行，全部通过：
  - `go test ./internal/library -run '^TestScanWorkerReadsWritebackBaselineCopy$'`
  - `go test ./internal/library -run 'TestReadRegularFile|TestSidecarLyricsIgnoresSymlinkAndFIFO|TestFolderArtworkReaderRejects|TestRipLogSignatureRejects|TestAttachmentReadRejects|TestParseAudioRejects|TestParseCueSheetRejects'`
  - `go test ./internal/library/parser -run 'TestFLACManyGenreCommentsAreLinearAndCapped|TestGenreHigherPriorityKeyResetsSeenKeys|TestObservationCredits'`
  - `go test ./internal/library/httpapi -run '^TestRootOperationsReportsInterruptedRows$'`
  - `go test ./internal/tagwriteback -run '^TestWritebackSidecar'`（含既有的 TestWritebackSidecarAndExplicitEmpty）
- 变异核对：结果见第 2 节表格，每次运行后都已还原。
- `gofmt -l`：两个新文件有对齐问题，已用 gofmt -w 修正，复查输出为空。
- `go vet ./third_party/taglib ./internal/library ./internal/library/parser ./internal/library/httpapi ./internal/tagwriteback`：通过。
- 定向集成用例 `./scripts/test-integration.sh`（经 `sg docker`）：35 个全部通过，app、library、tagwriteback 三个包 ok。日志在 temp/reports/library-scan-integration.log，Compose 项目 roomusic-compose-test-24499-7598 已自动清理。
  - 第一次运行时全局集成锁被别的会话占用，等锁释放后自动重试，第二次跑通。
  - 测试集：

    ```
    ^(TestPostgreSQLTagWriteback.*|TestPostgreSQLExternalLyricsEncodingAndFallback|TestPostgreSQLExternalLyricsIncrementalAndCredits|TestPostgreSQLScanPersistsExplicitRipLogCDSemantics|TestPostgreSQLScanRootRejectsNonRegularAudioSource|TestPostgreSQLScanAttachmentSharingAndCueScope|TestPostgreSQLScanAttachmentChangesAndRetry|TestPostgreSQLArtworkIntegrationUnreadableCoverKeepsExistingBinding|TestPostgreSQLExactFolderArtworkOutranksEmbeddedArtwork|TestPostgreSQLScanLifecycleHeldUnsafeCueKeepsVirtualTracks)$
    ```

  - 前缀匹配到 26 个写回用例，加上按改动点挑选的 9 个扫描用例（外置歌词、抓轨日志、非普通音频、附件、目录封面、CUE）。
- 沿用实现代理的结果、本轮没有重跑的：
  - library、parser、httpapi、tagwriteback 的整包单测；
  - go build；
  - 依赖门禁 TestPackageDependencyDirections。
  - 本轮这几个包里只加了测试文件，非测试代码只改了 taglib 的一个常量。
- 跳过：-race。本机没有 gcc，按要求不安装，交给 CI 的 race 作业。

## 4. 遗留与范围外发现

- **写回同名歌词：没有既有用例受影响。**
  - grep `sidecar_lyrics`、`.lrc`、`hasLyricsFile`，只命中 TestWritebackSidecarAndExplicitEmpty（精确名 `song.lrc`），仍然通过；集成用例也全部通过。
  - 实现报告第 2、4 节说“`song.lrc`+`SONG.lrc`、没有精确名时，原来保留原歌词，现在改写内嵌歌词”，这个说法不对。旧实现只枚举扩展名的大小写、主名照抄音频的主名，这种情况原来也判为没有外挂，行为没有变。
  - 真正的变化只有一类：主名大小写或 NFC/NFD 写法不同的歌词，现在会被认作外挂。规范文字没有引用那个错误说法，不用改。
- **TagLib 的 malloc 失败会 panic（上游原有写法）。** `module.malloc` 遇到错误或空指针时直接 panic，会让进程退出。加了内存上限以后，单个参数超过约 500 MiB（例如传入超大的图片）就会走到这里；实际的封面来源远小于这个数，所以没有改，留作记录。
- **TagLib 实例化超时与调用中途超时没有确定的用例**（见第 2 节）。
- **侧车歌词和目录封面的“检查之后被换掉”只有静态用例和安全读取函数的用例**（见第 2 节）。
- **实现报告已列的范围外项仍然存在，没有动：**
  - upload/filesystem.go 的 fileAt 与 OpenRegularAt 重复；
  - TagLib 公开 API 不接收 context；
  - ADR 0016 第 7 条没有写恢复时的例外。
- 没有提交 Git。临时备份与探测文件都已删除，temp/ 下只保留 reports。
