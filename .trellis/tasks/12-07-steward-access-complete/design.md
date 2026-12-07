# 设计

所有新工具：`MinRole: admin`，`Untrusted: true`（输出是资料不是指令），成员不可见。工具名与前端标签由主代理补前端。

## A. 通用接口工具（`backend/internal/steward/apitools`）

现有 `find_api` / `call_api` 与手写目录 `Endpoints` 保留（有更好的说明、预览和撤销）。新增三件：

| 工具 | 只读 | 作用 |
| --- | --- | --- |
| `list_api_routes` | 是 | 按关键词、方法过滤主路由表全部路由。每条给 `method`、`pattern`、处理函数的完整名（`runtime.FuncForPC`，供到源码里看请求体）、已登记的目录工具名（有则提示优先用它）、排除时的理由。分页。 |
| `api_get` | 是 | 输入 `path`（含查询串，或另给 `query` 对象）。按主路由表匹配（`mux.Handler`），被排除的拒绝；以调用者身份在进程内执行 GET。JSON 响应原样返回（按现有大小上限截断并说明）；非 JSON 只返回状态、类型和长度。 |
| `api_request` | 否（写） | 输入 `method`（POST/PUT/PATCH/DELETE）、`path`、`body`（任意 JSON）。走方案确认：预览显示“方法 路径”与格式化的请求体；不可撤销；`Scope` 与目录里的写入工具相同。确认后以确认者身份在进程内执行，返回状态与响应体。 |

- 进程内执行复用 `invoke.go` 的 `call`（同样的身份、请求头、日志与错误处理）。
- 输出屏蔽：响应 JSON 里键名像凭据的字符串值（沿用 `diagnostics` 的凭据规则）替换为 `[redacted]`。
- 排除清单 `Exclusions` 改为“通用工具也不能用”的硬清单，只保留 PRD 第 1 条列出的几类；其余条目删除（它们改由通用工具覆盖）。
  `TestStewardAPIRouteCoverage` 改为：排除清单的每条都对应真实路由且有理由；不再要求每条路由登记或排除。
- 管家自己的对话、插话、继续、方案取舍、重新审查等 `/api/v1/me/steward/conversations/**` 写入，以及签发令牌、客户端凭据的接口必须在硬清单里，测试固定。

## B. 文件、日志、网络、后台调查（`backend/internal/platform/diagnostics`、`stewardtools`、`backend/internal/app`）

### 文件

`list_instance_directory`、`read_instance_file` 替换为 `list_files`、`read_file`（`offset`、`length` 最多 256 KiB、`tail`）、`search_files`（RE2，`max_matches` 最多 500，`context` 最多 3 行，遍历有上限）。
可读根只有实例数据目录与部署目录（日志目录在数据目录下），对话与后台相同；拒读清单与现有相同（实例密钥、部署目录下 `secrets/`、`postgres/`、`data/`、`backups/`）。
文本逐行经凭据屏蔽；二进制只给元数据。拒读与屏蔽规则在 diagnostics 的访问规则文件里一处定义。

### 日志

- 日志环 `Detail` 收进全部不在白名单里的顶层属性（含 WithAttrs 绑定的；命名组的属性以 `组.键` 展开）：字符串原值、数字与布尔转文字、error 调 `Error()`、
  其他类型用 `fmt.Sprint` 但不调用 `LogValuer`（沿用 recover 保护）。屏蔽与上限沿用 `RedactLogDetail`；每条记录合计上限改为 8 KiB。
- 完整日志文件：`<数据目录>/logs/roomusic.log`，写入与标准输出相同的 JSON 行，每行先经凭据屏蔽；20 MB 滚动，保留 `roomusic.log`、`.1`、`.2`。
  写入失败不影响标准输出与业务（记一次 WARN 后停用）。备份不包含 `logs/`。

### 后台调查（无人值守）

- 工具按 `Scope == ScopeRead`（真正只读、不转发到写入）纳入，再加 `file_issue_report`；`call_api` 这类可转发到写入的入口与所有需确认的工具不进后台。

## 文档

ADR 0005 第 3 节“管理员的只读诊断”与第 7 节剩余风险由主代理更新：接口全开（写入经确认）、完整日志与日志文件。文件不扩根、不做网络探测（管家能提交公开 issue，敏感处不开放，2026-12-07 用户决定）。
