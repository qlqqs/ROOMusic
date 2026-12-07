# 执行

1. 建工作目录 qlqqs/steward-access-complete（基线 main 53b399cf）。
2. 并行派两个实现代理（Codex gpt-6.2-astra high），文件不重叠：
   - A：backend/internal/steward/apitools/**、backend/internal/app/steward_api_coverage_test.go（只改断言语义）、steward 工具注册处如需。
   - B：backend/internal/platform/diagnostics/**、backend/internal/app/app.go 与 steward_diagnosis.go、备份排除 logs/ 所在文件。
3. 主代理：前端工具标签、调查提示词与 diagnostics 技能、ADR 0005、规范。
4. 测试代理（另派）按 PRD 验收各条写测试。
5. 合入门禁：go build、TestPackageDependencyDirections、改动包整包单测、TestStewardAPIRouteCoverage、前端 typecheck 与相关测试。

## 结构整理（实现与测试之后，独立审查代理）

用户要求代码在多次调整权限边界后仍清晰、可维护、可读、模块化。审查代理通读管家的整个权限面（steward/tool、steward/apitools、platform/diagnostics 及 stewardtools、steward/reports 的脱敏、app 接线），只看结构：
1. 模块边界与依赖方向：规则在 diagnostics，适配在 stewardtools，接口在 apitools，接线在 app。
2. 规则唯一：拒读、凭据屏蔽、公开脱敏各只有一处定义。
3. 工具不重叠：旧的专用诊断工具与新的通用工具是否重复，重复的删。
4. 文件与函数的大小、命名、只转发的包装、死代码、兼容层。
5. 规则用数据表达，常量命名集中。
输出问题清单，主代理审后派修。
