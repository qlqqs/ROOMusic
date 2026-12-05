# 新版本检查合同

## 状态与配置

迁移 `0160_update_check` 创建并初始化单行表 `update_check`，布尔主键 `id` 恒为 true。`enabled` 默认 true。可空的 `latest_version`（去掉 v）、`release_url` 和 `last_success_at` 保存最近一次成功结果。`last_attempt_at` 和 `last_error` 记录最近尝试。down 删除该表。

`ROOMUSIC_UPDATE_CHECK_DISABLED` 为布尔值，默认 false，非法值阻止启动。设为 true 时部署配置覆盖数据库开关。管理员关闭开关会隐藏已存的提示，重新开启后可以再次读取。

## 调度

仅带版本号且部署允许检查的构建启动调度。启动后约一分钟检查是否到期，再按上次尝试时间加 24 小时调度。尝试前在同一条 UPDATE 中校验开关与上次尝试时间并登记新时间。失败保留上次成功的三个字段，下一轮再查；成功清除错误码。关闭时每五分钟复查设置。PUT 打开时唤醒调度，到期就检查。

## 出站

从 `buildinfo.ProjectURL` 取得仓库，GET `https://api.github.com/repos/qlqqs/ROOMusic/releases/latest`。客户端使用 `egress.PublicOnly` 与全局出站代理，超时 10 秒，不跟随重定向。配置 `ROOMUSIC_UPSTREAM_MOCK_URL` 后请求同一服务下的 `/github/repos/qlqqs/ROOMusic/releases/latest`。

请求头为 `Accept: application/vnd.github+json`、`User-Agent: ROOMusic/<当前版本>` 和 `X-GitHub-Api-Version: 2022-11-28`。请求无正文、凭据或实例标识。

仅接受 HTTP 200，JSON 上限 1 MiB。`draft` 与 `prerelease` 须为 false。`tag_name` 去掉可选的 v 后须通过 `buildinfo.ValidVersion` 且为正式版。`html_url` 必须以项目的 `https://github.com/qlqqs/ROOMusic/releases/` 开头。网络错误记 `network`，非 2xx 记 `http_<状态码>`，其余无效响应记 `invalid_response`。

## 管理接口

| 方法与路径 | 请求与响应 |
| --- | --- |
| `GET /api/v1/admin/update-check` | 管理员读取 `enabled`、`forced_off`、`current_version`、`latest_version`、`release_url`、`update_available`、`last_attempt_at`、`last_success_at`、`last_error`。 |
| `PUT /api/v1/admin/update-check` | 管理员同源请求 `{"enabled":true}` 或 `{"enabled":false}`，返回同一状态结构。缺少开关返回 `400 invalid_input`，部署强制关闭时返回 `409 update_check_forced_off`。 |

按主、次、修订版本号的数字比较最新正式版。当前版本是同号预发布时，正式版也算更新。开发构建的 `current_version` 为 null、`update_available` 为 false，仍可读写开关。关闭或强制关闭时，`enabled` 和 `update_available` 为 false，`latest_version` 与 `release_url` 为 null。

样本位于 `backend/internal/app/testdata/api-samples/update-check/`。设计决定见 [ADR 0014](../../../docs/architecture/adr/0014-update-check.md)。
