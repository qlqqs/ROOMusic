# 执行计划

工作树 `task/artist-aliases`，基于 main。后端实现交给 astra，测试交给 sol，前端与管家提示词由主代理完成。

## 后端顺序（astra）

1. 迁移：建表、补齐孤立的手动主名、down。
2. 读取：`/names` 并入手动别名；搜索名字刷新加入手动别名。
3. 操作：增删别名的请求、执行、描述、撤销；改名为新名字时同时补别名；路由与 `app.go` 注册。
4. 显示：`artist_refs.go` 改用主名并去重，曲目原文替换；核对编辑框的预填来源。
5. 管家工具清单增加两项。
6. 规范：`.trellis/spec/backend/artist-contracts.md`（第 24、79、85、150 行附近）、`catalog-summary-contracts.md`、`subsonic-contracts.md`。

## 测试要点（sol）

- 增删别名与撤销；重复名拒绝；删除正在使用的别名被拒。
- 合并与撤销合并后别名的归属。
- 改名为新名字时补别名，撤销后一并删除。
- 搜索能按手动别名命中；重新扫描不改变署名归属。
- 显示：发行文字去重；曲目原文替换保留 feat.；找不到写法时退回连接；路径推断的署名照旧；Subsonic 的歌曲、专辑字段。
- 迁移往返，包括补齐孤立的手动主名。
- 接口样本重录。

## 验证命令

```sh
cd backend
mise exec -- go build ./...
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
mise exec -- go test ./internal/catalog ./internal/catalog/governance ./internal/steward/apitools -count=1
export ROOMUSIC_TEST_RUN='<新增集成用例正则>'
mise exec -- go test ./internal/catalog/... ./internal/subsonic/... ./internal/platform/postgres -run "$ROOMUSIC_TEST_RUN" -count=1 -timeout 20m
cd ../frontend && mise exec -- npx tsc --noEmit -p . && mise exec -- npx vitest run src/features/artists src/features/governance src/features/catalog
```

## 上线

与冲突收尾、字段覆盖两个任务及已提交的三项修复一起部署。上线后在生产上走一遍验收：给 ryo (supercell) 加别名 ryo，设为默认，再改回自动。
