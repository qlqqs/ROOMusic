# 实施

前两批合进集成分支后开始。

1. **后端**（子代理，分支 `qlqqs/review-gates-backend`）：取值导出、表归属测试、`staticcheck` 清零与配置、CI。
2. **前端**（主代理，分支 `qlqqs/review-gates-frontend`）：`oneOf` 登记与核对测试、只显示字段放宽、边界规则与 8 处修正。先列出 165 组的归类，缺后端来源的交给第 1 步补。
3. 四个反例逐个验证会失败，还原。
4. 合进集成分支。

## 验证命令

```bash
cd backend
mise exec -- go test ./internal/app -run '^(TestAPIEnums|TestTableOwnership|TestPackageDependencyDirections)$' -count=1
mise exec -- go run honnef.co/go/tools/cmd/staticcheck@<版本> ./...
mise exec -- go run golang.org/x/vuln/cmd/govulncheck@<版本> ./...
cd ../frontend
npx vitest run src/test/api-enums.test.ts src/test/api-contract.test.ts
npm run typecheck && npm run lint
```

## 回退

每条检查单独提交，误报时可单独回退。
