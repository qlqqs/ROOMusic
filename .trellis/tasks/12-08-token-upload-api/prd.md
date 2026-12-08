# 令牌上传接口

## 目标

让外部程序（下载器的完成脚本、定时任务等）和 agent 用访问令牌调用现有的分块上传接口，把另一台机器上的音乐传进 ROOMusic，不再要求网页登录会话。

本任务只做令牌 REST 接口（2026-12-08 讨论定，参考 Immich、Paperless-ngx、Funkwhale 的“令牌接口”做法）。

## 现状

- 上传接口：`backend/internal/library/httpapi/uploads.go:24`。`GET targets` → `POST` 建批次（清单：`root_id` 和 `folders[].files[]{relative_path,size}`）→ `PUT {batch}/files/{file}?offset=N` 分块（单块不超过 32 MiB，`application/octet-stream`）→ `GET {batch}` 查状态（含 `scan_id`、`scan_status`）。
- 认证：`uploads.go:41-47` 写请求先做同源校验，再用 `guard.RequireAdmin` 认会话 Cookie（`identity/guard.go:96`），不认 Bearer。
- 上传规则：只新增，不覆盖、不删除；每个文件夹传完原子发布，只扫这一批；中断后可以从已接收的位置续传（`upload/chunks.go:74` 返回 409 `offset_conflict`，附带 `offset`）。
- 访问令牌：`steward/token`，范围分 `read` 和 `read_write`（迁移 0052 有 CHECK 约束），目前只给 MCP 用。MCP 认证包括 Bearer 解析、来源限流和成员开关，见 `steward/mcp/handler.go:61-90`，合同在 `.trellis/spec/backend/steward-runtime-contracts.md` 第 14 节。界面在“设置 › 访问令牌”（`frontend/src/features/steward/components/access-tokens.tsx`）。
- 批次表 `upload_batches` 只记录 `created_by`（迁移 0145）。

## 已定决定（2026-12-08，qlqq 选定）

- D1：新增“仅上传”令牌范围（`upload`）。管理员的“仅上传”令牌和“读写”令牌都能上传；“只读”令牌不能。“仅上传”令牌连不上 MCP。只有管理员能签发“仅上传”令牌。
- D2：批次记录是用哪个令牌传的。“最近上传”里由令牌上传的批次显示一个图标，悬停提示里给出令牌名称。
- 只做令牌 REST 接口；MCP 上传工具、命令行上传工具、WebDAV 不做。

## 需求

- R1：上传相关的全部路由（targets、建批次、最近上传、批次状态、取消、分块）接受 `Authorization: Bearer <令牌>`。带令牌的请求不认 Cookie，不做同源校验（带 `Origin` 时仍按 MCP 的规则校验）。没有 Authorization 头的请求行为不变。
- R2：令牌所属用户必须是管理员，范围必须是 `read_write` 或 `upload`，否则返回 403。
- R3：令牌认证失败和 MCP 共用同一个来源限流计数。
- R4：`upload` 范围的令牌访问 MCP 返回 403。成员签发 `upload` 令牌被拒。
- R5：用令牌建的批次记下令牌标识和当时的令牌名称。批次状态和最近上传接口返回令牌名称，网页上传的批次返回 null。
- R6：令牌界面为管理员增加“仅上传”选项；列表显示该范围；签发后的对话框不再给 MCP 接入命令，改给上传文档的说明。
- R7：“最近上传”中由令牌上传的批次显示图标，悬停提示和读屏名称给出令牌名称。
- R8：新增中文文档 `docs/upload-api.md`，写明流程、错误码和一个可运行的 bash 示例（分块、续传、等待入库）。`docs/steward-mcp.md` 的令牌一节提到“仅上传”范围。

## 验收标准

- A1：用管理员的 `upload` 或 `read_write` 令牌，不带 Cookie 和 Origin，按 targets → 建批次 → 分块 PUT → 查状态，能把一个文件夹传进曲库并触发这一批的扫描（R1、R2）。
- A2：`read` 令牌、成员令牌返回 403；缺失、无效、过期、已吊销的令牌返回 401 和 `WWW-Authenticate: Bearer`；连续失败与 MCP 合并计数，到阈值后返回 429（R2、R3）。
- A3：现有网页上传（Cookie 加同源）的行为和测试不变（R1）。
- A4：`upload` 令牌调 MCP 返回 403；成员签发 `upload` 令牌被拒（R4）。
- A5：令牌建的批次在状态和最近上传响应里带令牌名称，令牌吊销后名称仍在；网页批次为 null（R5）。
- A6：界面：管理员能签发“仅上传”令牌，成员看不到这个选项；最近上传的令牌批次显示图标和提示。合入前给 qlqq 看截图（R6、R7）。
- A7：迁移可以往返；文档里的 bash 示例在本地隔离实例上实际跑通一次（R8）。

## 不做

- MCP 上传工具、命令行上传工具、WebDAV、从下载器拉取。
- 成员上传。
- 生产部署和在生产上验收：另行授权。

## 规划选定记录

- 方式：人工选定。选定人：qlqq。依据：2026-12-08 会话中的两次选择框（D1、D2）和“只做令牌 REST 接口”。
