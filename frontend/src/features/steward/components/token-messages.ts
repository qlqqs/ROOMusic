import type { TokenScope } from "../api/decoders";
import { messagesFor } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

export const scopeLabels: Record<TokenScope, string> = { get read() { return messagesFor(stewardMessages).scopeReadOnly; }, get read_write() { return messagesFor(stewardMessages).scopeReadWrite; }, get upload() { return messagesFor(stewardMessages).scopeUploadOnly; } };

// 令牌写操作按错误码覆盖的文案：界面按错误码选文案，不比较后端 message 的字符串。
export const tokenFailureMessages = {
  get steward_disabled() { return messagesFor(stewardMessages).tmDisabled; },
  get token_limit_reached() { return messagesFor(stewardMessages).tmLimit; },
  get invalid_input() { return messagesFor(stewardMessages).tmInvalid; },
  get not_found() { return messagesFor(stewardMessages).tmNotFound; },
};
