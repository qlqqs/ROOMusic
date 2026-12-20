# 12-20 扫描报告修复

## 来源与授权

- 来源：2026-12-20 全项目只读扫描。基线为 main f27c0fcc，8 路领域审查加静态分析；报告与明细只留在主仓库 temp/，不入库。
- qlqq 用选择框定了四项，见下方决定清单 D1–D4。随后授权：“接下来你自己做决策直到完成修复”，D5 起由主代理自定。
- 子代理：Orca 启动的 Claude Opus 5.5（claude-opus-5-5），思考强度 high。同时最多 3 个。

## 范围

做：

- 报告里的运行时缺陷（13 项）；
- 中、低级安全问题；
- 低级的性能、资源、锁问题；
- 静态检查报出的误导写法和死代码；
- 代码与规范、文档不一致的地方。

不做（结构重构，另立任务）：

- 依赖门禁改规则化、表归属门禁；
- app 业务代码迁出、测试迁回所属包；
- 规则与枚举单一来源（含艺人分隔符四套、前端枚举）；
- Writer 与 context 模式改为显式参数；
- 管家 24 个重叠操作的取舍；
- 首屏除 router.tsx:45 以外的拆块（成员页管理员区块、steward 入口、文案分语言）；
- 规范文件拆分；
- CI 增加 staticcheck、govulncheck、shellcheck。

## 决定清单

| 编号 | 决定 | 依据 |
|---|---|---|
| D1 | 范围：能修的全修，不含结构重构 | qlqq 选择框 |
| D2 | 本人改密、管理员重置密码时，作废该账号全部 Subsonic API 密钥和管家访问令牌 | qlqq 选择框（推荐项）；代价是客户端要重配 |
| D3 | 删除 library/stewardtools 里的专用 add_library_root、add_root_exclusion；管家只用需确认、路径由用户填的接口工具 | qlqq 选择框（推荐项） |
| D4 | 出站公网判断放行 198.18.0.0/15（fake-ip） | qlqq 选择框（推荐项） |
| D5 | 不加 frame-ancestors / X-Frame-Options，在安全相关规范里写明这是接受的风险 | 会话 Cookie 为 SameSite=Lax：跨站嵌入本来就拿不到会话，能嵌入的只有同站页面（同机其他端口，如 Organizr）。攻击需要同站恶意页面，还要诱导点击。加上的话，同站面板嵌入失效。飞牛桌面用 url 类型新开页面，不受影响 |
| D6 | 保留 SHA-256 旧哈希校验 | 删掉只省约 10 行。正式版之前建、此后没改过密码的账号会无法登录，确认这一点又要读生产库 |
| D7 | 删除旧直出接口：GET /api/v1/tracks/{id}/playback、GET/HEAD /api/v1/tracks/{id}/audio、POST /api/v1/me/plays，以及 playback-contracts.md 对应合同 | 规范 11-09 写明“下一版删除”，已过多个版本，新前端不调用。playback/stewardtools 用的服务层 Prepare 若仍有用就保留 |
| D8 | 删除前端旧队列导入 legacy-import.ts | 只服务升级时仍开着的旧标签页，sessionStorage 关页即失，已过一个多月 |
| D9 | 保留 v1 兼容字段 group_title（固定为 null） | 约 190 份接口样本含此键，删除收益为零、改动面大，还可能影响第三方读取 |
| D10 | 保留 V0 smoke 工具，只清 deploy/smoke/compose.yaml 里后端已不读的变量 | scripts/real-library-smoke*.sh 与 real-library-smoke-contracts.md 仍引用，属在用工具 |
| D11 | 网页上传备份仍由内置超级用户执行 pg_restore，在备份规范写明“管理员等同主机所有者” | 改为非超级用户角色要迁移已安装实例，属结构改动；管理员本来就能登记任意目录、配置插件和模型 |
| D12 | 写入文件标签工具在管家模式、MCP 下维持免确认 | 写入内容是曲库已有元数据，不是模型自由文本。参考“管家模式别无谓转人工” |
| D13 | MCP 只读令牌可看本人成员页面、退出时取消该用户所有设备上的管家运行：都维持规范现状 | 属设计取舍，不是缺陷 |
| D14 | 启用 Dependabot：github-actions、gomod、npm、docker 每周一次，按生态分组；Actions 改为固定 SHA 加版本注释 | 原生、无需装应用；配置推上 GitHub 才生效，推送仍由 qlqq 决定 |
| D15 | 飞牛启动超时的改法：后端在迁移前先监听，启动期 /readyz 回 503、其他请求回 503 与说明页；飞牛脚本只等端口能响应，status 看端口能否响应 | 杀进程会让大库升级永远完不成；Docker 与飞牛共用一套语义 |
| D16 | 开发、测试、两容器部署共用的钉死 PostgreSQL 镜像（现为 18.1）升到 18.x 最新小版本；smoke compose 的浮动标签也改用它 | 同一大版本的小版本升级不需要转储，两容器生产下次部署时自动换。下一版说明里写一句 |
| D17 | 三处不带范围的 invalidateQueries()（介绍、封面、通用撤销按钮）不改 | 前端规范里没有禁止整体失效的条文。代码注释写明是有意整体刷新：专辑页、列表封面、Subsonic 读到的都要换，撤销按钮可能撤掉任何一种操作。逐类列键容易漏页面 |
| D18 | 前端删除旧队列导入（D8）后，服务端播放区协议的 import 命令一并删除，交给 scan-fix-playback | 没有别的调用方；删掉才不留死协议 |
| D19 | import 命令连带的结果字段 imported、事件 queue_restored 及其样本一起删；zones.imported_at 列由数据库子任务的新迁移删除，数据库子任务在播放子任务合入后再开工 | 只为 import 服务，留着是死协议和死列；迁移只归数据库子任务，先删代码再删列，各分支单独都能通过测试 |
| D20 | 前端工具名表保留 add_library_root、add_root_exclusion 两个旧工具的中文名，只用来显示旧对话里的调用；偏离前端 PRD“随 D3 一并删掉” | 旧会话记录里仍有这两个调用，删掉名称后会露出英文工具名 |
| D21 | 模型日额度预留按尚未占用的并发槽位均分；只剩一项时它也只拿余量的 1/并发数，不改成按待领取项数取小 | 只在接近日上限时生效，后果是这一项延到次日，与额度用完时相同；按待领取项数算，每次请求要多查一次库 |
| D22 | 命令行 `roomusic reset-password` 同样作废该账号的 Subsonic API 密钥和管家访问令牌（D2 的延伸），完成提示里写明 | 命令行重置是账号被盗、密码被改后夺回控制权的路径；不作废的话，攻击者建的密钥和令牌仍有效。t+s 用的密码副本已由数据库触发器在任何改密时删除，不受影响 |
| D23 | 删除 `curation/stewardtools.AutoCorrectRelease` 及只测它的 `TestPostgreSQLCurationToolsAutoCorrectRelease` | 生产代码已不注册这个工具（模型直接写值的旧做法，ADR 0010 后改为带出处的修正），只剩测试调用；并入 curation-values 测试代理的任务 |
| D24 | R10 片段核对的边界字符取“除中日韩以外的字母和数字”，比 PRD 写的“拉丁字母和数字”宽 | 西里尔、希腊等文字同样用空格分词；原别名分支对它们已要求边界，按 PRD 字面会放宽别名分支；拉丁字母与中日韩字符的结果两者相同 |
| D25 | 会话结束时前端只在本地中止上传并清空队列，不再请求服务端取消批次，未完成的批次由服务端闲置 24 小时后的过期清理收尾 | 会话结束时 Cookie 已失效，原来卸载时发的取消请求多半是 401，本来就不起作用；残留批次不挡新批次，可用空间按磁盘实际剩余计算 |
| D26 | R9 的核对行改写挪进 `catalog_refresh_attention`（curation-values 新增迁移 0192），删掉 Go 里的 `CarryCorrectionReviews`；数据库子任务的迁移顺延为 0193，等 curation-values 合入后再开工（迁移必须连续） | 测试代理复现：整轮替换让识别证据变化时，写入事务里读到的是未刷新的旧关注项，识别结束后问题又被打开；关注项刷新都经过这个函数，规则只放一处 |

