# 管家运行时合同：测试与验证

> 从[管家运行时合同（C2–C10：对话、MCP、治理、审查、联网与后台运行）](./steward-runtime-contracts.md)拆出，章节编号不变。

## 12. 测试与验证

C5 的独立测试交接（实现阶段不新增测试）：
- Registry read/personal 成功、未获后端许可的 shared 不执行；MCP 只读令牌隐藏并拒绝 personal 写入，读写令牌可执行。
- 三个新工具包：公开服务成功路径、跨用户与不存在对象、revision_conflict、需要开始播放时离线无副作用；离线暂停/停止/清空/模式/入队/非播放移除/移动/源分区转移与 REST 一致；没有渲染器，以及输出无流地址/输出会话标识。
- 写工具：存在但无 present 曲目的专辑返回 no_playable_tracks，不存在仍为 not_found；10,000 首入队时无内联 entries，数量正确、保留分区和当前曲目且小于 64 KiB；清空/移动/转移数量正确。
- 输入说明：runtime 模型结果与 MCP isError 内容均保留处理器写死的校验说明，其他错误码固定文案不变。
- context：长度/枚举/UUID/未知字段的 400，0053 up/down，用户隔离落库，继续请求带 context（包括 null）返回 invalid_request，合法继续保留原消息上下文；只有最新非空 context 的用户消息附加来源块，page/playback 均为空时存 NULL。
- 正确：去掉上下文后发消息再继续，原消息仍无上下文；基线：无请求体或 `{}` 继续只重放历史；错误：继续接受 context 并写回原消息。
- 正确：上下文标题含 `</roomusic-source>` 时转义后进入假模型请求；基线：旧消息无 context 时正文不变；错误：将原始标题直接拼到系统提示词。
  应使用 runtime 的来源包装，不把 context ID 当权限依据。


| 文件 | 需要数据库 | 覆盖 |
| --- | --- | --- |
| `steward/tool/registry_test.go` | 否 | 列表按身份过滤、每次调用重新鉴权；四种调用错误码；schema 子集的接受与拒绝；非法注册；截断后仍是合法 JSON |
| `platform/secret/secret_test.go` | 否 | 密钥文件生成（32 字节、0600）与加解密往返；绑定不符、篡改、密钥被替换统一得到 `ErrCannotOpen`；`LastFour`；密钥文件不存在时解密不创建文件 |
| `platform/egress/client_test.go` | 否 | `IsPublicIP` 的网段表；解析到私有地址与混合结果被拒绝；放行名单与不限策略；重定向后按实际目的地重新判断；重定向次数与协议限制 |
| `steward/provider/protocol_test.go` | 否 | 两种协议的文本、用量（有与无）、请求不含多余字段；单个与并行工具调用的分片与整块累积；Messages 思考块与工具结果往返；OpenAI 工具结果的线上格式；HTTP 与流内错误的分类及密钥隐藏；取消阻塞中的读取会释放连接；预设识别不发请求；探测的协议、模型列表与三种工具结论 |
| `steward/provider/regressions_test.go` | 否 | 输出上限字段按端点取 `max_tokens`/`max_completion_tokens`；两种协议截断在工具参数中间；超时分类 |
| `steward/runtime/run_test.go` | 否 | 多步工具调用的事件顺序与原始输出保留；工具错误变成结果并继续；步数与 token 上限、取消、模型错误后释放会话；流截断与输出上限；存储失败的各退出路径、会话忙时不发事件；不泄漏协程；来源标记只转义标记字符 |
| `steward/runtime/store_integration_test.go` | 是 | 设置按用户隔离与可选密钥；会话隔离与级联删除；占用的原子性与启动恢复；放行名单增删查；迁移 0051 升级与回退往返 |
| `steward/httpapi/handlers_integration_test.go` | 是 | 鉴权与成员开关；设置不泄露密钥、只存名字、用户隔离；会话归属与增删改查；未配置与会话忙返回 JSON 而不是 SSE；探测保存结果与放行名单生效；两种协议各跑一遍多步流并核对落库；取消结束正在进行的请求 |
| `steward/httpapi/regressions_integration_test.go` | 是 | 多轮历史；缺结果的历史补 `interrupted`；工具 panic 后以 `internal_error` 结束且会话可继续用；成员经放行名单对话与名单规范化；重定向不转发密钥；密钥不出现在任何列与日志；探测失败不改设置；设置变化清除探测结论与密钥；`PATCH` 标题与模型；运行中关闭成员开关收到 `done`；超时响应；凭据复查的各结果 |
| `catalog/stewardtools/tools_integration_test.go` | 是 | 12 个工具的最低身份、成员调用管理员工具被拒、输出不含绝对路径与歌词、`page_size` 51 被拒、`get_release` 跨介质分页；目标不存在返回 `not_found` |
| `library/stewardtools/tools_integration_test.go` | 是 | 3 个扫描工具的身份、输出不含根目录名称与路径、分页 |
| `operations/stewardtools/tools_integration_test.go` | 是 | `list_operations` 的身份、输出不含操作者与内部状态、分页 |
| `app/steward_samples_integration_test.go` | 是 | 用真实 handler 生成并比对 `api-samples/steward/` 的 30 份样本；样本不含临时目录、密钥、会话令牌；各样本套件互不清理对方的文件 |
| `app/routes_test.go`、`app/dependency_rules_test.go` | 否 | 16 条路由解析到登记的模式；[第 1 节](./steward-runtime-contracts.md#1-包与依赖方向)的依赖方向 |

模型端点一律用测试里的本地假服务，不调用真实模型。

运行方式（环境约定见 [docs/development-environment.md](../../../docs/development-environment.md)；命令按改动收窄到包与用例）：

```bash
# 不需要数据库的包，在 backend/ 下
mise exec -- go test ./internal/steward/tool/... ./internal/platform/secret/... ./internal/platform/egress/... ./internal/steward/provider/...
mise exec -- go test ./internal/steward/runtime/... -run 'TestRun|TestSourceWrapper'
mise exec -- go test ./internal/app/... -run 'TestRoutesResolveToRegisteredPatterns|TestPackageDependencyDirections'

# 需要数据库的用例：脚本起一个隔离的 PostgreSQL（Compose 项目名 roomusic-compose-test-<随机>），结束后清理
ROOMUSIC_TEST_RUN='TestPostgreSQLSteward' ./scripts/test-integration.sh
ROOMUSIC_TEST_RUN='TestPostgreSQLStewardHTTP' ./scripts/test-integration.sh        # 只跑接口
ROOMUSIC_TEST_RUN='TestPostgreSQLStewardAPIResponseSamples' ROOMUSIC_UPDATE_API_SAMPLES=1 ./scripts/test-integration.sh   # 有意改合同后重写样本
```

没有设置 `ROOMUSIC_TEST_DATABASE_URL` 时需要数据库的用例会跳过，跳过不算通过。
