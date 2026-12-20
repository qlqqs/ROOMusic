# 执行计划

先读 ../12-20-scan-fixes/agent-guide.md 和 implement.jsonl 列出的规范。

## 顺序

1. R5。
2. R13a。
3. R13b。
4. 新迁移与样本同步。
5. L5、L6。
6. L8、L9。
7. L10。

## 测试代理重点

- R5：
  - 用内置库的启动方式起一个测试实例，或直接核对生成的命令行参数；
  - 构造约 1 万个发行，用一个事务逐个取 advisory 锁，确认不报 53200；
  - 若太重，只做参数单测加一次较小规模的验证，在报告里说明。
- R13a、L8、L9 和歌曲页排序：集成用例里用 EXPLAIN 断言不出现对大表的 Seq Scan，或断言用到了指定索引。
- R13b：
  - 开始后请求立即返回；
  - 后台分批入队完成；
  - 中途停止生效；
  - 期间其他目录写入不被阻塞。
- 迁移：
  - `^TestPostgreSQLMigrationRollbackRoundTrip$`
  - `^TestPostgreSQL(DiagnosticsAPISamples|SystemAPIResponseSamples|InboxAPISamples)$`
  - 用 `grep -rn 'migrations.Files.ReadFile' backend/internal --include=*_test.go` 找出重放旧迁移的用例，一起跑。
- L10：上传相关集成用例按 `^TestPostgreSQL.*Upload` 收窄后跑，并加一个并发分块的用例。
- 既有用例：`grep -rln 'artist_web_queue\|ListOperations\|records.go\|track_analysis\|albumList2\|chunks' backend/internal --include=*_test.go`。
