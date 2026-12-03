import type { NativeSearchSupport, Protocol, SearchTestCode, ToolSupport, VisionSupport } from "../api/decoders";

// 设置页的文案：保存与检测的失败、协议与工具能力的名称、探测失败的原因（合同 4.2、4.3 与第 6 节的分类）。

/** 成员只能用公网地址；内网地址要管理员放行（ADR 0005 第 5 节）。 */
export const EGRESS_DENIED_TEXT = "不允许连接此地址。成员的模型接口只能使用公网地址；如需使用自行部署的模型，请管理员在“成员可以连接的内网地址”中添加。";

export const settingsFailureMessages: Readonly<Record<string, string>> = {
  egress_denied: EGRESS_DENIED_TEXT,
  provider_timeout: "检查接口地址超时，请稍后重试。",
  provider_unreachable: "无法解析此接口地址，请检查地址是否正确。",
  invalid_input: "填写的内容无效：地址必须以 http:// 或 https:// 开头，名称最多 20 个字。",
  steward_disabled: "管理员已暂时停用成员的管家功能。",
};

/** 成员的 SearXNG 地址同样只能是公网地址（ADR 0005 第 5 节）。 */
export const SEARCH_EGRESS_DENIED_TEXT = "不允许连接此地址。成员的 SearXNG 地址只能使用公网地址；如需使用自行部署的 SearXNG，请管理员在“成员可以连接的内网地址”中添加。";

/** 保存联网搜索的失败：invalid_input 在这里多半是选了模型自带、而检测没有确认支持。 */
export const searchFailureMessages: Readonly<Record<string, string>> = {
  ...settingsFailureMessages,
  egress_denied: SEARCH_EGRESS_DENIED_TEXT,
  invalid_input: "填写的内容无效：地址必须以 http:// 或 https:// 开头；使用模型自带搜索前，需要先确认此模型支持。",
};

/** 测试搜索没有通过的原因。 */
export const searchTestFailureTexts: Readonly<Record<SearchTestCode, string>> = {
  search_not_configured: "尚未配置可测试的搜索服务。请选择 SearXNG 或 Tavily 并保存后再测试。",
  searxng_json_disabled: "此实例未启用 JSON 输出。请在 SearXNG 设置中将 json 加入 search.formats，重启后重试。",
  search_key_invalid: "Tavily 拒绝了此密钥，请检查后重新填写。",
  search_quota_exceeded: "搜索服务额度已用完，或超出了套餐限制。",
  search_unreachable: "无法连接搜索服务，请检查地址是否正确、服务是否正在运行。",
  egress_denied: SEARCH_EGRESS_DENIED_TEXT,
};

export function searchTestFailureText(code: string): string {
  return (searchTestFailureTexts as Readonly<Record<string, string>>)[code] ?? "无法完成搜索，请稍后重试。";
}

export const protocolLabels: Readonly<Record<Protocol, string>> = {
  openai: "OpenAI 兼容接口",
  messages: "Anthropic Messages 接口",
  responses: "OpenAI Responses 接口",
};

export const toolSupportLabels: Readonly<Record<ToolSupport, string>> = {
  supported: "支持",
  unsupported: "此模型不支持",
  unconfirmed: "未确认",
};

export const nativeSearchLabels: Readonly<Record<NativeSearchSupport, string>> = {
  supported: "支持",
  unsupported: "不支持",
  unknown: "未确认",
};

export const visionLabels: Readonly<Record<VisionSupport, string>> = {
  yes: "能",
  no: "不能",
  unknown: "未确认",
};

export const probeStepLabels = { endpoint: "检查接口地址", models: "读取模型列表", tools: "测试工具调用", responses: "检查 Responses 接口", native_search: "测试自带搜索", reasoning_effort: "测试思考强度" } as const;

const failureKindLabels: Readonly<Record<string, string>> = {
  egress_denied: "地址不允许连接",
  timeout: "超时",
  unreachable: "无法连接",
  authentication: "认证失败，请检查密钥",
  rate_limit: "限流或额度不足",
  model_not_found: "模型不存在",
  invalid_response: "返回的内容无法识别",
  stream_interrupted: "响应中断",
  tool_unsupported: "模型不支持调用工具",
  other: "出错",
};

export function failureKindLabel(kind: string): string {
  return failureKindLabels[kind] ?? "出错";
}
