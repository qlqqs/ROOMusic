# 界面多语言

> 2026-12-04 起。首批支持简体中文和英文，只覆盖前端界面。后端写出的说明和管家回复暂时保持中文。迁移分批进行，全部迁完之前不开放切换。

## 语言状态（`shared/i18n/locale.ts`）

- 取值为 `"zh-CN" | "en"`。偏好多一个 `"system"`（跟随浏览器），存在 localStorage 的 `roomusic:locale` 键里，每台设备各记各的，读写都包在 try/catch 里。
- 跟随浏览器时只看首选语言 `navigator.languages[0]`：任何 `zh*`（包括 zh-TW）解析为 `zh-CN`，其他一律解析为 `en`。
- `LOCALE_SWITCH_ENABLED` 为 false 时（迁移完成前）：跟随浏览器一律解析为 `zh-CN`，不显示切换入口。显式存下的 `"en"` 仍然生效，供开发、截图和 e2e 使用。
- `index.html` 的内联脚本按同一规则在首屏前写好 `<html lang>`。脚本里的 `switchEnabled` 必须和常量同步，`i18n.test.ts` 会核对两者。
- 切换语言 = 写入偏好后整页重载（`setLocalePreference`）。所以模块级缓存的格式化器、Query 里已经拼好的文字不需要订阅语言变化。`applyLocale` 用于在测试里不重载就换语言。

## 词条（`defineMessages`）

- 词条按功能区放在 `messages.ts` 里，例如 `features/<x>/messages.ts`、`shared/ui/messages.ts`、`app/<页面>/messages.ts`。一个文件里同时写 `zh` 和 `en`，不要集中到一个大文件。
- 中文是基准，`en` 的类型由中文推出：缺键、多键、参数不同、字符串写成函数，都会让 typecheck 失败。
- 带变量的句子整句写成函数，例如 `albums: (n: number) => ...`。不要把一句话拆成几段分别翻译，英文语序不同。英文的单复数在函数里处理。需要嵌入链接或强调时，函数可以接收、返回 ReactNode；词条里要写 JSX 时文件改名为 `messages.tsx`。
- 组件里用 `useMessages(catalog)`；非组件代码（报错文案、格式化、工具名）用 `messagesFor(catalog)`，在调用时取，不在模块顶层取。
- 模块顶层的常量表（导航项、设置栏目、标签页）里的名字写成 getter：`get label() { return messagesFor(x).key; }`，取值时按当前语言，不在模块加载时定死。导出的文案常量改成函数（如 `passwordHint()`、`roleLabel(role)`、`queueFullText()`）。
- 按键取文字的模块级表（`Record<Kind, string>`、错误码覆盖表）改成 getter 对象：`{ get zone_offline() { return messagesFor(x).rejectionZoneOffline; } }`，调用处 `labels[key]` 与 `messages={table}` 不用改。
- 迁移时中文词条保持原文一字不改（包括还没按用语规范改写的旧说法），现有测试照旧按中文断言；改写中文另起任务。
- 拼接用的标点（顿号、逗号、分号、冒号、括号、书名号）用 `punct()`（`shared/i18n/punctuation.ts`）：`punct().list`、`punct().labelValue(a, b)`、`punct().paren(x)`、`punct().work(title)`；检查脚本也会报出代码里的全角标点。
- 几句提示拼在一起时用词条里的连接符（如 `sentenceJoin`：中文空串、英文一个空格），不要在代码里直接拼。
- 报错：`describeFailure` / `describeError` 按错误码给当前语言的文案；遇到未知错误码时显示后端原文（后端暂不翻译）。不是 ApiError 的错误一律用 `describeError`，不要在各处手写“未知错误”。

## 格式化

- 数字、字节、相对时间、口语时长都用 `shared/lib`（`formatCount`、`formatBytes`、`formatRelativeTime`、`formatSpokenDuration`），它们按当前语言输出。
- 需要自己建 Intl 对象时用 `perLocale((locale) => new Intl.X(locale, …))`，排序用 `textCollator()`，地区名用 `regionNames()`。不要写死 `"zh-CN"`。
- `formatDateTime` / `formatDate` 两种语言都写 `YYYY-MM-DD HH:mm`，不随语言变。

## 英文写法

- 沿用[界面用语规范](./ui-copy-guidelines.md)的原则：常规软件用语，称呼用 you，句首大写（sentence case），说明和报错是完整句子、带句号，按钮和标签不带句号。
- 报错的写法是“发生了什么 + 怎么办”，例如 `Can't connect to the server. Check your network and try again.`。标题用 `Couldn't load` / `Couldn't save …`。
- 术语：管家 Steward、曲库 Library、整理 Curation、收件箱 Inbox、专辑 Album、艺人 Artist、曲目 Track、音乐目录 Music folder、扫描 Scan、撤销 Undo、重试 Retry。新术语出现时补到这里。

## 迁移进度检查

- `node scripts/check-untranslated.mjs [目录…] [--list]`：列出还剩下的中文字面量和写死的 `"zh-CN"`，不统计测试、`messages.ts(x)`、`decoders.ts`（解码报错只用于开发诊断）、注释、写在其他文件里的 `defineMessages` 的 `zh` 段，以及只给开发者看的 `throw new …Error`、`new …DecodeError(` 和 `console.*`。
- 例外写在 `scripts/untranslated-allowlist.txt` 里，每条注明原因。目前的例外：`decode.ts` 的解码诊断，以及 `time.ts` 里只取数字部分的日期格式化。
- 每批收尾时，对本批目录运行这个脚本应输出 0。只有全量输出 0 之后，才能把 `LOCALE_SWITCH_ENABLED` 改成 true，并加上切换入口。

## 测试

- Vitest 环境里偏好为空、开关关闭，所以是中文，现有中文断言不用动。
- 测英文时在 `beforeEach` 里调用 `applyLocale("en", "en")`，在 `afterEach` 里调用 `applyLocale("system", "zh-CN")`。参照 `shared/i18n/english.test.tsx`。
