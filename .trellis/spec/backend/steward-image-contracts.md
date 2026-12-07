# 管家图片附件与看图探测

- 管家设置的 `probe_result.vision` 接受 `yes`、`no`、`unknown`。测试连接使用选定协议与模型发送一张 8×8 纯红 PNG。正常结束且答出红色为 `yes`，正常结束但答错或上游明确拒绝图片输入为 `no`，暂时失败或未测试为 `unknown`。旧报告缺少该字段时，设置接口返回 `unknown`。换模型后须重新探测。
- `read_library_file` 的 `image` 对象含 `root_id`、根内相对 `path`、`source`（`folder` 或 `embedded`）、原始 `format`、`width`、`height`、原图 SHA-256 的前 32 个十六进制字符与 `attached`。只有对话使用当前已测试的模型和协议，且结果为 `yes` 时才附图。其他情况返回 `attached:false` 和 `note:"当前模型看不了图片"`。管理员缩略图接口 `GET /api/v1/library-roots/{id}/image?path=…` 与工具共用根内文件打开、排除和内嵌图解析规则。管理员经 `api_get` 读取此路由时，二进制响应只投影状态、内容类型和长度。向模型附图使用 `read_library_file`。
- 附件最长边 1024 像素，缩略图最长边 256 像素。保留透明度时返回 PNG，其余返回 JPEG。数据库、事件、摘要与重放只含文字。运行按调用 ID 暂存附件，只用于下一次主模型请求；重新加载历史后以“（已查看图片：路径）”表示原附件。MCP 和后台整理只接收工具的文字输出。
- Messages 将文字和图片块放入对应的 `tool_result.content` 数组。Responses 紧随对应的 `function_call_output` 追加带标签的用户图文消息。Chat Completions 在连续工具结果之后追加一条合并的用户图文消息。没有附件时沿用原协议编码。上下文预算在文字估算上逐张增加 1600 token。
