# 实施：飞牛 fpk 打包与发版

分支 `feat/fnos-fpk`，独立工作目录（Orca worktree，基线本地 main）。实现与测试由不同 Codex 子代理执行，主代理验收与提交。不推送、不部署、不碰本机生产实例（38988、319/320 已被生产占用，演练须避开）。

## 步骤

1. 镜像无需改动（`12-09-ptp-into-app` 已合入并随 v0.8.26 发布）。
2. **fpk 源目录与渲染脚本**（实现代理 A，gpt-6.2-astra high）
   - `deploy/fnos/` 全部文件，按 `design.md` §2、§3。
   - `deploy/fnos/cmd/render-compose`：bash，`set -euo pipefail`，规则按 design §3。
3. **构建脚本**（同一实现代理 A）
   - `scripts/build-fnos-fpk.sh`，按 design §5；fnpack 缓存到 `temp/fnpack/`，校验 sha256。
4. **一致性检查**（同一实现代理 A）
   - `scripts/check-production-compose.sh` 增加：用假 `TRIM_*` 值渲染飞牛模板后 `docker compose config`，比较 app、postgres 与主 Compose 的环境变量、健康检查、只读根、tmpfs、日志、postgres 入口脚本一致，只允许 design §3 表内差异。
5. **发布流水线**（同一实现代理 A）
   - 新增 `.github/workflows/fnos.yml`（workflow_call + workflow_dispatch），`release.yml` 新增调用它的 `fnos` 作业，按 design §5。
6. **文档**（主代理自写）
   - `docs/install-nas.md` 飞牛一节；README 安装段落如有飞牛入口同步；英文对应文档同步。
7. **测试**（测试代理 B，gpt-6.2-sol high，在 A 完成后）
   - `scripts/tests/test_fnos_package.py`：render-compose 的路径过滤（相对路径、`..`、换行、保留路径、与共享目录重复、空值撤销、未设置时读保存值）、生成文件可被 `docker compose config` 解析；构建脚本占位符替换与 changelog 提取（不调用 fnpack 与 docker 的部分）。
   - 接进 `.github/workflows/ci.yml` 与 `test_release_check.py` 同一步骤。
8. **本机演练**（主代理，验收用）
   - 构建镜像到本地 tag（不推送），`scripts/build-fnos-fpk.sh <本地版本> x86 temp/fnos-build --nosign`，fnpack 校验通过、包内文件清单正确。
   - 飞牛 Compose 演练：用假 `TRIM_*`（uid 1000、临时 PKGVAR、临时共享目录放合成音频）渲染，端口改成空闲端口，唯一 Compose 项目名 up，确认 `/readyz`、postgres 属主修正、以 uid 1000 运行、能登记并扫描 `/music` 与一个授权目录；结束 down 并删临时目录。
9. **上架材料**（主代理）：任务目录 `store/`：审核说明、截图清单、商店文案、真机验证清单（design §7 各项 + 安装、升级、卸载）。
10. **证书接入**（qlqq 下载证书后）：`fnpack cert import` 核对；经确认后 `gh secret set FNOS_DEVELOPER_KEY/FNOS_DEVELOPER_CRT`（从文件读，不经命令行参数）。
11. **补给 v0.8.26**（合入 main、Secrets 配好后，经 qlqq 确认）：`gh workflow run fnos.yml -f tag=v0.8.26 -f upload=true`，核对 Release 附件。

## 验证命令（范围上限）

```bash
scripts/check-production-compose.sh
python3 scripts/tests/test_fnos_package.py
python3 scripts/tests/test_release_check.py           # release.yml 改动相关
docker run --rm -v "$PWD:/repo" -w /repo rhysd/actionlint:1.7.12 -color
bash -n deploy/fnos/cmd/* scripts/build-fnos-fpk.sh
```

加上第 8 步演练。不跑后端、前端测试（未改代码）。

## 审查关口

- A 完成：主代理审 diff 有无越界（只许 `deploy/fnos/`、`scripts/build-fnos-fpk.sh`、`scripts/check-production-compose.sh`、`.github/workflows/release.yml`、`.github/workflows/fnos.yml`）。
- 合入前：依赖门禁按记忆 merge-run-dependency-gate；收尾做独立结构审查。

## 回滚点

- `release.yml` 改动单独一个提交，可单独回退而不影响镜像发布。
