# 收件箱索引缓存与逐项复核：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`，需已合入 `12-28-scale-governance-claims`。分支 `qlqqs/scale-200k-inbox-index`。无迁移。
- 先读 `inbox/`、`catalog/governance/inbox.go`、`artist_candidate_*.go`、`curation` 里收件箱用的 SQL 片段，以及 governance-claims 的共享缓存与待认领集合。

## 次序（实现代理）

1. 把 `indexCTE` 的各段改写成可按 ID 或键过滤的形式；整库构建结果与改前逐行相同（临时比对，结果写进报告）。
2. 艺人候选按键读详情，替换按位置读。
3. 索引缓存与内存里的分页、过滤、计数；删除 `shortcache` 计数缓存。
4. 页上的项按键复核。
5. 超过上限时退回现查。
6. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/inbox/ ./internal/catalog/... ./internal/curation/ && mise exec -- go vet -tags integration ./internal/inbox/ ./internal/catalog/... ./internal/curation/ ./internal/app/
mise exec -- go test ./internal/inbox/ ./internal/catalog/governance/ -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑收件箱、管家收件箱工具、艺人候选、认领相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 缓存与复核在 `Reader.List` 内部；改回现算路径即恢复。
