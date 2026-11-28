# 执行计划：列表交给管家

前置：steward-tool-parity 已合入 main。

1. 技能：新增 `backend/internal/steward/skills/admin-queues.md`（四个队列各一节、分批、依据、拿不准留给用户），`album-curation.md` 补一句指向它。
2. 前端（主代理）：一个共享的“交给管家”按钮组件（管家不可用时不渲染，列表空时停用带提示）：`preferBlankConversation()` → `saveDraft("new", 提示词)` → `setDockOpen(true)`，焦点在输入框末尾。放到元数据页分段右边、外部匹配“有冲突”标签、待认领、重复艺人列表头部。提示词带当前筛选。
3. 测试（另一代理）：四个入口的位置与提示词、不自动发出、不可用不显示、空列表停用；技能小节存在；运行时用脚本化假模型经 call_api 列出一个队列并出方案卡。

验证：前端 tsc、eslint、相关 vitest 与 e2e（issues、matches、claims、artist-candidates spec）；后端 `go test ./internal/steward/...`。
