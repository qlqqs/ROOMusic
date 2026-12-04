import { messagesFor } from "../../../shared/i18n";
import { invalidAccountMessage, newPasswordRuleMessage } from "../../auth";
import { memberMessages } from "../messages";

// 成员写操作按错误码覆盖的文案：界面按错误码选文案，不比较后端 message 的字符串。
export function memberFailureMessages() {
  const m = messagesFor(memberMessages);
  return { username_taken: m.usernameTaken, invalid_input: invalidAccountMessage(), last_admin: m.lastAdmin, not_found: m.notFound } as const;
}

/** 重置密码只有新密码一个输入：invalid_input 说的是新密码的规则，不提用户名。 */
export function resetPasswordFailureMessages() {
  return { ...memberFailureMessages(), invalid_input: newPasswordRuleMessage() } as const;
}
