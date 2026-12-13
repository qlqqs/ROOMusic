# 执行计划：飞牛原生 fpk

工作目录：`orca worktree create --repo path:<主仓库> --branch feat/fnos-native-fpk --base-branch main --name fnos-native-fpk --setup skip`。子代理不提交 Git，由主代理审阅后提交。

## 步骤

1. **后端：内置库与配置**（Codex gpt-6.3-astra，实现）
   - design §4 第 1–6 条：`ROOMUSIC_PG_SOCKET_DIR`、目录自动创建、builtin 排序、`Pdeathsig`、root 运行 CLI 拒绝、去掉 docker compose 字样。
   - 范围：`backend/internal/platform/config/`、`backend/internal/platform/postgres/`、`backend/internal/backup/`、`backend/cmd/roomusic/`。
2. **后端：文件夹浏览**（同上，可与 1 同一代理）
   - design §6：`ROOMUSIC_BROWSE_ROOTS_FILE`、首层条目完整路径、权限错误带部署方式标记。
   - 范围：`backend/internal/library/`、`backend/internal/platform/config/`；改动 API 样本时同步 `backend/internal/app/testdata/api-samples/`。
3. **后端：迁移子命令**（同上）
   - design §5：`roomusic migrate-legacy-db`。
4. **测试**（Codex gpt-6.2-sol，不同于实现代理）
   - socket 目录配置与长度校验、数据根自动创建、builtin 排序新库、root 拒绝。
   - 浏览根文件：有、无、空、含不存在目录、变更后无需重启。
   - 迁移：用 v0.8.27 镜像生成的 musl `en_US.utf8` 库（合成数据，含 `/music` 与授权目录两类根），迁移后行数一致、根目录路径改写、`tag_writeback_enabled` 不变、旧库原样保留；旧库属主不对时报错不动数据。
5. **前端**（主代理）：首层完整路径显示、飞牛权限提示文案（中英）。改 API 样本后跑前端契约测试与 typecheck。
6. **打包**（Codex gpt-6.3-astra）
   - `deploy/fnos/` 改为原生（design §2、§3、§6 的回调）；`scripts/build-fnos-fpk.sh`（design §8）；删除 `render-compose`、compose 模板及 `check-production-compose.sh` 中的飞牛部分。
   - 范围：`deploy/fnos/`、`scripts/`、`.github/workflows/fnos.yml`、`ci.yml` 中相关作业。
7. **打包测试**（Codex gpt-6.2-sol）：重写 `scripts/tests/test_fnos_package.py`——环境导出、浏览根记录（含显式为空撤销）、start 就绪与失败写 `TRIM_TEMP_LOGFILE`、守护循环重启与快速失败上限、stop 进程组清理、旧容器占端口时的提示。
8. **本机演练**（主代理）：假 `TRIM_*` 环境、uid 1000 非 root，在 Debian 12 容器（glibc 2.36）里装入 `--nosign` 包 `app/`，跑 start → `/readyz` → 登记共享目录与一个授权目录并扫描合成音频 → 变更授权列表后刷新首层 → stop；另跑一次从 v0.8.27 Docker 版数据目录的迁移。
9. **文档与合同**（主代理）：`docs/install-nas.md` 飞牛一节、PTP sysctl 办法、旧库删除方法；`.trellis/spec/backend/deployment-environment-contracts.md`、`library-folder-contracts.md`；旧任务 `12-08-fnos-fpk` 的 `store/` 材料改为原生版（真机清单按 prd 真机项重写）。
10. **CI**：推分支跑 CI，`fnos.yml` 不签名演练 x86、arm。
11. **真机**（qlqq）：按 `store/device-checklist.md` 新版逐项验，通过后合入 main，删除分支。

## 验证命令（只覆盖改动）

- `cd backend && go test ./internal/platform/config/... ./internal/platform/postgres/embedded/... ./internal/library/... ./internal/backup/... ./cmd/roomusic/...`（集成用例按名收窄，不跑整包集成）
- 迁移集成用例：`ROOMUSIC_TEST_RUN=<迁移用例名>` 定向运行
- `python3 -m pytest scripts/tests/test_fnos_package.py`
- 前端：契约测试 + `npm run typecheck`（只在改样本、改测试后）
- `actionlint .github/workflows/fnos.yml .github/workflows/ci.yml`
- 依赖门禁（见记忆 merge-run-dependency-gate）在合入 main 前跑

## 风险与回退点

- 步骤 1 的 initdb 规则对 Docker 新装同样生效：`scripts/tests/test_production_deployment.py` 中新装用例定向跑一次。
- 步骤 6 之前 `deploy/fnos/` 仍是 Docker 版，分支未合入前 main 发版不受影响。
- 真机项不通过时只在分支上修，不合入。
