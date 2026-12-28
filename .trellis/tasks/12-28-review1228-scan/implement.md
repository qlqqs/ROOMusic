# 实施

通用约定见父任务的 `agent-guide.md`。

## 顺序

1. 实现代理：数字与署名（第 1、2 节）→ 暂存失败（第 3 节）→ 确认（第 4 节）→ 重做（第 5 节）→ 合同。
2. 测试代理（另一个）：对照 prd 验收补用例，修因有意变化而失败的旧用例。

`library-scan-pipeline.md` 离 32 KiB 上限只剩约 700 字节，改写原句，不要追加段落。

## 现成的复现

在主仓库 `temp/curation-review-20261228/` 下。

| 要求 | 复现 |
| --- | --- |
| R5 | `HugeTrackTotal` |
| R6、R12 | `HostileTags`、`BadTextTags`、`library/parser/zz_review_*` |
| R10、R13 | `RedoWithUnreadableFile`、`RedoCorrectionsWithUnreadableFile`、`RedoSettledWithUnreadableFile`、`RedoSettledWithHugeTrackNumber`、`AfterFailedRedo` |

重做用例的时钟：程序时钟不能落后于数据库，也不要把首轮整理时钟设在扫描终态之后（合同第 7 节）。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/library/... ./internal/catalog/... ./internal/curation ./internal/app
mise exec -- go test ./internal/library/... ./internal/catalog/metadata ./internal/catalog/ingest ./internal/curation -count=1
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
python3 ../scripts/check-specs.py
ROOMUSIC_TEST_RUN='<用例名>' ../scripts/test-integration.sh
```

会受影响的旧用例：`TestPostgreSQLScan*Confirmation*`、`TestPostgreSQLRedoRun`、`TestPostgreSQLFreshRedo*`、`organizer_artist_evidence_test.go`、`artist_evidence_test.go`。只跑名字对得上的，不跑整包集成。

## 回退

无迁移。旧代码把 `scan_partial` 当作普通错误文字，不受影响。
