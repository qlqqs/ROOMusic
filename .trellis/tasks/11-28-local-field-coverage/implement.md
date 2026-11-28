# 执行计划

两条工作流并行，各自独立工作树，基于 main：

| 工作流 | 分支 | 实现 | 测试 |
|---|---|---|---|
| S 扫描器 | `task/scan-coverage` | astra | sol |
| M 模型修正 | `task/model-fields` | astra | sol |

前端改动（M 的字段标签）由主代理做。迁移号预先分配：冲突收尾 0126、S 0127、M 0128、艺人别名 0129。S 与 M 都会重定义 `catalog_layer_values`：S 只改扫描分支，M 只改模型分支，各自以 0123 的定义为底；合并时由主代理把 M 的视图定义叠到 S 之上。`fieldlayers.Version` 两边都加 1，合并时取一次加 1 即可。

## S 顺序

1. 键表与归一（parser），接入 research A 全部新键，统一先后规则（research D）。
2. 观察结构新字段、`organizer` 决定、`release_scan_values` 迁移与写入、`catalog_layer_values` 扫描分支。
3. 介质标题来源、`CommonVersion`、`fieldlayers.Version`。
4. 规范：`.trellis/spec/backend/library-scan-tags.md`、`library-scan-grouping.md`、`library-scan-incremental.md`、`catalog-summary-contracts.md`。

## M 顺序

1. 提示词、核对规则、`fillSeeds`。
2. 写入映射、迁移（CHECK、视图模型分支、关注函数字段清单）、修正列表与撤销。
3. 前端字段清单与文案。
4. 规范：`.trellis/spec/backend/curation-contracts.md`（模型修正章节）。

## 测试要点（sol）

- S：每个新键一份合成文件（各格式）；LABEL 与同义键的优先级；目录号先者为准；日期三件套；M4A 总数 0；MEDIA 双义；ISRC 各键；WAV INFO；介质标题；`release_scan_values` 与取值表扫描行；迁移往返。
- M：四个新字段各一条通过、一条被拒；genre 多行合并；release_date 与 year 矛盾被拒；三个旧字段的生效判断与撤销主题；迁移往返；修正列表接口解码。

## 验证命令

```sh
cd backend
mise exec -- go build ./...
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
mise exec -- go test ./internal/library/parser ./internal/catalog/ingest ./internal/catalog/fieldresolve ./internal/curation/... -count=1
export ROOMUSIC_TEST_RUN='<新增集成用例正则>'
mise exec -- go test ./internal/catalog/... ./internal/curation/... ./internal/platform/postgres -run "$ROOMUSIC_TEST_RUN" -count=1 -timeout 20m
cd ../frontend && mise exec -- npx tsc --noEmit -p . && mise exec -- npx vitest run src/features/curation
```

## 上线

与冲突收尾任务及已提交的三项修复一起部署。部署前备份；升级后触发一次全库扫描（只重新解析标签），对比 55 张专辑上线前后显示值与关注项，逐项归因。
