# 实施计划：全量扫描性能

## 工作目录与分工

- 分支 `perf/full-scan`，基线本地 `main`；用 `orca worktree create --repo path:<主仓库> --name full-scan-perf --branch perf/full-scan --base-branch main --setup skip` 建独立工作目录。
- 后端实现与测试交给 Codex（Orca 编排，实现与测试分属不同代理；均不得提交 Git）：
  - 实现 A（`gpt-6.2-astra` high）：R1、R4、R5（扫描流程与协调，跨 library/ingest）。
  - 实现 B（`gpt-6.2-sol` high）：R2、R6（边界清楚的单点修改）。
  - 实现 C（`gpt-6.2-astra` high）：R3，在第一次基准抓到计划后再派。
  - 测试 T（`gpt-6.2-sol` high）：为 A、B、C 的改动写定向测试，不改实现代码。
- 主代理：R7（compose、检查脚本、文档）、基准重跑与计划抓取、审阅、规范更新、发版说明、提交。
- 派活说明开头：`Active task: .trellis/tasks/12-07-full-scan-performance`，并写“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”；写明允许修改的目录、规范与本任务文档路径、验证命令。

## 步骤

1. 建工作目录与编排 Run。
2. 并行派 A、B；主代理同时做 R7。
   - A 允许修改：`backend/internal/library/`、`backend/internal/catalog/ingest/`（非测试文件）。
   - B 允许修改：`backend/internal/catalog/internal/fieldlayers/`、`backend/internal/backup/`（非测试文件）。
   - R7 修改：`compose.prod.yaml`、`deploy/nas/compose.yaml`、`scripts/check-production-compose.sh`、`.env.prod.example`、`deploy/production/README.md`、`docs/install-nas.md`。
3. 审阅 A、B；派 T 写测试（依赖 A、B 完成）：
   - R1：全量扫描后入库封面与改动前一致、暂存行不含 `artwork` 字节、`artwork_deferred_loads>0`；CUE 虚拟轨与 survivor 迁移封面用例；
   - R4：用另一事务锁住暂存行使退出清理触发服务端超时，断言扫描写成终态（root 不完整、有 `staging_write_failure`）、连接可继续使用、下一次扫描开始时回收遗留行；`persistScanInterruption` 在暂存删除失败时仍写入终态；
   - R5：注入进度回调记录，断言整理段 `percent_bp` 单调、落在 3/5 与 4/5 之间、合同字段不变；
   - R2：删除前后行集合等价（含曲目换发行的层行）；
   - R6：备份文件 `pg_restore --list` 中两张暂存表有 TABLE 无 TABLE DATA。
4. 构建本地镜像（固定提交、独立目录构建），用 `temp/scan-bench` 部署跑 10 万首首次全量扫描（第一轮），`auto_explain.log_min_duration=100ms` + `log_analyze` + `log_buffers`，抓 R3 相关语句计划，记录各阶段用时与 `snapshot.sh` 快照。
   - 注意：本地镜像缺 AcoustID 应用密钥，基准不依赖声纹，可接受。
5. 依据第 4 步计划派 C 做 R3（允许修改：`backend/internal/catalog/ingest/scan_feedback*.go`，及确认后的 `catalog_refresh_attention` 所在文件）；T 补 R3 的语句结果等价测试（如有改写）。
6. 第二轮基准：同一曲库、同一配置重跑，逐条核对 AC1–AC5；R7 另起一次以新 compose 启动核对 `SHOW` 与覆盖（AC6）。
7. 规范更新（见 design.md 各节）与发版说明草稿“升级注意”（R7 需手动更新 compose；R1 无需操作）。
8. 合入前门禁，提交，合入 main（合入前通知共用主仓库的其他会话）；不推送，除非用户要求。

## 验证命令（范围上限，按改动收窄）

```bash
# 依赖门禁（合入前在合并结果上跑）
cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
# 改动包单元测试（整包一次）
cd backend && mise exec -- go test ./internal/library/... ./internal/catalog/ingest/... ./internal/catalog/internal/fieldlayers/... ./internal/backup/... -count=1
# 定向集成测试（按 T 新增与受影响的用例名收窄）
ROOMUSIC_TEST_RUN='<用例名正则>' ./scripts/test-integration.sh
# compose 静态检查
scripts/check-production-compose.sh
```

不跑整套集成或前端全套；前端未改动，不跑前端测试。

## 回退点

- R1：`scan_pipeline.go` 的 `deferred()` 与两处字节清空。
- R4：`scanner.go` 退出清理、`scans.go` 终态与清理拆分、扫描开始的遗留回收，三处可独立回退。
- R2/R6/R7 各自单文件或单处参数。
- R3 依赖计划结论；若显示需要重构反馈系统，停下向用户汇报，不扩大范围。

## 基准环境清理

验证结束后 `docker compose -p roomusic-scanbench down -v`，删除 `temp/scan-bench`（约 6.7 GB），只清本任务创建的资源。
