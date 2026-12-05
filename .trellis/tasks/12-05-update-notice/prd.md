# 新版本提示

## 目标

管理员不用去 GitHub 看，也能知道有新版本可以升级。

## 已确认的决定（2026-12-05，qlqq 用选择框定）

- 版本来源：直接查 GitHub Releases（`api.github.com/repos/qlqqs/ROOMusic/releases/latest`），不经 roomusic.org，也不搭匿名统计心跳。
- 提示位置：侧栏品牌行的版本号（`frontend/src/app/shell/brand.tsx:24` `VersionTag`，只有管理员可见）右上角加一个金色小圆点；关于页显示新版本号并链接到更新说明。
- 默认开启，管理员可在设置里关闭；部署时可用环境变量预先关闭。
- 圆点一直显示到升级，不记“已读”。

规划决定路线：人工选择。qlqq 看过规划摘要与交互稿（`update-notice-b7d2.html`）后，于 2026-12-05 在选择框中选定“一直显示到升级”并同意按规划实现。

## 现状（代码依据）

- 构建版本：`backend/internal/platform/buildinfo/buildinfo.go`，开发构建没有版本号；`GET /api/v1/system/version`（`backend/internal/backup/httpapi/handlers.go:32`）只对管理员开放。
- 项目地址常量 `buildinfo.ProjectURL = https://github.com/qlqqs/ROOMusic`。
- 出站必须走 `platform/egress` 客户端（ADR 0005 第 5 节），全局代理对它生效（`outbound-proxy-contracts.md`），国内可经代理访问 GitHub。
- 可照着做的先例：匿名统计（ADR 0008、`internal/insights`、迁移 0073 单行表、`ROOMUSIC_INSIGHTS_DISABLED`、上游模拟服务）。
- 关于页：`frontend/src/features/insights/components/about-settings.tsx`，管理员看到版本与 commit，“项目”组里有“更新说明”一行。

## 需求

- R1 有版本号的构建（CI 和本地带版本的构建）在启动后检查一次，之后每 24 小时检查一次；开发构建不检查。
- R2 只请求 GitHub 的“最新正式版”接口，不带任何实例信息（不带实例 ID、曲库数字、账号）；`User-Agent: ROOMusic/<版本>`。
- R3 最新版本号比当前版本号新（按语义化版本比较；当前是预发布版时，同号正式版也算新）才算“有新版本”。
- R4 结果保存在数据库，重启后仍能显示；检查失败时保留上一次成功的结果，记下错误类别，下一轮再试，不额外重试。
- R5 管理员在侧栏版本号右上角看到金色小圆点；版本号的读屏名改为“版本 0.8.13，有新版本 0.8.14，关于”。成员看不到。
- R6 关于页版本号下方显示“有新版本 0.8.14”，链接到该版本的 GitHub Release 页面（新标签页）。
- R7 关于页有“检查新版本”开关（管理员）；关闭后不再出站，已有的提示消失。
- R8 环境变量 `ROOMUSIC_UPDATE_CHECK_DISABLED=true` 强制关闭，界面开关显示为由部署配置关闭、不能改。
- R9 补 ADR（新增出站目的地 `api.github.com`）、部署说明和 compose 变量。

## 验收标准

- [ ] 模拟服务返回更高版本时，接口返回 `update_available=true`、最新版本号与 Release 地址；返回同版本或更低版本时为 false。
- [ ] 开发构建不发请求；`ROOMUSIC_UPDATE_CHECK_DISABLED=true` 不发请求，PUT 开关返回 409。
- [ ] 关闭开关后不再发请求，接口不再报告新版本。
- [ ] 失败时记录错误类别并保留上次成功结果。
- [ ] 管理员侧栏版本号右上角出现小圆点，读屏名含新版本号；成员没有版本号也没有圆点。
- [ ] 关于页显示新版本链接与开关；部署关闭时开关禁用并说明原因。
- [ ] 改动包单测、依赖门禁、前端改动文件的单测与 typecheck 通过。

## 不做

- 不做自动升级、不在界面里执行升级命令。
- 不在界面里展示更新说明全文（链接到 GitHub）。
- 不给成员提示，不做登录后弹出提示。
- 不经 roomusic.org 中转（以后国内访问成问题再说）。
- 不检查预发布版本。
