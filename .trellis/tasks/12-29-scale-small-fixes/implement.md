# 执行计划

工作目录与分支：`scale-small-fixes`（`qlqqs/scale-200k-small-fixes`，从集成分支 e57bf0a1 开）。四项互不依赖，次序随意。

1. R1：先按 prd 核实没有查询使用这条索引（`grep` 生产代码与 EXPLAIN 用例里的 `artwork_scope`、`scan_observations` 查询）；新增 `0201_*.sql` 与 `.down.sql`；同步六个迁移号样本；改规范里提到 0168 索引的地方。
2. R2：在 `platform/httpserver` 导出按 q 值判断的函数，`zones/httpapi/stream.go` 改用它并删掉本地那份；核对依赖方向门禁。
3. R3：`personal/favorite_collection.go` 的占位填 `AlbumTitle`；查 Subsonic 收藏相关样本是否含不可用专辑，含就重录。
4. R4：`platform/diagnostics/logs.go` 加警告环与读取选择；核对三处按级别读取的调用不用改。
5. 规范：按 prd 验收里列的几处更新。

验证（实现代理）：`gofmt -l`、`go build ./...`、改动包的 `go vet`（带与不带 integration 标签）与单测、门禁、`check-specs.py`；集成只跑迁移回退、暂存写入、Subsonic 收藏相关的现有定向用例；动了样本就跑前端契约测试。

回退点：每项各自独立，任一项核实不成立（例如 R1 发现仍有查询用到索引）就去掉该项，其他照做。
