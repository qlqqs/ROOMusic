# 实施

通用约定见父任务的 `agent-guide.md`。

依赖：等“识别”合入集成分支后开始（两边都改 `program/pass.go`、`program/name_verification.go`）。

## 顺序

1. 实现代理：`sources/queue.go` → 取项与等待（第 2、3 节）→ 计次与单项错误（第 4、5 节）→ 插件（第 5、6 节）→ 投影（第 7 节）→ 巡检与进度（第 8、9 节）→ 合同。
2. 测试代理（另一个）：对照 prd 验收补用例，修因有意变化而失败的旧用例。

## 现成的复现

在主仓库 `temp/curation-review-20261228/` 下。

| 要求 | 复现 |
| --- | --- |
| R2 | `OneAlbumAlwaysFails` |
| R4 | `PluginBadLyrics`、`PluginBadCover`、`RedoScanStageWithBadCover`、`WriteBadPluginDataStopsRound` |
| R8 | `WriteOutageStarvesArtists` |
| R9 | `OfflineSourceCost`、`OfflineSourceScale` |
| R20 | `ModelWritesRestartFullPass`、`FullProjectionCost` |
| R26 | `NamePatrolWithDeletedReleases` |

用假时钟时，程序时钟不能落后于数据库，否则待处理项永远不到期。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/sources ./internal/plugins/... ./internal/curation/... ./internal/app
mise exec -- go test ./internal/sources ./internal/plugins/... ./internal/curation/... -count=1
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
python3 ../scripts/check-specs.py
ROOMUSIC_TEST_RUN='<用例名>' ../scripts/test-integration.sh
```

## 回退

无迁移。`result.retry` 多出的 `failed_at` 旧代码忽略；等待中的封面、歌词、艺人行在旧代码里按通用到期处理。
