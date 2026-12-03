# 成熟方案：干活过程、来源与用量（2026-12-03 查阅）

- Cursor：读文件、搜索折进 “Explored N tools”，整轮结束折进 “Worked for Ns”；改文件、跑命令始终单独一行；等批准写 “Approval required”。https://cursor.com/changelog/3-4
- Codex CLI 0.169：“Collapse turn details” 把做完的活动折在各条提问下面，答案保持可见。https://developers.openai.com/codex/changelog
- Claude 桌面版：步骤收在状态行后；等用户写 “Needs your input”；2 分钟没输出写 “Nothing new from Claude for 2 minutes”；用户停止的工具调用不显示成失败。https://claude.com/docs/cowork/changelog
- Vercel AI Elements：Chain of Thought 每步图标加 1px 竖线、状态只靠文字深浅；Tool 七种状态；Reasoning 结束 1 秒后收起成 “Thought for N seconds”；Sources 写 “Used N sources”；Inline Citation 是 “hostname +N” 徽章；Context 是 20px 圆环加百分比，悬停卡里有已用/总量与输入、输出、推理、缓存四行。https://elements.ai-sdk.dev/components/context
- assistant-ui ToolGroup：连续调用收成 “N tool calls”，失败显示数量。https://www.assistant-ui.com/docs/ui/tool-group
- ChatGPT：来源从 “Sources” 按钮打开，悬停预览；引用放段末。https://help.openai.com/en/articles/9237897-chatgpt-search
- ChatGPT Apps SDK：回答里的卡片最多 2 个动作、元数据最多 3 行，卡片后的文字不复述卡片内容。https://developers.openai.com/apps-sdk/concepts/ui-guidelines

借鉴到本任务：中间的话进过程、改动单独露出（R4）；来源收成小标签与“+N”（R5）；上下文用圆环（R5、R6）。不照搬：彩色状态徽章、JSON 参数块、密度设置、来源可信度盾牌。
