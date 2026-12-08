# 实施计划

## 分支与工作目录

- 任务分支 `perf/scan-round3`（基线 main 8ca8bb60）作为集成分支。
- 工作包 A：分支 `perf/scan-round3-a`；工作包 B：分支 `perf/scan-round3-b`。两个包各自用 Orca 建独立工作目录，并行实现。
- 子代理不提交 Git；主代理验收后在各自分支提交，再合入任务分支。

## 步骤

1. **A 实现**（Codex sol，high）：迁移 0167（UNLOGGED + 封面查重索引）、诊断样本 `migration_version`、解析缓存异步提交、目录签名发布语句修正、规范 I8 例外与流水线规范。
2. **B 实现**（Codex astra，high）：`persistCandidate` 按候选集合写入，子表差异写入，规范补充。
3. **A 测试**（Codex sol，另一个代理）：同步提交范围测试、UNLOGGED 断言、迁移往返、目录签名发布结果不变。
4. **B 测试**（Codex sol，另一个代理）：互换文件名、腾位、CUE、多碟、署名拆分、ordinal、差异写入的 `xmin` 断言。
5. **主代理验收**：审阅改动范围；两包合入任务分支；`go build ./...`；依赖门禁；改动包整包单测；受影响的定向集成测试；前端契约测试。
6. **独立结构审查**：确认旧的逐曲目写入路径删干净，同一条规则只在一处实现。
7. **小库正确性**：2000 首合成库，main 与任务分支跑 S1/S2/S3，摘要一致。
8. **10 万首测量**：S1、S2、S3、S4 加保存阶段 pprof，写出报告，与上一轮对比。
9. **收尾**：规范、记忆（发版待写）、通知其他会话后合入 main。推送与发版等用户决定。

## 验证命令（范围上限，按改动收窄）

```bash
cd backend
mise exec -- go build ./...
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
mise exec -- go test ./internal/catalog/ingest/... ./internal/library/... -count=1           # 单测
sg docker -c "ROOMUSIC_TEST_RUN='<定向用例正则>' ./scripts/test-integration.sh"            # 集成，按用例名收窄
cd ../frontend && npx vitest run src/test/api-contract.test.ts                               # 诊断样本变了
```

## 回退点

- A 和 B 互相独立，可以分别回退。
- 迁移 0167 有 down。
