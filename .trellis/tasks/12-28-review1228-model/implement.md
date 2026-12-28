# 实施

通用约定见父任务的 `agent-guide.md`。

## 顺序

1. 实现代理先做设计第 1–3 节（范围、带走、复核），这三节互相依赖，一次做完再编译。
2. 再做第 4–8 节，彼此独立。
3. 更新第 9 节的合同与 ADR。
4. 测试代理（另一个）对照 prd 验收补用例，修因有意变化而失败的旧用例。

## 现成的复现

在主仓库 `temp/curation-review-20261228/` 下，路径由派活说明给出。改成断言正确行为后放进正式测试目录，不保留 `zz_review_` 前缀。

| 要求 | 复现 | 去处 |
| --- | --- | --- |
| R7 | `CorrectedArtistReopensScopeForever`，`work-model/` 的 `TestReviewScopeKeyFlipsWithModelArtist`、`TestReviewFolderArtistAccepted` | `internal/app` 集成用例、`internal/curation` 单元用例 |
| R23 | `ArtistFolderChangeDropsCorrections` | 集成用例 |
| R19 | `WriteKeptMergePairEndsQueue` | 集成用例 |
| R21 | `DisabledMusicBrainzPausesModel` | 集成用例 |
| R22 | `UndoneArtistMatchPausesModel` | 集成用例 |
| R24 | `OverlappingGroupingPlans` | `internal/catalog/ingest` 集成用例 |
| R31 | `work-model/` 的 `TestReviewSymbolArtistNames` | 单元用例 |
| R34、R35、R36 | 没有现成复现，按 prd 验收新写 | 单元或集成用例 |

升级拆分的用例要直接写入旧编号的范围和值（按艺人合并的那种），再跑一轮程序整理，不能只测新库。

有意变化的旧用例至少有：`TestPostgreSQLCorrectionReverifyChangedDigest`、`curation_correction_write_integration_test.go` 里目录拆开后回到等待的断言、`local_scope_index_integration_test.go` 对 `readLocalScopeData` 的比较。`TestPostgreSQLLocalScopeConnectedEvidence` 检查的是归组连通，断言不变。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/curation/... ./internal/catalog/ingest ./internal/app
mise exec -- go test ./internal/curation ./internal/curation/model ./internal/curation/stewardtools ./internal/catalog/ingest -count=1
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
python3 ../scripts/check-specs.py
ROOMUSIC_TEST_RUN='<用例名>' ../scripts/test-integration.sh
```

## 回退

无迁移。回退代码后旧版本会把范围重新按艺人合并，没有对应编号的结果作废并重问模型；修正值和操作记录仍在，不需要改数据。
