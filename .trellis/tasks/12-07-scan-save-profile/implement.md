# 实施计划：扫描保存批量事务、增量目录跳过与剖析测量

## 工作目录与分工

- 两个独立工作目录，基线本地 `main`：
  - `perf/scan-batch-save`：B + K2 + K3（实现 `gpt-6.2-astra` high）。
  - `perf/scan-dir-skip`：A（实现 `gpt-6.2-astra` high）。
  - 两者都要动 `library/scanner.go`（B 改保存循环，A 改遍历与目标集合）：各自新逻辑放新文件，`scanner.go` 只改调用点（见 design.md“代码落点”）；最后由主代理在 `perf/scan-batch-save` 上合并 A 并解决冲突。
- 测试由另外的代理写（`gpt-6.2-sol` high）：T-B、T-A，不改实现代码。
- 主代理：测量工具（剖析镜像补丁、采集脚本、目录摘要对比脚本）、审阅、合并、10 万首测量、规范更新、提交。
- 派活说明开头：`Active task: .trellis/tasks/12-07-scan-save-profile`，并写“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”；写明允许修改的目录与验证命令；不得提交 Git。

## 步骤

1. 建两个工作目录与编排 Run。
2. 并行：
   - 实现 B（允许：`backend/internal/library/`、`backend/internal/catalog/ingest/`、`backend/internal/catalog/artwork/`、`backend/internal/catalog/internal/projections/` 非测试文件）。
   - 实现 A（允许：`backend/internal/library/`、`backend/internal/catalog/ingest/`、`backend/internal/curation/` 写归组处、`backend/migrations/` 新迁移，非测试文件；按记忆同步诊断样本版本号）。
   - 主代理做测量工具。
3. 审阅后派测试：
   - T-B：批内单候选失败只回滚该候选；批末反馈变更与逐候选一致（含同批两候选触及同一发行）；封面同批刷新后 `artwork` 字段层与关注项正确、扫描路径不再调用 `RefreshRelease`；批大小 1 与 50 最终目录内容一致；`synchronous_commit` 只在批事务内为 off。
   - T-A：无变化增量不暂存任何行且曲目不被标缺失；单目录改标签只处理该目录；跨目录移动保留曲目身份；删除目录标缺失；多碟子目录只改一张碟时整张专辑重整；模型归组写入使签名失效；静默期内文件所在目录不记录签名；版本摘要变化走整根；已变占比超阈值走整根。
4. 合并 A 到 B 分支，跑依赖门禁与改动包单测、定向集成测试。
4b. 独立结构审查（不看我的结论，只给代码与设计）：旧路径是否删净（扫描路径不再调用 `RefreshRelease`/`SaveWithFeedback`、逐候选事务入口）、规则是否只在一处、新文件边界是否清楚；问题返工后再测量。
5. 小库（2000 首）试跑：main 与分支各跑 S1，对比目录内容摘要必须一致；同时核对全部采集项都产出。
6. 10 万首测量（唯一一次）：S1 → S2 → S3 → S4，生成报告；对照验收标准。
7. 规范更新、发版说明（迁移、K3 行为）、提交、合入 main（先通知其他会话）。

## 验证命令（范围上限，按改动收窄）

```bash
cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
cd backend && mise exec -- go test ./internal/library/... ./internal/catalog/ingest/... ./internal/catalog/artwork/... ./internal/catalog/internal/projections/... ./internal/curation/... -count=1
ROOMUSIC_TEST_RUN='<T-A、T-B 新增与受影响用例名>' ./scripts/test-integration.sh
```

## 回退点

- B：批大小常量设为 1 等价于逐候选；整体回退为恢复旧保存循环。
- A：删除预遍历比对，恢复整根路径；迁移 down 删表。
- K3：删一行 `SET LOCAL`。
