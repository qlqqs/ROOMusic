# 社群入口与整理问题模板

## 目标

让用户能从应用、README 和 GitHub 找到官方社群，并用合适的模板报告整理问题。
社群方案（2026-12-06）：GitHub 是唯一留底的地方；中文聊天用 QQ 群；英文用 Discord、Telegram 只开广播频道，这两个都还没建。

## 已知现状

- `.github/ISSUE_TEMPLATE/` 已有“问题反馈”（`bug_report.yml`）、“功能建议”（`feature_request.yml`）和 `config.yml`（讨论区链接），都只有中文。
- 关于页的反馈链接预填 `template=bug_report.yml&version=...`（`frontend/src/features/insights/components/project-links.ts`），所以 `bug_report.yml` 的文件名和 `version` 字段 id 不能改。
- 关于页（`frontend/src/features/insights/components/about-settings.tsx`）现在有“项目”“版本更新”“反馈”三组，链接由实例公布的源代码地址推出。
- README 顶部导航和“参与开发”一节已有讨论区链接，没有聊天群。

## 需求

### R1 Issue 模板

- 新增“整理结果不对”模板：版本、哪张专辑、哪里不对（现在显示什么、应该是什么）、依据链接、专辑文件列表、原始标签、整理设置；写明不要上传音频文件。
- 三个模板都改成中英双语（名称、说明、字段名、提示都带英文）。
- `config.yml` 的讨论区链接改双语。

### R2 关于页社群入口

- 设置 › 关于 新增“社群”分组，所有成员可见，所有界面语言都显示全部入口。
- 行：QQ 群 1126177897（整行复制群号；浏览器不能复制时只显示群号）、GitHub 讨论区（新标签页打开）。
- 不放 QQ 加群分享链接：链接参数里带着分享人的个人 QQ 号，公开后会泄露（2026-12-06 qlqq 改选“只放群号，点击复制”）。
- 入口固定指向官方社群，不随 `ROOMUSIC_SOURCE_URL`（改版仓库）变化。
- 中英文词条都要有。

### R3 README

- `README.md`、`README.en.md` 新增“社群 / Community”一节（QQ 群号、讨论区、报告问题），顶部导航加入口。

## 验收

- 三个模板 YAML 合法、字段 id 唯一；`bug_report.yml` 的文件名和 `version` 字段 id 不变。
- 关于页在中文、英文界面都显示社群分组，QQ 群这一行点击复制群号，讨论区在新标签页打开。
- 改动涉及的前端单测与 `npm run typecheck` 通过。
- 合入前给 qlqq 看关于页截图（浅色、深色、窄屏）。

## 不做

- Discord、Telegram 入口（还没建，建好后再加）。
- 官网页脚、更新说明模板里的社群链接（另起）。

## 规划决策记录

- 路线：人工选择。选择人：qlqq，经 2026-12-06 的选择框确定：显示范围（所有语言显示全部入口）、QQ 群行为（先选打开加群链接，发现链接带个人 QQ 号后改为只放群号、点击复制）、模板双语、建轻量任务；README 是追加的要求。
- 属于轻量任务，只写 prd.md。2026-12-06 qlqq 在选择框中批准最终范围。
