# 实施

1. **后端**（子代理，分支 `qlqqs/review-dead-code`）：按 `design.md` 分块删除，每块编译通过再做下一块。旧用例的删改由它一并做，不新增功能用例。
2. **前端**（主代理，与缺陷批同一前端分支，在缺陷批之后）：先删组件与 hook，再删解码器、查询键、样式、文案。
3. 主代理审阅后端每个被删用例的理由，抽查现行行为没有丢覆盖。
4. 合进集成分支后重跑不动点脚本核对剩余清单。

## 验证命令

```bash
cd backend
mise exec -- go build ./... && mise exec -- go vet ./...
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
mise exec -- go test ./internal/curation/... ./internal/catalog/... ./internal/steward/... ./internal/zones/... ./internal/personal ./internal/similar -count=1
ROOMUSIC_TEST_RUN='<改写过的集成用例名>' ../scripts/test-integration.sh
cd ../frontend
npm run typecheck && npm run lint
npx vitest run src/features/curation src/features/governance src/features/library src/test/api-contract.test.ts
```

集成用例只跑改写过的，不跑整包。

## 回退

按块提交，单块出问题单独回退。没有迁移。
