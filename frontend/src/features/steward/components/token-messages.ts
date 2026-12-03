import type { TokenScope } from "../api/decoders";

export const scopeLabels: Record<TokenScope, string> = { read: "只读", read_write: "读写" };

// 令牌写操作按错误码覆盖的文案：界面按错误码选文案，不比较后端 message 的字符串。
export const tokenFailureMessages = {
  steward_disabled: "管理员已停用成员的管家功能，目前无法新建令牌。",
  token_limit_reached: "令牌数量已达上限，请先吊销不再使用的令牌。",
  invalid_input: "名称需为 1 到 64 个字符。",
  not_found: "令牌已不存在，列表已刷新。",
} as const;
