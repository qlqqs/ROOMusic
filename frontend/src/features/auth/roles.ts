import { messagesFor } from "../../shared/i18n";
import type { UserRole } from "./api/decoders";
import { authMessages } from "./messages";

/** 角色的显示名：侧栏用户按钮、账号栏与成员列表共用，是同一个概念，不各写一份。 */
export function roleLabel(role: UserRole): string {
  const m = messagesFor(authMessages);
  return role === "admin" ? m.roleAdmin : m.roleUser;
}
