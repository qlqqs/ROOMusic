import { messagesFor } from "../../../shared/i18n";
import type { NativeSearchSupport, Protocol, SearchTestCode, ToolSupport, VisionSupport } from "../api/decoders";
import { stewardMessages } from "../messages";

// 设置页的文案：保存与检测的失败、协议与工具能力的名称、探测失败的原因（合同 4.2、4.3 与第 6 节的分类）。

const t = () => messagesFor(stewardMessages);

/** 成员只能用公网地址；内网地址要管理员放行（ADR 0005 第 5 节）。 */
export const egressDeniedText = (): string => t().egressDenied;

export const settingsFailureMessages: Readonly<Record<string, string>> = {
  get egress_denied() { return t().egressDenied; },
  get provider_timeout() { return t().smTimeout; },
  get provider_unreachable() { return t().smUnreachable; },
  get invalid_input() { return t().smInvalid; },
  get steward_disabled() { return t().stewardDisabled; },
};

/** 保存联网搜索的失败：成员的 SearXNG 地址同样只能是公网地址（ADR 0005 第 5 节）；invalid_input 在这里多半是选了模型自带、而检测没有确认支持。 */
export const searchFailureMessages: Readonly<Record<string, string>> = {
  get provider_timeout() { return t().smTimeout; },
  get provider_unreachable() { return t().smUnreachable; },
  get steward_disabled() { return t().stewardDisabled; },
  get egress_denied() { return t().searchEgressDenied; },
  get invalid_input() { return t().smSearchInvalid; },
};

/** 测试搜索没有通过的原因。 */
export const searchTestFailureTexts: Readonly<Record<SearchTestCode, string>> = {
  get search_not_configured() { return t().stNotConfigured; },
  get searxng_json_disabled() { return t().stJson; },
  get search_key_invalid() { return t().stKey; },
  get search_quota_exceeded() { return t().stQuota; },
  get search_unreachable() { return t().stUnreachable; },
  get egress_denied() { return t().searchEgressDenied; },
};

export function searchTestFailureText(code: string): string {
  return (searchTestFailureTexts as Readonly<Record<string, string>>)[code] ?? t().stFailed;
}

export const protocolLabels: Readonly<Record<Protocol, string>> = {
  get openai() { return t().protoOpenai; },
  get messages() { return t().protoMessages; },
  get responses() { return t().protoResponses; },
};

/** 接口类型的短名称，用在“接口类型”这一格与它的菜单里。 */
export const protocolNames: Readonly<Record<Protocol, string>> = {
  get openai() { return t().protoOpenaiShort; },
  messages: "Anthropic Messages",
  responses: "OpenAI Responses",
};

export const toolSupportLabels: Readonly<Record<ToolSupport, string>> = {
  get supported() { return t().supported; },
  get unsupported() { return t().unsupported; },
  get unconfirmed() { return t().unconfirmed; },
};

export const nativeSearchLabels: Readonly<Record<NativeSearchSupport, string>> = {
  get supported() { return t().supported; },
  get unsupported() { return t().unsupported; },
  get unknown() { return t().unconfirmed; },
};

export const visionLabels: Readonly<Record<VisionSupport, string>> = {
  get yes() { return t().supported; },
  get no() { return t().unsupported; },
  get unknown() { return t().unconfirmed; },
};

export const probeStepLabels = {
  get endpoint() { return t().psEndpoint; },
  get models() { return t().psModels; },
  get tools() { return t().psTools; },
  get responses() { return t().psResponses; },
  get native_search() { return t().psNativeSearch; },
  get reasoning_effort() { return t().psReasoning; },
  get other() { return t().psOther; },
};

const failureKindLabels: Readonly<Record<string, string>> = {
  get egress_denied() { return t().fkEgress; },
  get timeout() { return t().fkTimeout; },
  get unreachable() { return t().fkUnreachable; },
  get authentication() { return t().fkAuth; },
  get rate_limit() { return t().fkRate; },
  get model_not_found() { return t().fkModel; },
  get invalid_response() { return t().fkInvalid; },
  get stream_interrupted() { return t().fkStream; },
  get tool_unsupported() { return t().fkTool; },
  get other() { return t().fkOther; },
};

export function failureKindLabel(kind: string): string {
  return failureKindLabels[kind] ?? t().fkOther;
}
