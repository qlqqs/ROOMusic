# 设计：令牌上传接口

## 边界与依赖方向

- `library` 不引用 `steward/*`。上传路由在 `library/httpapi` 里定义一个本地接口，由 `app` 装配时用令牌存储实现：

  ```go
  // TokenCaller 是 Bearer 认证成功后的调用者。
  type TokenCaller struct {
      User      identity.User
      TokenID   string
      TokenName string
      CanUpload bool // 范围是 read_write 或 upload
  }
  type TokenAuthenticator interface {
      // Authenticate 处理来源、限流、解析与校验；失败时已写出响应并返回 false。
      Authenticate(w http.ResponseWriter, r *http.Request) (TokenCaller, bool)
  }
  ```

- 共用认证器的日志与文案不提 MCP：限流事件为 `steward.token.auth.throttled`，503 文案为“暂时无法验证访问令牌。”。
- Bearer 认证的公共步骤（来源（带 Origin 时）→ 限流 → 解析 → `Store.Validate` → 401 加 `WWW-Authenticate`、503）目前写在 `steward/mcp/handler.go:61-90`。把这一段抽成 `steward/token` 下的一个 HTTP 认证器（新文件，或子包 `steward/token/bearer`），MCP 和上传都调用它，删掉 MCP 里的重复代码。`steward/token` 包注释里的“不提供 HTTP 认证入口”要一并改掉；具体落在哪个包，以 `TestPackageDependencyDirections` 通过为准。
- 限流：`app` 只建一个 `identity.SourceThrottle` 给令牌认证用，MCP 和上传共用。
- `Validate` 返回的 `Principal` 增加 `TokenName`（同一条 SELECT 里多取 `name`），上传批次就不用再跨表查。

## 令牌范围

- `token.ScopeUpload = "upload"`。签发时，非管理员选 `upload` 返回 `403 forbidden`（“只有管理员可以创建仅上传令牌。”）。
- MCP：认证成功后、成员开关检查前，`scope == upload` 返回 `403 forbidden`（“此令牌只能用于上传音乐。”）。`allows` 和 `allowsDefinition` 不用改。
- 迁移（编号取实施时下一个空号；12-08 main 上最新为 0168，其他会话可能同时在加）：
  - `steward_access_tokens.scope` 的 CHECK 改为 `('read','read_write','upload')`；
  - `upload_batches` 加 `token_id uuid REFERENCES steward_access_tokens(id) ON DELETE SET NULL` 和 `token_name text`，CHECK `token_id IS NULL OR token_name IS NOT NULL`：令牌行随用户删除时只清空标识，名称作为当时的快照保留；
  - down：删两列；删除 `scope='upload'` 的令牌行，再恢复原 CHECK。

## 上传路由认证（`library/httpapi/uploads.go`）

```
有 Authorization 头？
 ├─ 有 → TokenAuthenticator.Authenticate（401/429/503 已写出）
 │        → 非管理员：403 forbidden；!CanUpload：403 forbidden（“此令牌没有上传权限。”）
 │        → actor = 用户；tokenRef = {TokenID, TokenName}；不做同源校验
 └─ 没有 → 现状：写请求 RequireSameOrigin，再 RequireAdmin；tokenRef = nil
```

- 判断依据是请求头里有没有 `Authorization`，不是 Cookie。带了头但格式不对按 401 处理，不回落到 Cookie。
- `httpserver.SetActor` 照常设置，便于请求日志关联。

## 服务与数据

- `upload.Service.Create(ctx, actor string, source *TokenRef, input Manifest)`，`TokenRef{ID, Name}`，写进两列。
- `BatchInfo` 增加 `token_name *string`（JSON 始终输出，null 表示网页上传）。`batch` 和 `recent` 两个查询都返回它。
- 其余流程（分块、续传、发布、扫描、清理）不变。

## 前端

- `features/steward`：范围类型加 `upload`；签发对话框对管理员显示第三个选项“仅上传”（说明：只能上传音乐，不能连接管家）；列表显示范围标签；签发成功对话框里 `upload` 令牌不显示 `claude mcp add` 命令，改为一句说明和上传文档链接。
- `features/library` 的 `upload-tab.tsx` “最近上传”：`token_name` 不为 null 时在批次行显示钥匙图标，`title` 和 `aria-label` 是“通过访问令牌“{name}”上传” / “Uploaded with access token “{name}””。
- 文字遵循界面文字规范，中英双语；合入前用 Playwright 截图给 qlqq 看。

## 接口样本与契约

- 重录或新增样本：令牌列表含 `upload` 范围的条目；上传批次和最近上传含一条 `token_name` 非 null、一条为 null 的记录。
- 诊断样本 `diagnostics/admin.json` 的 `migration_version` 跟着新迁移更新。

## 兼容

- 这是新增能力：现有客户端不带 Authorization 头，行为不变；令牌表只放宽 CHECK，旧令牌不受影响。没有需要人工选择的兼容取舍。

## 回滚

- 回滚镜像前先执行 down 迁移：会删除已签发的“仅上传”令牌，以及批次上的令牌来源记录。批次本身和已上传的文件不受影响。
