# search3 带词搜索分层取页：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k` 当时的最新提交。分支 `qlqqs/scale-200k-search3-tiers`。无迁移。
- 先读 `browse_search.go` 的 `browseSearchIDs`，以及 `search_sql.go`（`searchPlan`、`newSearchPlan`、`prepareSearchPlan`）、`search_tiers_sql.go`、`search_probe_sql.go`、`search_ranked_sql.go`、`search_aliases.go`。

## 次序（实现代理）

1. 核对 `track_effective` 与 `tracks` 的对应关系（design“等价性”最后一条），结论写进报告。
2. R1：`searchPlan` 加开关；按 design 改专辑与歌曲的稀疏路、密集路。开关关闭时不拼接任何新片段。
3. R2：`browseSearchIDs` 规范化模式改用 `normalizedPageCTE`，legacy 模式保留旧 SQL。
4. 自查：在改前提交上导出网页搜索、计数、三个列表在各 kind × `attention` × 别名开关下生成的 SQL，与改后开关关闭时逐字比较（一次性脚本或临时测试，放 `temp/`，不进仓库）。
5. 规范：`subsonic-endpoints-contracts.md` 的 `search3` 一行，`search-contracts.md` 分层取页一节加开关说明。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... && mise exec -- go vet -tags integration ./internal/catalog/... ./internal/app/
mise exec -- go test ./internal/catalog/ -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 只跑现有 `search3`、网页搜索分层取页与 Subsonic 浏览相关的定向集成用例，用例名用 `grep` 找全并写进报告。

## 测试代理要补的用例

见 prd 验收一节。参照 SQL 从改前提交复制进测试；“开关关闭时 SQL 逐字相同”的测试数据在改前提交上生成。

## 回滚点

- 见 design“回滚”。
