# 执行计划：通用接口工具（方案 F）

## 步骤

1. **工具定义与运行时（后端，Codex astra）**
   - `tool.Definition` 加 `Deferred` 和 `Sensitive`；`modelTools` 过滤掉延迟工具。
   - `call_api` 在 `run.go:415` 之前解包。
   - `sharedDirect`、`reviewPolicy`、`DecidePlan` 的免确认检查，以及 MCP 的 `allowsDefinition`，都加上对敏感工具的处理。
2. **用户填写字段（后端，同一代理）**
   - `PlanDecision.UserValues`，确认时检查必填字段。
   - 执行时在内存里并入入参，确认这些值不落库、不进事件。
   - 值丢失时该项失败。
3. **进程内调用（后端，同一代理）**
   - `Guard` 的 context 身份、内部 Origin 放行、请求构造、幂等键与请求 ID。
   - 非 2xx 转成工具错误，按 `Redact` 打码，补日志字段。
4. **清单与覆盖测试（后端，同一代理）**
   - 登记全部管理 JSON 接口，逐条标注：读写、撤销、敏感、用户字段、打码、`ModelSafe`、页面。
   - 写排除表。
   - 与专用工具的拒绝规则对齐（备份、成员）。
   - 登记 `find_api`；修 `submit_artist_media` 的注册。
5. **规范**：修订 `.trellis/spec/backend/agent-and-operation-guidelines.md:122`，在 `steward-runtime-contracts.md` 里写明延迟工具、解包、敏感工具、用户填写字段的规则。
6. **前端（主代理）**
   - 接口工具的标签用 `summary`。
   - 敏感项提示；`user_fields` 输入框，并作为确认的前置条件。
   - 工具过程摘要。
7. **测试（另一个 Codex sol 代理）**
   - 覆盖测试。
   - 发给模型的工具列表里没有延迟工具；解包后持久化的是真实工具名。
   - `find_api` 的关键词检索。
   - 读写调用与网页一致；非 2xx 显示为失败；schema 字段级错误。
   - 敏感工具：审查批准无效、不能免确认、operator 不直接执行、MCP 看不到。
   - 用户字段：不出现在模型请求、数据库、事件中；值丢失时该项失败。
   - 按声明打码；合并、认领、重复艺人、插件安装的端到端流程。
   - 清单外接口、非管理员调用被拒绝；外部请求的 Origin 检查不变。
   - 后台注册表里没有新工具；`submit_artist_media` 可用。
   - 前端：方案卡的输入框与确认按钮联动（vitest）。

## 验证

只跑改动包的整包单测，不跑整树：
- `go test` 覆盖 `./internal/steward/...`、`./internal/app/...`，以及改动了的 `identity`、`backup` 等包。
- 依赖门禁。
- `go build ./...`。
- 前端只跑 steward 相关的 vitest，加上 typecheck 和 lint。

## 风险与回退点

- **进程内身份**：只能经 context 注入，并且外部请求无法伪造。测试必须覆盖“外部请求带同名请求头无效”。
- **解包位置**：解包在持久化之前。如果实施时发现事件已经先发出，就把解包提前到 provider 结果解析处。
- **回退**：这些工具都是延迟的，只要不注册 `find_api` 和 `call_api`，模型就看不到它们。
