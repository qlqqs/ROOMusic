# 实施

通用约定见父任务的 `agent-guide.md`。

依赖：无，与“调度”并行。`curation/artist_link.go` 分函数改，见父任务 `implement.md` 的重叠表；`curation-identification-contracts.md` 第 93 行由主代理合并时改。

## 顺序

1. 实现代理：design 第 1 节 → 第 2 节 → 第 3 节合同。
2. 测试代理（另一个）：对照 prd 验收补用例，修因有意变化而失败的旧用例。

## 现成的复现

在主仓库 `temp/curation-review-20261228/` 下，路径由派活说明给出。

| 要求 | 复现 |
| --- | --- |
| R27 | `WriteRemovedTrackBlocksUndo`（直接删行模拟；正式用例改为走一次真实的替代扫描） |
| R33 | 没有，按验收新写 |

相关的现有用例：`TestPostgreSQLArtistLinkChangeAndUndoMedia`、`TestPostgreSQLArtistLinkRevertConflictWithUnrelatedMedia`、`TestPostgreSQLArtistLinkOldReleaseRevert`、`TestPostgreSQLCurationExternalLinkArtistRevertSuppresses`。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/curation ./internal/app
mise exec -- go test ./internal/curation -count=1
python3 ../scripts/check-specs.py
ROOMUSIC_TEST_RUN='<用例名>' ../scripts/test-integration.sh
```

## 回退

无迁移，不改已有数据。回退后旧代码能读新写的操作记录；被撤下的 Wikidata 对应在旧代码里撤销时不会恢复，需要重新填写。
