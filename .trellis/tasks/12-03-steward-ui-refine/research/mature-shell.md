# 成熟方案：助手外壳、会话列表与输入区（2026-12-03 查阅）

- GitHub Copilot（网页）：顶栏图标打开浮层，不跳页；箭头或 More → “In immersive chat” 进整页；等回复时可最小化接着浏览。https://github.blog/changelog/2026-08-10-copilot-on-web-expands-conversation-controls/
- Notion Agent：窗顶切换 Sidebar / Floating；历史在时钟图标 “Search for a previous chat”；未读是蓝点。https://www.notion.com/help/notion-agent
- Rovo：侧栏与全页两种视图；历史行有已读/未读与进度转圈（2026-06）。https://support.atlassian.com/rovo/docs/accessing-chat/
- Linear Agent：多个聊天在 toolbar 上成标签，标出未读与工作中；历史按 Today / Last week / 4 weeks ago / Older。https://linear.app/docs/linear-agent
- Open WebUI：侧栏 245px，可拖 220–480px、方向键每次 10px；空对话是问候＋输入框，下方 Recent（黄点待审批、转圈进行中、蓝点未读）与 Suggested。https://github.com/open-webui/open-webui
- VS Code 聊天会话：分组 Pinned / Today / Yesterday / Last 7 days / Older；行状态 “Working...” / “Attention needed” / “Failed”，蓝点未读；输入框底部是 Agent、模型、Permissions；运行中发送键下拉 “Steer with Message / Add to Queue / Stop and Send”。https://code.visualstudio.com/docs/agents/run/chat-view
- Claude Code、Devin：要人处理的单独成组放最前（“Waiting on you”），行上写具体在等什么（“Approve playbook”“Awaiting instructions”）。https://code.claude.com/docs/en/agent-view ；https://docs.devin.ai/release-notes/2026
- 上下文：GitHub 自动附带当前页；VS Code 2025-06 去掉“眼睛”开关，改成建议上下文。
- 空状态：Slack 建议最多 4 条；Notion 按所在页面列动作；未接模型时 Zed、Open WebUI 给一张引导卡并说明原因。

借鉴到本任务：卡片里翻历史（R8）、按页面给建议（R9）、等你处理的置顶（R7）、状态用记号（R10）、可拖宽（R8）。不照搬：盖住页面的最大化浮层、按时段轮换的问候、“AI 可能出错”免责句。
