# 后端多语言合同

后端给用户看的文字按两种语言给出：简体中文与英文。中文是基准，现有测试按中文断言。

## 语言从哪来

- **请求语言**：前端每个请求带 `X-ROOMusic-Locale: zh-CN|en`，取的是当前界面语言。`platform/httpserver` 的中间件用 `i18n.WithLocale` 把它写进请求 context，用 `i18n.FromContext(ctx)` 读取。缺省或不认识的值一律按 `zh-CN` 处理，所以第三方调用和测试照旧得到中文。
- **账号语言**：`users.locale`（迁移 0158，取值 NULL、`zh-CN` 或 `en`）。前端在切换语言时写入它；账号还没有语言时，首次加载补写一次当前界面语言。接口见 [identity-contracts](./identity-contracts.md)。
- **管家用账号语言**：前台和后台运行都用对话所属账号的语言（`RunParams.Locale`，NULL 时为 `zh-CN`），不用请求头。同一账号在不同设备上看到的管家语言相同。

## 包 `platform/i18n`

- `Text{Zh, En}`、`T(zh, en)`、`Tf(zhFormat, enFormat, args...)`：给用户看的文字一律这样构造，没有只写中文的入口。
- `Text.In(locale)`：英文为空时退回中文，`Stored` 读旧记录时依赖这一点。
- `Stored`：存库用的双语 JSON，形如 `{"zh-CN":"…","en":"…"}`。读取时兼容旧的纯字符串，旧值当作只有中文。
- `Error` / `NewError` / `WrapError`：在错误来源处带上双语文字，同时保留错误链。

## 各类文字

| 类别 | 做法 |
| --- | --- |
| 接口报错 | `operations.Invalid/NotFound/Conflict` 和 `httpserver.WriteError/WriteErrorDetails` 只接受 `i18n.Text`，写出时按请求语言选择。响应结构不变，`error.message` 仍是字符串 |
| 存库、多人可见的程序说明 | 写入时存两种语言，读取时按请求语言输出为原来的字符串字段。旧记录原样显示。例如：操作依据用 `origin.basis_i18n`，`basis` 保留中文；迁移 0159 给重做原因、搁置说明、模型暂停说明各加一个可空的英文列 |
| 专辑介绍与艺人简介 | `catalog` 从 `i18n.FromContext` 取首选语言，`en` 取英文，其余取中文。先取该语言内等级最高的正文，缺失才回退另一种。网页和 MCP 用请求头，管家用账号语言，Subsonic 认证后用 `i18n.WithLocale` 写入账号语言（NULL 取 `zh-CN`）。管理员按 `lang` 精确读取时不回退。模型只补开启整理账号所用语言 |
| 读取时生成的说明 | 直接按请求语言生成。例如：整理模型状态提示、备份不可用原因、扫描诊断 |
| 管家方案卡、工具标签、后台会话标题 | 只属于一个账号，按运行语言（账号语言）以单一语言生成后存库，读取时原样返回。工具调用的 context 带有运行语言，生成预览时用 `i18n.FromContext(ctx)` |
| 管家模型写的文字 | 提示词主体保持中文。账号语言为英文时，主对话追加 `englishReplyRule`，审查理由和摘要的语言换成英文（`steward/runtime/language.go`）。中文提示词逐字不变，`ReviewPolicyVersion` 不因语言而变 |
| 给模型看的文字 | 工具说明、参数说明、给模型的工具报错都保持中文，取 `Text.Zh` |
| 日志 | 中文，取 `.Zh` |

## 新增文字时

- 新报错直接写 `i18n.T("中文", "English")`。带参数的用 `i18n.Tf`，中英两个模板的参数顺序要一致，必要时用 `%[n]` 指定。
- 英文按 `.trellis/spec/frontend/ui-copy-guidelines.md` 和 `i18n-guidelines.md` 的术语来写，与前端同义词条保持一致。
- 新的存库说明如果其他账号也会看到，存两种语言；只给某个账号看的，按该账号的语言写。
