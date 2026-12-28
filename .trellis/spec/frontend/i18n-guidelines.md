# 界面多语言

> 2026-12-04 起。支持简体中文和英文，只覆盖前端界面。后端写出的说明和管家回复暂时保持中文。全部界面文字已迁入词条，语言切换已开放。

## 语言状态（`shared/i18n/locale.ts`）

- 取值为 `"zh-CN" | "en"`。偏好多一个 `"system"`（跟随浏览器），存在 localStorage 的 `roomusic:locale` 键里，每台设备各记各的，读写都包在 try/catch 里。
- 跟随浏览器时只看首选语言 `navigator.languages[0]`：任何 `zh*`（包括 zh-TW）解析为 `zh-CN`，其他一律解析为 `en`。
- `LOCALE_SWITCH_ENABLED` 现在是 true：跟随浏览器按首选语言解析，头像菜单「外观」下的「语言」一行和「我的」页显示切换入口（`app/shell/locale-switch.tsx`：中、En、跟随浏览器三个图标，语言名用它自己的文字写）。出问题时改回 false 即可回滚：跟随浏览器一律解析为 `zh-CN`，入口隐藏，显式存下的 `"en"` 仍然生效。
- 请求带界面语言：`shared/api/request.ts` 给 fetch、上传 XHR 和事件流请求都加 `X-ROOMusic-Locale`，后端按它选报错和说明的语言（见 `.trellis/spec/backend/i18n-contracts.md`）。
- 账号语言：已登录时 `features/auth/session/account-locale.ts` 注册 `setAccountLocaleSync`。切换语言时，先 `PUT /api/v1/auth/me/locale` 写入解析后的语言（失败不阻止切换），再整页重载；`auth/me` 的 `locale` 为 null 时补写一次当前语言。管家按账号语言写。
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
- 将来的时刻（下次重试、恢复时间）用 `formatUpcomingTime`：当天只写时分，第二天写“明天 10:20”，再往后写日期和时间。

## 英文写法

- 沿用[界面用语规范](./ui-copy-guidelines.md)的原则：常规软件用语，称呼用 you，句首大写（sentence case），说明和报错是完整句子、带句号，按钮和标签不带句号。
- 报错的写法是“发生了什么 + 怎么办”，例如 `Can't connect to the server. Check your network and try again.`。标题用 `Couldn't load` / `Couldn't save …`。
- 术语：管家 Steward、曲库 Library、整理 Curation、收件箱 Inbox、专辑 Album、艺人 Artist、曲目 Track、音乐目录 Music folder、扫描 Scan、撤销 Undo、重试 Retry。新术语出现时补到这里。

## 迁移进度检查

- `node scripts/check-untranslated.mjs [目录…] [--list]`：列出还剩下的中文字面量和写死的 `"zh-CN"`，不统计测试、`messages.ts(x)`、`decoders.ts`（解码报错只用于开发诊断）、注释、写在其他文件里的 `defineMessages` 的 `zh` 段，以及只给开发者看的 `throw new …Error`、`new …DecodeError(` 和 `console.*`。
- 例外写在 `scripts/untranslated-allowlist.txt` 里，每条注明原因，例如解码诊断、同时认中英文标点的正则、语言代码、后端写出的取值。
- `npm run lint` 会在 ESLint 之后运行这个脚本，全量必须输出 0，CI 也因此检查。新写界面文字一律放进词条；确实不是界面文字的，加进例外并写明原因。

## 测试

- Vitest 环境里偏好为空，`src/test/setup.ts` 把浏览器首选语言设成 `zh-CN`，所以是中文，现有中文断言不用动。
- 测英文时在 `beforeEach` 里调用 `applyLocale("en", "en")`，在 `afterEach` 里调用 `applyLocale("system", "zh-CN")`。参照 `shared/i18n/english.test.tsx`。
- 英文界面的浏览器检查在 `e2e/locale.spec.ts`：浏览器语言决定登录页语言与 `<html lang>`；头像菜单切换后整页重载、刷新保持、选跟随浏览器回到默认；英文界面在 375、768、1280 宽度与深浅两种配色下不横向溢出、axe 无严重问题。新增主要页面时把路径加进它的页面清单。
