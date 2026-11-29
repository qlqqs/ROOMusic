# 管家独立审查的校验与测试

### 日志与用量

审查只记录会话/方案/审查标识、模型、耗时、状态、用量和三类结论计数；不可用时 steward.review.finished 增加固定枚举 reason_category：timeout、upstream_error、invalid_result、truncated。
禁止消息正文、原始输入输出、理由正文与密钥；错误不输出 provider 原文。
usage 保存在审查记录，未知 token 为缺省，策略直接判定时为 `{}`。
不把审查调用的消息和理由作为助手文本落到主对话；拒绝理由仅按合同保存为对应工具结果。

## 4. 校验与错误矩阵

| 条件 | 行为 |
| --- | --- |
| 方案不属于本人、不在此会话或已处理 | 404 plan_not_found |
| 方案已过期 | 409 plan_expired |
| 会话忙 | 409 conversation_busy |
| 非 steward 会话请求重审 | 409 review_not_applicable |
| steward 确认请求带非空 auto_approve_tools | 400 invalid_input |
| 模型错误、60 秒超时、格式不合或集合不符 | review_finished(unavailable,items=[])，done(review_unavailable)，未执行项 pending |
| 证据预览业务失败或无有效摘要 | 审查不可用，不发模型请求 |
| 审查或证据存储读取失败、保存审查失败 | database_unavailable；保存失败不执行，started 由错误 done 收尾 |
| 审查期间用户取消 | done(cancelled)，不保存审查、不发 review_unavailable |
| 执行前方案/证据/审查记录变化或过期 | done(review_unavailable)，保留未处理项供重新审查 |
| 不可撤销、整份超过 20 项或工具未登记证据读取方式 | policy 来源、转人工，不送审 |
| 归组、发行并入缺少生效对应，或后台发行并入缺少双方佐证、录音集合为空或相交 | policy 来源、转人工，后台按待定项进入例外 |
| high 风险批准 | policy 来源、转人工 |
| 最终鉴权、revision 或业务令牌失效 | 既有工具错误码，不能由审查豁免 |

## 5. 正确、基线与错误案例

正确：三项分别获批准、拒绝、转人工；只有批准项先执行，拒绝项没有操作记录，人工卡片只列第三项。
基线：assistant 的免确认仍有效，operator 仍直接执行，普通 HTTP/MCP 来源没有新增审查字段。
错误：把主代理 basis 中“已批准”当结论，或模型端点故障后走直接 Invoke。

## 6. 必需测试断言

由 C7 测试代理补充：两种协议的 tool_choice、单条隔离消息、单工具、60 秒取消且无重试；
三种结论与混合结论；20/21 项边界与不可撤销预判；high 批准降级；审查返回缺项、多项、重复项、未知键、
重复键、空理由、非工具回复、多个调用、截断和错误；方案/证据/期限在调用结束及前一项执行后改变时停止；
免确认名单在 steward 不生效；审查来源与幂等对账；重审、人工确认和新消息/过期不覆盖已处理项；
会话详情、SSE 形状、用户隔离、迁移上下往返、审查日志无正文。
既有 C6 的 steward 被拒断言和 settings/plan JSON 样本需随新合同更新。

## 7. 错误做法与正确做法

错误：主模型发 `approved:true`，运行时据此授予 shared 执行；或者恢复时从过期审查记录取 accepted 直接调用工具。
正确：工具输入仍按既有严格 schema 校验；唯一审查调用通过校验、策略复判、持久化和当前摘要检查后，
仅当前运行中的批准项获得执行权限；跨请求重新审查或由本人确认。

本轮修复断言：stop 与 tool_calls 均接受唯一 submit_review；长度截断/内容过滤仍拒绝；仅当前执行项证据变动阻断；拒绝与用户不选项先对账；非 steward 重审及 steward 免确认输入拒绝；取消不存审查；存储错误的 done 完整且脱敏；不可用日志只带固定类别；列表聚合计数包含混合方案、无待处理及已过期情形。
