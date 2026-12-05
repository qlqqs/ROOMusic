# 新版本提示：技术设计

## 边界

新模块 `backend/internal/updatecheck`，照匿名统计（`internal/insights`）的结构：服务 + 调度 + `httpapi`。不查询其他模块的表，只依赖 `buildinfo`、`egress`、数据库。

## 数据

迁移 `0160_update_check`：单行表 `update_check`

| 列 | 说明 |
| --- | --- |
| `id boolean PK DEFAULT true CHECK (id)` | 单行 |
| `enabled boolean NOT NULL DEFAULT true` | 管理员开关 |
| `latest_version text` | 上次成功取到的最新正式版（去掉 `v`），可空 |
| `release_url text` | 该版本的 Release 页面，可空 |
| `last_attempt_at timestamptz` / `last_success_at timestamptz` | 调度与展示 |
| `last_error text` | `network`、`http_<码>`、`invalid_response`，成功清空 |

down 删表。加迁移要同步诊断样本里的迁移版本号（见记忆“合入前跑依赖门禁”）。

## 配置

- `ROOMUSIC_UPDATE_CHECK_DISABLED`（布尔，默认 false）：强制关闭。`compose.prod.yaml`、`deploy/nas/compose.yaml` 加同名变量。
- 设了 `ROOMUSIC_UPSTREAM_MOCK_URL` 时请求发到 mock 的 `github` 服务：`<mock>/github/repos/qlqqs/ROOMusic/releases/latest`。
- 地址常量由 `buildinfo.ProjectURL` 推出 owner/repo，不另开环境变量。

## 调度

- 只在“有版本号且未被部署关闭”时启动。启动后约 1 分钟首次检查，然后以 `last_attempt_at + 24h` 为下一次；开关关闭时每 5 分钟复查。
- 尝试前以 `last_attempt_at` 做条件更新登记，并发或崩溃不会补发（同 insights）。
- PUT 打开开关时唤醒调度，若上次尝试已超过 24 小时立即检查。

## 出站

- `egress.NewClient(Policy: PublicOnly, Timeout: 10s)`，经全局代理；GitHub API 不重定向，按 egress 默认不跟随。
- 请求头：`Accept: application/vnd.github+json`、`User-Agent: ROOMusic/<版本>`、`X-GitHub-Api-Version: 2022-11-28`。不带任何实例信息。
- 响应：200 时读 `tag_name`、`html_url`、`draft`、`prerelease`；响应体上限 1 MiB。`tag_name` 去掉前缀 `v` 后必须通过 `buildinfo.ValidVersion` 且不是预发布，`html_url` 必须是 `https://github.com/qlqqs/ROOMusic/releases/` 开头，否则 `invalid_response`。非 2xx 记 `http_<码>`（含 403/429 限流）。

## 比较

语义化版本比较（主、次、修订数字；当前为预发布且主次修订相同时，正式版更新）。在 `updatecheck` 包内实现，带单测。

## 接口

| 方法与路径 | 权限 | 说明 |
| --- | --- | --- |
| `GET /api/v1/admin/update-check` | 管理员 | `{enabled, forced_off, current_version, latest_version, release_url, update_available, last_attempt_at, last_success_at, last_error}`；`update_available` 由服务端按当前版本比较，开关关闭或部署关闭时恒为 false 且 latest 字段为 null |
| `PUT /api/v1/admin/update-check` | 管理员，同源 | `{enabled}`，返回同上；部署关闭时 `409 update_check_forced_off`；缺字段 `400 invalid_input` |

开发构建：GET 返回 `current_version: null, update_available: false`，开关照常可改但不会出站。

API 样本放 `backend/internal/app/testdata/api-samples/update-check/`，前端契约测试用。管家只读工具表是否要加这个接口：不加（不在本任务范围）。

## 前端

- `features/system` 加 `fetchUpdateCheck`/`useUpdateCheck`（staleTime 1 小时，窗口获焦时刷新）与 `useSetUpdateCheck`。
- `app/shell/brand.tsx` `VersionTag`：`update_available` 时版本号右上角 6px 金色圆点（`--accent` 系，暗色可见），读屏名改为“版本 X，有新版本 Y，关于”。版本号可能被截断，圆点放在链接容器外侧角上不被裁切。
- 关于页 `Build` 下方一行“有新版本 0.8.14”带外链箭头，链到 `release_url`；“项目”组下加一行开关“检查新版本”，部署关闭时禁用并在说明里写原因；失败时在行下次要色写“上次检查失败”。
- 文案中英双语，遵守界面文字规范。

## 文档

- 新 ADR 0014：检查新版本（补充 ADR 0005 出站目的地 `api.github.com`；默认开启的理由：只读请求、不带实例信息）。
- `deploy/production/README.md` 写关闭方法；`.trellis/spec/backend/update-check-contracts.md` 记合同，后端 spec index 加一行。

## 回滚

纯新增：回滚镜像后 0160 表多余但无害；down 迁移删表。