子任务执行中新出现的取舍，由主代理决定后追加到本表。

## 子任务

| 子任务 | 内容 | 执行 |
|---|---|---|
| scan-fix-model-runtime | 修正批次 400 拆单项（R1）、修正请求短重试（R8）、额度、输出上限、冷却、探测锁 | Opus 实现 → Opus 测试 |
| scan-fix-curation-values | 已核实值不回退（R9）、片段核对词边界（R10）、重做搁置、staticcheck、死代码、契约文档 | 同上 |
| scan-fix-library-scan | 写回基线并发读删（R2）、流派平方级（R12a）、安全打开、同名歌词、TagLib 缓存与上限 | 同上 |
| scan-fix-playback | PTP 网卡变化（R6）、封面并发（R12b）、NTP 锁外重建、音频流收尾、卷积缓冲、漂移检查点、旧直出接口（D7） | 同上 |
| scan-fix-identity-security | Subsonic 限流（R7）、作废密钥令牌（D2）、目录工具（D3）、fake-ip（D4）、计时差、退出错误、代理密码、D5/D11 文档 | 同上 |
| scan-fix-database | 内置库锁表（R5）、操作记录查询（R13a）、艺人网页入队（R13b）、缺失索引迁移、锁内 IO 与重复聚合 | 同上 |
| scan-fix-deploy | PUID≠0 降权（R3）、先监听后迁移（R4/D15）、供应链（D14）、Compose 变量、脚本与文档 | 同上 |
| scan-fix-frontend | 拖动 seek、上传竞态、队列抽屉、流式渲染、首屏一行、toast、链接、查询失效、D8，以及后端改动对应的界面 | 主代理实现 → Opus 测试 |

## 跨子任务验收

- 每个子任务的验收项都满足，子代理报告的验证命令真实运行且通过，或如实记录失败原因。
- 合入集成分支前：`go build ./...`，依赖门禁 `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`，改动包单测。
- 新迁移：诊断、inbox 四个报告、newer-version 三处样本的迁移号同步，rollbackFixtures 补齐。
- 动了接口样本就跑前端契约测试，改了前端就跑 typecheck。
- 规范与代码一致：行为改了的，同步改 .trellis/spec 和 docs。
- 全部合入集成分支后，推任务分支跑一次远程 CI 全量；绿了再交 qlqq 决定合入 main 与推送。
- 不跑本地全量测试。
