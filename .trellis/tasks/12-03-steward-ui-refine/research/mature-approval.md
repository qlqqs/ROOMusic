# 成熟方案：确认、改动审阅与自主程度（2026-12-03 查阅）

- Claude Code：Yes / Yes, and don't ask again for: <范围> / Yes, and switch to auto mode / No；提示框展示不全放行范围时只给一次性批准。https://code.claude.com/docs/en/permissions
- Codex：“Reason:”一行＋命令；Yes, proceed / Yes, and don't ask again for commands that start with … / No, and tell Codex what to do differently。自动审查有 Reviewing / Approved / Denied / Aborted / Timed out，被拒理由回给代理。https://learn.chatgpt.com/codex/sandboxing/auto-review
- VS Code Copilot：每处改动 Keep / Undo，工具确认 Allow Once ▾（In this Session / Always Allow）；“The reviewer can make mistakes.” https://code.visualstudio.com/docs/agents/run/approvals
- Shopify Sidekick：“Store changes” 卡按类型计数、“Show original” 对照原值、“Check this before you publish” 提醒、Publish all changes / Discard。https://help.shopify.com/en/manual/ai-powered-tools/sidekick/help-and-guidance
- Notion Agent：审批档位在对话顶部（Always ask / Review for me / Skip all approvals），新对话沿用上次。https://www.notion.com/help/choose-how-notion-agent-asks-for-your-approval
- Vercel AI Elements：Tool 状态含 Awaiting Approval、Denied；Confirmation 的 Approve / Reject。https://elements.ai-sdk.dev/components/confirmation
- Google Docs 建议模式：删除线加颜色，可逐条或全部接受。https://support.google.com/docs/answer/6033474

借鉴到本任务：按钮排法与全站对话框一致、“不再问我”写明对象（R1）；要你处理的放最前（R3）。不照搬：终端式编号与快捷键、彩色风险徽标。调研里的“告诉代理换个改法”“确认前改写新值”“被拦后仍然执行”属于新功能，本任务不做（prd D11）。
