# 实施

通用约定见父任务的 `agent-guide.md`。

## 顺序

1. 实现代理：先做第 1、2 节（来源层），再做第 3–7 节，最后升规则版本并更新合同。
2. 测试代理（另一个）：对照 prd 验收补用例，修因有意变化而失败的旧用例。

## 现成的复现

在主仓库 `temp/curation-review-20261228/` 下，路径由派活说明给出。改成断言正确行为后放进正式测试目录，不保留 `zz_review_` 前缀。

| 要求 | 复现 | 去处 |
| --- | --- | --- |
| R1 | `MergedTagRedirect`、`MergedAfterMatchThenUpgrade`、`MergedReleaseBackfill`、`MergedGroup`、`MergedReleaseFileChange` | `internal/app` 集成用例 |
| R1 | `work-id/` 的 `TestReviewOldTrackTagsAfterMerge` | `internal/curation/program` 单元用例 |
| R3 | `EmptyVideoMedium` | `internal/sources/musicbrainz` 单元用例加一条集成用例 |
| R11 | `OneUndecodableTrack` | 集成用例 |
| R15 | `SelectedLinkAfterFileChange` | 集成用例 |
| R14、R16、R17、R28–R30 | `work-id/` 单元用例 | 单元用例 |
| R31 | `work-model/` 的 `TestReviewSymbolArtistNames` | `internal/curation` 单元用例 |

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/sources/... ./internal/curation ./internal/curation/program ./internal/catalog/... ./internal/playback ./internal/app
mise exec -- go test ./internal/sources/... ./internal/curation ./internal/curation/program ./internal/catalog ./internal/catalog/metadata ./internal/catalog/textnorm ./internal/playback -count=1
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
python3 ../scripts/check-specs.py
ROOMUSIC_TEST_RUN='<用例名>' ../scripts/test-integration.sh
```

`match_rule_version` 写进样本的地方（诊断、整理进度等）由测试代理按失败的样本用例逐个重录。

## 回退

无迁移。回退代码后，已按新规则写入的结论仍有效；规则版本回到 121 不会触发重查。
