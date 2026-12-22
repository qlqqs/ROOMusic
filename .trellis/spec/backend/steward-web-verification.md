# 管家联网合同：验证

> 从[管家联网合同](./steward-web-contracts.md)拆出，章节编号不变。

## 6. 必需测试与当前验证

测试代理应使用本地假服务和合成设置覆盖：

1. 0056 up/down 结构往返、默认值、密钥约束、旧探测补字段与回退；不修改旧迁移。
2. 搜索密钥省略/null/空串/重填、恢复后解密失败、用户与用途绑定、并发合并、响应及日志不含明文。
3. native 三态与 overrides 优先级；探测/模型变化后能力失效；搜索设置不清除模型设置。
4. 管理员/成员/放行名单的 SearXNG 保存与调用；403、Tavily 401/432/433/429/434、空 results、超大和非法 JSON。
5. Available 的聊天/MCP 列表与调用一致；设置变更后不能调用已失效工具；ctx 取消传递。
6. fetch_page 的私网和混合 DNS、DNS 重绑定、重定向到私网、userinfo、端口/URL 长度、五/六跳、20 秒、类型、gzip 解压上限、字符集、UTF-8 截断、HTML 排除块与空白。
7. MusicBrainz 全 Service 共用最小间隔 1.1 秒的请求许可、排队取消与十秒超限（注入时钟）、503 按来源短重试用尽后才失败；MBID/include 校验与字段裁剪。
8. Cover Art Archive 的 404 得空列表、清单 307 到官方 index.json、禁止跳图片/其他域名、不下载图片、四个字段的映射、清单请求经过限速器；User-Agent 与头部无用户/实例信息。
9. 外部内容的 Untrusted 与既有来源标记，日志不得包含查询词、查询串、正文、密钥；64 KiB 注册表截断。

本阶段按授权不新增或修改测试/testdata、不连接数据库或容器、不请求真实外部服务。
执行了指定 build、vet、steward 单元测试命令；因 x/net 源码与 go.sum 未在本机缓存且禁止联网下载，
build/vet 与 web/httpapi 测试加载受阻。egress、provider、secret、token、tool 的无数据库测试通过；mcp 现有测试均需数据库，本次均跳过。
runtime 的 `TestRunC5ModelToolsContainReadAndPersonalOnly` 失败：断言不允许 shared，而 C6 既有代码已把 shared 发给模型；未修改该测试。
数据库测试在未设置 ROOMUSIC_TEST_DATABASE_URL 时跳过，不视为验证通过。

后端乙测试代理另需覆盖：

1. Responses 文本、多个函数调用、arguments 分片与 output_item.done、函数结果的 call_id、强制 submit_review、用量未知/缓存/推理明细不重复计数。
2. Messages 搜索初始输入/分片输入、跨 pause_turn 关联查询、错误块、citations_delta、多轮加密内容及思考签名原样回传。
3. 原始块落库/读取/同协议同端点同模型重放没有重复文字与调用；协议、端点或模型改变不泄漏块；详情不泄漏加密字段。
4. search/citations 的顶层字段、step、空数组、HTTP(S) 过滤和去重；缺失 Responses 查询/标题、多 queries、open_page/find_in_page。
5. native 来源与 supported 的双重门禁；none/unknown/unsupported 不加工具；已存 native 修改其他字段；覆盖优先、模型和端点失效。
6. 预设失败后的候选顺序、Responses 工具探测通过选 responses、出错或没调用工具回退 openai、Responses 可用但搜索失败、Messages 能力缺失/真假；不因普通 400 推断 unsupported。
7. pause_turn 连续 24 步、token 限制、取消和 continue；无未确认写入；审查请求无搜索和主历史，意外 search/citations 事件拒绝。
8. 0056 up/down 往返及恢复旧协议 CHECK、清理 Responses 探测失败条目；日志与公开解析错误没有搜索或加密内容。
9. Responses 顶层 error/response.failed、流中断、未完成输出项、非法参数、max_output_tokens；现有三种协议回归。

后端乙本轮验证：指定 build/vet 已通过；provider 单元测试通过，runtime 仅既有
TestRunC5ModelToolsContainReadAndPersonalOnly 失败。未新增/修改测试或 testdata，未请求真实服务；
未设置 ROOMUSIC_TEST_DATABASE_URL，数据库测试跳过，迁移与持久化往返尚未验证。

## 文档核对（2026-11-16）

- [SearXNG API](https://docs.searxng.org/dev/search_api.html) 与
  [搜索设置](https://docs.searxng.org/admin/settings/settings_search.html)：确认 GET/search、q、format=json、未启用格式返回 403。
  另核对[主结果类型](https://docs.searxng.org/dev/result_types/main/mainresult.html)，确认 title/url/content 字段。
- [Tavily Search](https://docs.tavily.com/documentation/api-reference/endpoint/search)：确认 Bearer、POST、results 与 432/433；
  另外列出 434（Flex tier capacity exceeded），归为暂不可访问；本工具不启用 flex 请求参数。
  [额度文档](https://docs.tavily.com/documentation/api-credits)已读取，但未从页面正文确认“每月 1000”数字；实现不依赖免费额度。
- [MusicBrainz API](https://musicbrainz.org/doc/MusicBrainz_API) 与
  [限速](https://musicbrainz.org/doc/MusicBrainz_API/Rate_Limiting)：确认 JSON、inc、MBID、每秒请求规则、503 与有联系地址的 User-Agent。
- [Cover Art Archive API](https://musicbrainz.org/doc/Cover_Art_Archive/API)：清单本身也可 307 到 index.json，
  与调研只提图片跳转有差异；因此增加限定官方目标的清单跳转处理。

### 后端乙文档核对（2026-11-16）

- Anthropic [搜索指南](https://platform.claude.com/docs/en/agents-and-tools/tool-use/web-search-tool)在本环境返回 403，
  改核对[官方 SDK 类型目录](https://github.com/anthropics/anthropic-sdk-python/tree/main/src/anthropic/types)：
  web_search_tool_20250305_param.py、20260209/20260318 版本、server_tool_use_block.py、web_search_tool_result_block.py、
  web_search_result_block.py、web_search_tool_result_error.py、citations_delta.py、citations_web_search_result_location.py、
  message.py、usage.py、model_info.py、model_capabilities.py、server_tools_capability.py。
  三个版本字符串均存在；本实现选基础版 20250305。message.py 明确 pause_turn 应原样回传继续。
  能力字段仅表示至少支持一个工具版本，不能证明指定版本或组织权限已获准；这些仍需真实端点验收。
- OpenAI [Responses 创建接口](https://developers.openai.com/api/reference/resources/responses/methods/create)、
  [流式指南](https://developers.openai.com/api/docs/guides/streaming-responses)、
  [搜索指南](https://developers.openai.com/api/docs/guides/tools-web-search)、
  [函数调用指南](https://developers.openai.com/api/docs/guides/function-calling)可读取；并核对
  [官方 SDK Responses 类型](https://github.com/openai/openai-python/tree/main/src/openai/types/responses)：
  response_create_params、response_function_tool_call、response_function_web_search、response_output_item_done_event、
  response_output_text、response_usage、response_reasoning_item、tool_choice_function_param、response_input_item_param、response_error_event。
  确认具名 tool_choice 与 Chat Completions 的嵌套 function 形状不同；完成输出项携带最终加密内容。
- 对设计的细化：Responses 使用 store:false 与加密推理 include 实现本地历史重放；先测基础 Responses，再测搜索，
  区分“不支持接口”与“接口可用但搜索失败”；来源 title/query 缺失时保留线上字段但值为空。
  设计的 HTTP 200 搜索错误继续作为失败条目，线上 error_code 严格使用 wire-shapes 补充的 search_failed。
  与 wire-shapes.md 的字段、枚举和空数组约定无偏差。

### C8 审查修复验证（2026-11-16）

本轮修复 F1–F10，未改测试、迁移、前端或 wire-shapes.md，未启动容器。
在 backend/ 执行以下命令，均额外设置 GOPROXY=off、GOSUMDB=off 禁止依赖联网下载：

- `mise exec -- go build ./...`：通过。
- `mise exec -- go vet ./internal/steward/...`：通过。
- `env -u ROOMUSIC_TEST_DATABASE_URL mise exec -- go test ./internal/steward/provider/... ./internal/steward/web/... ./internal/steward/egress/... ./internal/steward/runtime/... ./internal/steward/httpapi/... -run 'C8|Egress|Public' -count=1`：失败。
  provider、web、egress 的筛选用例通过；runtime 只有 TestC8PauseTurnStepLimitAndReplay 失败：
  测试构造的回放归属没有 Model，却期待恢复已绑定模型的原始块，测试代理需补全同模型归属并覆盖模型变化。
  httpapi 命令成功退出，但数据库集成用例因未配置 ROOMUSIC_TEST_DATABASE_URL 跳过，不算通过。
  PublicOnly 收紧没有导致现有 web 用例失败，假服务仍通过替换 newClient 注入。

新增边界的专门测试由测试代理补充，本轮只执行授权的既有筛选测试。
