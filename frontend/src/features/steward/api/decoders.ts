import { decode as d, decodeErrorEnvelope } from "../../../shared/api";

// ---- 设置与探测（合同 4.2、4.3）----

// responses（C8）：OpenAI 的 Responses 接口，探测确认端点支持时可选，也可以手动选；模型自带搜索在 OpenAI 上只走它。
export const protocols = ["openai", "messages", "responses"] as const;
export type Protocol = (typeof protocols)[number];
export const toolSupports = ["supported", "unsupported", "unconfirmed"] as const;
export type ToolSupport = (typeof toolSupports)[number];
/** 模型接口自带的联网搜索（C8）：检测的结论，可以手动改写。 */
export const nativeSearchSupports = ["supported", "unsupported", "unknown"] as const;
/** 能否看图（测试连接时用一张纯色小图探测）；没测过按看不了处理。 */
export const visionSupports = ["yes", "no", "unknown"] as const;
export type VisionSupport = (typeof visionSupports)[number];
export type NativeSearchSupport = (typeof nativeSearchSupports)[number];
/** 联网搜索的来源（C8）：不用、自己部署的 SearXNG、Tavily（密钥）、模型自带。 */
export const searchSources = ["none", "searxng", "tavily", "native"] as const;
export type SearchSource = (typeof searchSources)[number];

/** 名字最多这么多个字符（后端的上限）。 */
export const MAX_DISPLAY_NAME = 20;

/** 后端已有的 JSON 值（工具输入输出、调用参数）：原样保留，不在这里解释。 */
const json: d.Decoder<unknown> = (input) => input;

/** 思考强度（第六轮）：管家对话、审查、自动整理、试填共用；模型不支持时后端不传这个参数。 */
export const reasoningEfforts = ["low", "medium", "high"] as const;
export type ReasoningEffort = (typeof reasoningEfforts)[number];

/** 测试连接的各步。 */
export const probeSteps = ["endpoint", "models", "tools", "responses", "native_search", "reasoning_effort"] as const;

const probeFailureDecoder = d.object({
  step: d.oneOfOrOther(probeSteps),
  protocol: d.optional(d.oneOf(protocols)),
  error: d.object({ kind: d.string({ min: 1 }), status_code: d.optional(d.integer()), message: d.string() }),
});

// 模型列表没有后端上限（聚合服务商可能有几百个），这里取一个宽松的界。
const probeResultDecoder = d.object({
  provider_name: d.optional(d.string()),
  protocol: d.optional(d.oneOf(protocols)),
  models: d.array(d.object({ id: d.string({ min: 1 }), display_name: d.optional(d.string()), context_length: d.optional(d.integer({ min: 1 })) }), { max: 5000 }),
  tool_support: d.oneOf(toolSupports),
  // C8 之前保存的检测结论没有这两项：自带搜索按“没有确认”、Responses 按没有确认处理。
  native_search: d.optional(d.oneOf(nativeSearchSupports)),
  responses_available: d.optional(d.boolean()),
  // 第六轮之前的检测结论、只列模型或换模型后作废的结论没有这一项：按没有确认处理。
  reasoning_effort: d.optional(d.oneOf(["supported", "unsupported"] as const)),
  failures: d.optional(d.array(probeFailureDecoder, { max: 20 })),
  // 加入看图探测之前保存的检测结论没有这一项：按没测过处理。
  vision: d.optional(d.oneOf(visionSupports)),
});

/** 会话的模式：assistant 修改曲库前给用户确认（C6），steward 交给独立的审查调用、通过的自动执行（C7），operator 直接执行（C6）。 */
export const stewardModes = ["assistant", "steward", "operator"] as const;
export type StewardMode = (typeof stewardModes)[number];

/** 还没测试过连接时协议为空串。 */
export const savedProtocols = ["", ...protocols] as const;

const settingsDecoder = d.object({
  endpoint: d.string(),
  key_last_four: d.string({ max: 4 }),
  key_saved: d.boolean(),
  key_needs_reentry: d.boolean(),
  protocol: d.oneOf(savedProtocols),
  model: d.string(),
  /** 审查模型（C7）；空字符串表示与对话用同一个模型。 */
  review_model: d.optional(d.string()),
  display_name: d.string({ max: MAX_DISPLAY_NAME }),
  /** 新会话的默认模式；输入框下的模式菜单可以为这一次改。 */
  default_mode: d.oneOf(stewardModes),
  /** 思考强度，默认 medium。 */
  reasoning_effort: d.oneOf(reasoningEfforts),
  probe_result: d.nullable(probeResultDecoder),
  probed_at: d.nullable(d.timestamp()),
  overrides: d.object({
    protocol: d.optional(d.oneOf(protocols)),
    model: d.optional(d.string({ min: 1 })),
    tool_support: d.optional(d.oneOf(toolSupports)),
    native_search: d.optional(d.oneOf(nativeSearchSupports)),
  }),
  updated_at: d.nullable(d.timestamp()),
  // 联网搜索（C8）：来源、SearXNG 地址（未填为空串），Tavily 密钥与模型密钥一样只给末四位。
  search_source: d.oneOf(searchSources),
  searxng_url: d.string(),
  search_key_saved: d.boolean(),
  search_key_last_four: d.string({ max: 4 }),
  search_key_needs_reentry: d.boolean(),
  /** 运行结束后还没打开看过的会话数（C10，入口的提示点）；C10 之前的后端没有这一项，按 0 处理。 */
  unread_conversation_count: d.optional(d.integer({ min: 0 })),
  /** 当前账号在当前接口类型下，管家第一轮至少需要的模型上下文长度（按真实工具表估算）；没有配置接口类型时没有这一项。 */
  required_context: d.optional(d.integer({ min: 1 })),
});

export const decodeSettings = d.defineDecoder(settingsDecoder);
export type SettingsDTO = d.Infer<typeof settingsDecoder>;
export type ProbeResultDTO = d.Infer<typeof probeResultDecoder>;
export type ProbeFailureDTO = d.Infer<typeof probeFailureDecoder>;

/** 探测失败的响应：错误信封旁边带本次的探测报告（没有存进设置）。 */
const decodeProbeReport = d.defineDecoder(d.object({ probe_result: probeResultDecoder, probed_at: d.timestamp() }));
export function decodeProbeFailure(input: unknown) {
  return { ...decodeErrorEnvelope(input), ...decodeProbeReport(input) };
}
export type ProbeFailureResponseDTO = ReturnType<typeof decodeProbeFailure>;

/** 生效的自带搜索结论：手动改写的优先，其次是检测结果，都没有时是“没有确认”。 */
export function effectiveNativeSearch(settings: SettingsDTO): NativeSearchSupport {
  return settings.overrides.native_search ?? settings.probe_result?.native_search ?? "unknown";
}

/** 测试搜索失败的原因（C8）：按已保存的设置请求一次。来源是不用或模型自带时是 search_not_configured。 */
export const searchTestCodes = ["search_not_configured", "searxng_json_disabled", "search_key_invalid", "search_quota_exceeded", "search_unreachable", "egress_denied"] as const;
export type SearchTestCode = (typeof searchTestCodes)[number];

const searchTestDecoder: d.Decoder<{ ok: true; result_count: number } | { ok: false; code: string }> = (input, path) => {
  const ok = typeof input === "object" && input !== null && "ok" in input ? input.ok : undefined;
  if (ok === true) return { ok: true, result_count: d.object({ result_count: d.integer({ min: 0 }) })(input, path).result_count };
  if (ok === false) return { ok: false, code: d.object({ code: d.string({ min: 1 }) })(input, path).code };
  throw new d.DecodeError(`${path}.ok`, "应为布尔值");
};
export const decodeSearchTest = d.defineDecoder(searchTestDecoder);
export type SearchTestDTO = d.Infer<typeof searchTestDecoder>;

// ---- 会话与消息（合同 4.4）----


/** 会话的运行状态（C10）：正在运行优先，其次是有未过期的方案项等用户确认，其余是空闲。 */
export const runStatuses = ["idle", "running", "awaiting_confirmation"] as const;
export type RunStatus = (typeof runStatuses)[number];

export const conversationKinds = ["chat", "curation", "diagnosis"] as const;

// C10 的四项（未读、运行状态、最后读与最后结束的时间）在 C10 之前的后端里没有，按可缺失处理：缺 unread 当作已读，缺 run_status 时看 status。
const conversationShape = {
  id: d.uuid(),
  title: d.string(),
  mode: d.oneOf(stewardModes),
  /**
   * 会话的类型（M7 D）：chat 是用户自己的对话，curation 是自动整理的后台会话（模式固定 steward，不出现在对话列表），
   * diagnosis 是后台问题调查的会话（管理员共享，可以接着对话，不出现在对话列表）；旧后端没有，按 chat。
   */
  kind: d.optional(d.oneOf(conversationKinds)),
  /** 会话自己的模型；空字符串表示发消息时用设置里当时的模型。 */
  model: d.string(),
  status: d.oneOf(["idle", "running"] as const),
  created_at: d.timestamp(),
  updated_at: d.timestamp(),
  /** 最近一次运行结束之后还没打开看过。 */
  unread: d.optional(d.boolean()),
  run_status: d.optional(d.oneOf(runStatuses)),
  last_read_at: d.optional(d.nullable(d.timestamp())),
  /** 最近一次运行结束的时间：之后落库的消息属于正在进行的这次运行（接回时据此划分已显示与要回放的部分）。 */
  last_run_finished_at: d.optional(d.nullable(d.timestamp())),
};

// 会话列表的每一项另带未处理方案里等用户确认的项数（C7，列表标出“N 项等你确认”）；没有时省略或为 0。
const conversationDecoder = d.object(conversationShape);
const conversationListItemDecoder = d.object({ ...conversationShape, pending_item_count: d.optional(d.integer({ min: 0 })) });
export const decodeConversation = d.defineDecoder(conversationDecoder);
export type ConversationDTO = d.Infer<typeof conversationDecoder>;
export type ConversationListItemDTO = d.Infer<typeof conversationListItemDecoder>;

/** 会话列表一页最多这么多个（后端的上限）。 */
export const MAX_CONVERSATION_PAGE_SIZE = 100;

const conversationPaginationDecoder = d.object({
  page: d.integer({ min: 1 }),
  page_size: d.integer({ min: 1, max: MAX_CONVERSATION_PAGE_SIZE }),
  total: d.integer({ min: 0 }),
});
const conversationPageDecoder = d.object({
  items: d.array(conversationListItemDecoder, { max: MAX_CONVERSATION_PAGE_SIZE }),
  pagination: conversationPaginationDecoder,
});
export const decodeConversationPage = d.defineDecoder(conversationPageDecoder);
export type ConversationPageDTO = d.Infer<typeof conversationPageDecoder>;


const toolCallBlockDecoder = d.object({ id: d.string(), name: d.string(), arguments: json });
const toolResultBlockDecoder = d.object({ call_id: d.string(), content: d.string({ max: d.unbounded }), is_error: d.boolean() });

export type BlockDTO =
  | { type: "text"; text: string }
  | { type: "tool_call"; tool_call: d.Infer<typeof toolCallBlockDecoder> }
  | { type: "tool_result"; tool_result: d.Infer<typeof toolResultBlockDecoder> };

const textBlockDecoder = d.object({ type: d.literal("text"), text: d.optional(d.string({ max: d.unbounded })) });
const toolCallBlockTypeDecoder = d.object({ type: d.literal("tool_call"), tool_call: toolCallBlockDecoder });
const toolResultBlockTypeDecoder = d.object({ type: d.literal("tool_result"), tool_result: toolResultBlockDecoder });

/** 读取接口只投影三种块；空文本的 text 字段被省略，补成空字符串。 */
const blockDecoder: d.Decoder<BlockDTO> = (input, path) => {
  const type = typeof input === "object" && input !== null && "type" in input ? input.type : undefined;
  switch (type) {
    case "text":
      return { type: "text", text: textBlockDecoder(input, path).text ?? "" };
    case "tool_call":
      return toolCallBlockTypeDecoder(input, path);
    case "tool_result":
      return toolResultBlockTypeDecoder(input, path);
    default:
      throw new d.DecodeError(`${path}.type`, "不是已知的消息块");
  }
};

// awaiting_confirmation（C6）：方案里等用户确认、还没执行的调用。
export const toolCallStatuses = ["running", "succeeded", "failed", "awaiting_confirmation"] as const;

/**
 * 接口工具（管理接口清单生成的工具）的用户填写字段：密钥、密码等由用户在方案卡上填写，不经过模型。
 * optional 的字段不填时沿用原值；secret 的字段用密码框、不回显。
 */
const userFieldDecoder = d.object({ name: d.string({ min: 1 }), label: d.string(), secret: d.boolean(), optional: d.optional(d.boolean()) });
export type UserFieldDTO = d.Infer<typeof userFieldDecoder>;

/** 接口工具的中文用途（label）与是否敏感（sensitive）：只有接口工具带，其余工具的名称在 tool-labels 里登记。 */
const toolCallRecordDecoder = d.object({
  id: d.uuid(),
  name: d.string(),
  label: d.optional(d.string()),
  sensitive: d.optional(d.boolean()),
  /** 这次调用会改动共享或曲库数据；省略即 false。 */
  write: d.optional(d.boolean()),
  input: json,
  output: json,
  truncated: d.boolean(),
  untrusted: d.boolean(),
  status: d.oneOf(toolCallStatuses),
  error_code: d.nullable(d.string()),
  duration_ms: d.nullable(d.integer({ min: 0 })),
});

// 用户消息上存的页面上下文（C5）：只为保持形状，对话里不显示；字段都按可缺失处理，没有时后端给 null 或省略。
const optionalText = d.optional(d.string());
const messageContextDecoder = d.object({
  page: d.optional(d.nullable(d.object({ path: d.string(), kind: d.string(), id: optionalText, title: optionalText }))),
  playback: d.optional(
    d.nullable(
      d.object({ zone_id: d.string(), zone_name: optionalText, track_id: optionalText, title: optionalText, artist: optionalText, status: optionalText }),
    ),
  ),
});

// ---- 模型自带搜索（C8）----
// 模型接口自己做的搜索：每次一个 search 事件（查询词与结果的标题、地址），回答引用的来源在该步文字结束后以 citations 事件给出（已去重）；
// 落库后在助手消息的 searches 与 citations 里，没有时为空数组。标题与地址来自外部网页，只按文字显示；标题可能为空。

const searchResultDecoder = d.object({ title: d.optional(d.string({ max: d.unbounded })), url: d.string({ max: d.unbounded }) });
const searchRecordShape = {
  search_id: d.string({ min: 1 }),
  query: d.string({ max: d.unbounded }),
  status: d.oneOf(["completed", "failed"] as const),
  results: d.optional(d.array(searchResultDecoder, { max: d.unbounded })),
  error_code: d.optional(d.nullable(d.string())),
};
const searchRecordDecoder = d.object(searchRecordShape);
export type SearchRecordDTO = d.Infer<typeof searchRecordDecoder>;

const citationDecoder = d.object({ url: d.string({ max: d.unbounded }), title: d.optional(d.string({ max: d.unbounded })) });
export type CitationDTO = d.Infer<typeof citationDecoder>;

export const messageRoles = ["user", "assistant", "tool"] as const;

const messageDecoder = d.object({
  id: d.uuid(),
  sequence: d.integer({ min: 1 }),
  role: d.oneOf(messageRoles),
  content: d.array(blockDecoder, { max: d.unbounded }),
  input_tokens: d.nullable(d.integer({ min: 0 })),
  output_tokens: d.nullable(d.integer({ min: 0 })),
  // 缓存读取、缓存写入（仅 Messages 接口）与推理输出（迁移 0148），是输入、输出的一部分；未知为 null，旧数据没有这些键。
  cached_input_tokens: d.optional(d.nullable(d.integer({ min: 0 }))),
  cache_write_tokens: d.optional(d.nullable(d.integer({ min: 0 }))),
  reasoning_tokens: d.optional(d.nullable(d.integer({ min: 0 }))),
  created_at: d.timestamp(),
  tool_calls: d.array(toolCallRecordDecoder, { max: d.unbounded }),
  context: d.optional(d.nullable(messageContextDecoder)),
  /** 助手消息里模型自带搜索的记录与回答引用的来源（C8）；其他消息与旧消息没有，按空数组处理。 */
  searches: d.optional(d.array(searchRecordDecoder, { max: d.unbounded })),
  citations: d.optional(d.array(citationDecoder, { max: d.unbounded })),
});
export type MessageDTO = d.Infer<typeof messageDecoder>;
export type ToolCallDTO = d.Infer<typeof toolCallRecordDecoder>;

// ---- 修改方案（C6）----
// 与后端形状有关的假设集中在这里：SSE 的 plan 事件是 {type, step, plan}；会话详情的未处理方案在 pending_plan，
// 全部方案（含已处理的）在 plans；方案项带模型给的调用标识 call_id，界面据此把方案放进对应的回合、把执行结果对到每一项。

export const planBasisSources = ["local", "external", "mixed"] as const;
export const planOutcomeKinds = ["keep", "adopt", "set", "step"] as const;
export const planItemDecisions = ["pending", "accepted", "declined", "rejected_by_review", "escalated"] as const;
export const planStatuses = ["pending", "applied", "declined", "expired", "superseded"] as const;

const planBasisDecoder = d.object({
  source: d.oneOf(planBasisSources),
  note: d.string({ max: d.unbounded }),
});

/**
 * 改法（展示用，管家提出修改时附带，不参与执行）：keep 保留现值、adopt 改用外部写法、set 改成新值、step 需要用户先做一步。
 * 各字段是模型写的不可信文本，只按文字显示；哪些字段必填由后端校验。
 */
// 改法的值由后端按数据完整填入，多人署名、列表与结构值可能很长，不用默认的 4096 上限。
const outcomeValue = d.optional(d.string({ max: 65536 }));

const planOutcomeDecoder = d.object({
  kind: d.oneOf(planOutcomeKinds),
  field: d.optional(d.string()),
  current: outcomeValue,
  next: outcomeValue,
  other: outcomeValue,
  source: d.optional(d.string()),
  step: d.optional(d.string()),
  then: d.optional(d.string()),
});

const planChangeDecoder = d.object({ field: d.string(), before: json, after: json });
const planParamDecoder = d.object({ label: d.string(), value: d.string({ max: d.unbounded }) });

// ---- 审查（C7）----
// steward 模式下方案交给一次独立的模型调用审查，按项给结论：approved 自动执行，rejected 不执行，needs_human_confirmation 转给用户确认。
// source 是结论的来源：policy 是后端的策略规则（不可撤销的修改、一次超过 20 项、高风险），不是审查模型的判断。
// status 为 unavailable 时审查调用失败或返回不合格，items 为空，整份方案没有执行。

export const reviewDecisions = ["approved", "rejected", "needs_human_confirmation"] as const;
export type ReviewDecision = (typeof reviewDecisions)[number];

const reviewItemDecoder = d.object({
  item_id: d.uuid(),
  decision: d.oneOf(reviewDecisions),
  risk: d.oneOf(["low", "medium", "high"] as const),
  /** 理由来自审查模型或策略，只按文字显示，不走 Markdown。 */
  reasons: d.array(d.string({ max: d.unbounded }), { max: d.unbounded }),
  source: d.oneOf(["model", "policy"] as const),
});

const reviewDecoder = d.object({
  review_id: d.uuid(),
  plan_id: d.uuid(),
  model: d.string(),
  status: d.oneOf(["completed", "unavailable"] as const),
  policy_version: d.integer({ min: 1 }),
  expires_at: d.timestamp(),
  items: d.array(reviewItemDecoder, { max: d.unbounded }),
});
export type ReviewDTO = d.Infer<typeof reviewDecoder>;
export type ReviewItemDTO = d.Infer<typeof reviewItemDecoder>;

const planItemDecoder = d.object({
  id: d.uuid(),
  call_id: d.string({ min: 1 }),
  tool: d.string({ min: 1 }),
  /** 目标的显示名（专辑标题、艺人名），来自曲库，只按文字显示。 */
  target: d.string({ max: d.unbounded }),
  changes: d.array(planChangeDecoder, { max: d.unbounded }),
  revertible: d.boolean(),
  basis: d.optional(d.nullable(planBasisDecoder)),
  outcome: d.optional(d.nullable(planOutcomeDecoder)),
  /** 接口工具：中文用途、敏感（必须用户本人确认，不能免确认）与用户填写的字段。 */
  label: d.optional(d.string()),
  sensitive: d.optional(d.boolean()),
  user_fields: d.optional(d.array(userFieldDecoder, { max: 20 })),
  /** 接口工具按动作显示：图标键（前端映射，不认识的用扳手）、已译好的参数（名称与值）与理由正文；旧方案没有这些字段。 */
  icon: d.optional(d.string()),
  params: d.optional(d.array(planParamDecoder, { max: d.unbounded })),
  statement: d.optional(d.string({ max: d.unbounded })),
  /** 这一项的取舍：用户确认（accepted、declined），或被审查拒绝（rejected_by_review，C7）；审查批准并执行的项也是 accepted；
   * 自动整理的后台运行里审查转人工的项记为 escalated，成为待管理员处理的例外（M7 D）。 */
  decision: d.optional(d.oneOf(planItemDecisions)),
  /** 执行结果（会话详情的 plans 里，有结果才有）；这里只看有没有，不解释内容。 */
  result: d.optional(json),
  /** 执行留下的操作记录（会话详情的 plans 里）。 */
  operation_id: d.optional(d.nullable(d.uuid())),
});

const planDecoder = d.object({
  plan_id: d.uuid(),
  status: d.optional(d.oneOf(planStatuses)),
  digest: d.string({ min: 1 }),
  expires_at: d.timestamp(),
  items: d.array(planItemDecoder, { min: 1, max: d.unbounded }),
  /** 最近一次审查（C7，会话详情里）；没有审查过时是 null 或省略。 */
  review: d.optional(d.nullable(reviewDecoder)),
});
export type PlanDTO = d.Infer<typeof planDecoder>;
export type PlanItemDTO = d.Infer<typeof planItemDecoder>;
export type PlanBasisDTO = d.Infer<typeof planBasisDecoder>;
export type PlanOutcomeDTO = d.Infer<typeof planOutcomeDecoder>;

/** 已执行的方案项留下的操作记录：取自工具输出的 operation_id（与对应 HTTP 写接口的响应一致）；没有时是 null。 */
export function operationIdOf(output: unknown): string | null {
  if (typeof output !== "object" || output === null || !("operation_id" in output)) return null;
  const id = output.operation_id;
  return typeof id === "string" && id !== "" ? id : null;
}

// 会话的消息没有后端上限（历史长度控制另行安排）。pending_plan 是还没处理的方案，plans 是全部方案（按创建顺序，含已处理的）；
// 刷新后据此恢复方案卡片与结果。
const conversationDetailDecoder = d.object({
  ...conversationShape,
  messages: d.array(messageDecoder, { max: d.unbounded }),
  pending_plan: d.optional(d.nullable(planDecoder)),
  plans: d.optional(d.array(planDecoder, { max: d.unbounded })),
  /** 较早的历史压成摘要后（C10），摘要覆盖到的最后一条消息；界面在它后面标一行，摘要正文不给前端。 */
  summary_through_message_id: d.optional(d.nullable(d.uuid())),
});
export const decodeConversationDetail = d.defineDecoder(conversationDetailDecoder);
export type ConversationDetailDTO = d.Infer<typeof conversationDetailDecoder>;

const conversationPatchDecoder = d.object({ title: d.string(), model: d.string(), mode: d.optional(d.oneOf(stewardModes)) });
export const decodeConversationPatch = d.defineDecoder(conversationPatchDecoder);
export type ConversationPatchDTO = d.Infer<typeof conversationPatchDecoder>;

export const decodeDeleted = d.defineDecoder(d.object({ deleted: d.literal(true) }));
/** 撤销一条操作的响应（受治理操作合同）：这里只用到新的撤销记录。 */
export const decodeReverted = d.defineDecoder(d.object({ operation_id: d.uuid() }));
export const decodeCancelled = d.defineDecoder(d.object({ cancelled: d.boolean() }));
export const decodeMarkedRead = d.defineDecoder(d.object({ read: d.literal(true) }));

// 运行中插话：待并入的消息（发出时的文字与页面上下文），并入前可以撤回。上下文只为保持形状，对话里不显示。
const queuedDecoder = d.object({
  id: d.uuid(),
  text: d.string({ max: d.unbounded }),
  context: d.optional(d.nullable(messageContextDecoder)),
  queued_at: d.string(),
});
export type QueuedDTO = d.Infer<typeof queuedDecoder>;
export const decodeQueued = d.defineDecoder(d.object({ queued: queuedDecoder }));

// ---- 回答里的站内引用（对话卡片）----

// 封面只给资源 ID 与尺寸（与曲库的封面摘要同形），图片由 app 按资源 ID 取。
const referenceArtworkDecoder = d.object({
  resource_id: d.string({ min: 1, max: 255 }),
  mime: d.string({ min: 1, max: 100 }),
  width: d.integer({ min: 1, max: 100_000 }),
  height: d.integer({ min: 1, max: 100_000 }),
});
const referenceText = d.string({ max: d.unbounded });
const referenceFormats = d.array(d.string({ max: 200 }), { max: 64 });
const year = d.nullable(d.integer({ min: 0, max: 9999 }));

const referencesDecoder = d.object({
  albums: d.record(
    d.object({
      id: d.uuid(),
      title: referenceText,
      album_artist: referenceText,
      year,
      release_count: d.integer({ min: 0 }),
      formats: referenceFormats,
      representative_release_id: d.uuid(),
      artwork: d.nullable(referenceArtworkDecoder),
    }),
  ),
  releases: d.record(
    d.object({
      id: d.uuid(),
      group_id: d.uuid(),
      title: referenceText,
      edition: d.nullable(referenceText),
      year,
      country: d.nullable(referenceText),
      label: d.nullable(referenceText),
      formats: referenceFormats,
      track_count: d.integer({ min: 0 }),
      artwork: d.nullable(referenceArtworkDecoder),
    }),
  ),
  tracks: d.record(
    d.object({
      id: d.uuid(),
      title: referenceText,
      artist: referenceText,
      group_id: d.uuid(),
      release_id: d.uuid(),
      duration_seconds: d.nullable(d.number({ min: 0 })),
      artwork: d.nullable(referenceArtworkDecoder),
    }),
  ),
  artists: d.record(d.object({ id: d.uuid(), name: referenceText, album_count: d.integer({ min: 0 }), artwork: d.nullable(referenceArtworkDecoder) })),
  playlists: d.record(d.object({ id: d.uuid(), name: referenceText, track_count: d.integer({ min: 0 }), artworks: d.array(referenceArtworkDecoder, { max: 4 }) })),
  // 外部发行只来自本地已缓存的 MusicBrainz 资料；国家、厂牌未知时是空字符串，曲目数未知时是 0。
  external_releases: d.record(
    d.object({
      mbid: d.uuid(),
      title: referenceText,
      artist: referenceText,
      date: d.nullable(referenceText),
      country: referenceText,
      label: referenceText,
      track_count: d.integer({ min: 0 }),
      formats: referenceFormats,
      url: d.string({ min: 1, max: 2048 }),
      artwork: d.nullable(referenceArtworkDecoder),
    }),
  ),
});
export type ReferencesDTO = d.Infer<typeof referencesDecoder>;
export type ReferenceArtworkDTO = d.Infer<typeof referenceArtworkDecoder>;
export const decodeReferences = d.defineDecoder(referencesDecoder);

// ---- 运行流的事件（合同第 5 节）----

// awaiting_confirmation（C6）：这一步有等用户确认的方案，运行停在这里；review_unavailable（C7）：审查不可用，方案没有执行、仍在等待；
// curation_stopped（M7 D）：自动整理的后台运行因开关、暂停、开启者或用量上限在一步之后停下；item_limit：后台处理的这一项用完了单项用量；
// context_limit：本次输入超过可用上下文，结束消息说明发生原因。
// context_too_small：模型上下文连系统说明、工具和当前输入都放不下，结束消息写明上下文长度与所需大小。
// awaiting_answer：管家用 ask_user 提了一个选择题，等用户的下一条消息作答。
// 不认识的原因写成 other，按普通结束处理：解不了的 done 会被当成断线，一直重新接回。
export const endReasons = ["completed", "awaiting_confirmation", "awaiting_answer", "review_unavailable", "step_limit", "token_limit", "context_limit", "context_too_small", "cancelled", "provider_error", "internal_error", "curation_stopped", "item_limit"] as const;

const runEndDecoder = d.object({
  reason: d.optional(d.oneOfOrOther(endReasons)),
  error_code: d.optional(d.string()),
  error_kind: d.optional(d.string()),
  status_code: d.optional(d.integer()),
  message: d.optional(d.string()),
  /** 步数用完（step_limit）时这次运行实际的上限。 */
  step_limit: d.optional(d.integer({ min: 1 })),
});
export type RunEndDTO = d.Infer<typeof runEndDecoder>;

const step = d.integer({ min: 1 });
/**
 * 事件序号（C10）：与 SSE 的 id 相同，本进程内跨运行单调递增、不保证连续；接回时带上收到的最后一个，客户端按它去重。
 * 回放的 text 可能是同一步连续增量合并成的一条，序号是合并范围的末尾。
 */
const seq = d.optional(d.integer({ min: 0 }));

const runEventDecoders = {
  text: d.object({ type: d.literal("text"), seq, step, text: d.string({ max: d.unbounded }) }),
  // 确认方案之后执行方案项时发的 tool_started、tool_finished 发生在模型继续之前，没有 step（C6）。
  tool_started: d.object({
    type: d.literal("tool_started"),
    seq,
    step: d.optional(step),
    tool_started: d.object({ call_id: d.string(), name: d.string(), input: json, label: d.optional(d.string()), sensitive: d.optional(d.boolean()), write: d.optional(d.boolean()) }),
  }),
  tool_finished: d.object({
    type: d.literal("tool_finished"),
    seq,
    step: d.optional(step),
    tool_finished: d.object({
      call_id: d.string(),
      status: d.oneOf(["succeeded", "failed"] as const),
      output: json,
      truncated: d.boolean(),
      untrusted: d.boolean(),
      error_code: d.optional(d.string()),
    }),
  }),
  usage: d.object({
    type: d.literal("usage"),
    seq,
    step,
    // 缓存读写与推理是输入、输出的一部分；未知的项省略。
    usage: d.object({
      input_tokens: d.optional(d.integer({ min: 0 })),
      output_tokens: d.optional(d.integer({ min: 0 })),
      cached_input_tokens: d.optional(d.integer({ min: 0 })),
      cache_write_tokens: d.optional(d.integer({ min: 0 })),
      reasoning_tokens: d.optional(d.integer({ min: 0 })),
    }),
  }),
  plan: d.object({ type: d.literal("plan"), seq, step: d.optional(step), plan: planDecoder }),
  // 审查（C7）：开始时只有方案与审查模型，结束时是每项的结论；重新审查的流里没有 step。
  review_started: d.object({ type: d.literal("review_started"), seq, step: d.optional(step), plan_id: d.uuid(), model: d.string() }),
  review_finished: d.object({ type: d.literal("review_finished"), seq, step: d.optional(step), review: reviewDecoder }),
  // 模型自带搜索（C8）：每次搜索结束发一次；回答引用的来源在该步文字结束后发一次。
  search: d.object({ type: d.literal("search"), seq, step: d.optional(step), ...searchRecordShape }),
  citations: d.object({ type: d.literal("citations"), seq, step: d.optional(step), citations: d.array(citationDecoder, { max: d.unbounded }) }),
  done: d.object({ type: d.literal("done"), seq, step: d.optional(step), end: runEndDecoder }),
  // 接回时较早的事件已经从内存里的日志省略（C10）：序号是省略部分的末尾。客户端改以落库内容为准，done 后再读一次。
  history_gap: d.object({ type: d.literal("history_gap"), seq: d.integer({ min: 0 }) }),
  // 较早的历史压成了摘要（C10）：through_message_id 是摘要覆盖到的最后一条消息。
  history_compacted: d.object({ type: d.literal("history_compacted"), seq, through_message_id: d.uuid() }),
  // 运行开始（服务端时间）：接回时随回放拿到，用时从这里算起，刷新后不归零。
  run_started: d.object({ type: d.literal("run_started"), seq, started_at: d.string() }),
  // 运行中插话：进入待并入队列、撤回、在第 step 步之后并入成为用户消息、运行结束时没有并入（在 done 之前）。
  input_queued: d.object({ type: d.literal("input_queued"), seq, queued: queuedDecoder }),
  input_withdrawn: d.object({ type: d.literal("input_withdrawn"), seq, queued_id: d.uuid() }),
  input_accepted: d.object({ type: d.literal("input_accepted"), seq, step: d.optional(step), queued_id: d.uuid(), message_id: d.uuid() }),
  input_returned: d.object({ type: d.literal("input_returned"), seq, queued_ids: d.array(d.uuid(), { max: 5 }) }),
};

type RunEventDecoders = typeof runEventDecoders;
export type RunEvent = { [K in keyof RunEventDecoders]: d.Infer<RunEventDecoders[K]> }[keyof RunEventDecoders];

/** 解一条运行流的消息；不认识的事件名返回 null（丢掉），data 不合法时抛出 DecodeError。 */
export function decodeRunEvent(event: string, data: string): RunEvent | null {
  if (!Object.hasOwn(runEventDecoders, event)) return null;
  const decoder = runEventDecoders[event as keyof RunEventDecoders];
  return decoder(JSON.parse(data) as unknown, "$");
}

// ---- 管理员：成员开关与出站放行名单（合同 4.1、第 8 节）----

const instanceSettingsDecoder = d.object({ members_enabled: d.boolean() });
export const decodeInstanceSettings = d.defineDecoder(instanceSettingsDecoder);
export type InstanceSettingsDTO = d.Infer<typeof instanceSettingsDecoder>;

const allowlistEntryDecoder = d.object({
  host: d.string({ min: 1 }),
  port: d.integer({ min: 1, max: 65535 }),
  added_by: d.nullable(d.uuid()),
  created_at: d.timestamp(),
});
export const decodeAllowlistEntry = d.defineDecoder(allowlistEntryDecoder);
export type AllowlistEntryDTO = d.Infer<typeof allowlistEntryDecoder>;
// 放行名单没有后端上限。
export const decodeAllowlist = d.defineDecoder(d.object({ items: d.array(allowlistEntryDecoder, { max: d.unbounded }) }));

// ---- 访问令牌（C3）----

// upload 只能用于上传接口，连不上 MCP；只有管理员能签发。
export const tokenScopes = ["read", "read_write", "upload"] as const;
export type TokenScope = (typeof tokenScopes)[number];

/** 每个用户最多这么多个未吊销的令牌（后端的上限）。 */
export const MAX_TOKENS = 20;

const tokenShape = {
  id: d.uuid(),
  name: d.string({ min: 1 }),
  scope: d.oneOf(tokenScopes),
  /** 明文的末四位，用来在列表里认出是哪一个。 */
  tail: d.string({ min: 1 }),
  created_at: d.timestamp(),
  expires_at: d.nullable(d.timestamp()),
  last_used_at: d.nullable(d.timestamp()),
};

const tokenDecoder = d.object(tokenShape);

// available 为 false：管理员关闭了成员使用管家，成员的令牌暂时不能用，也不能新建。
const tokenListDecoder = d.object({ available: d.boolean(), tokens: d.array(tokenDecoder, { max: MAX_TOKENS }) });

export const decodeTokenList = d.defineDecoder(tokenListDecoder);
export type TokenDTO = d.Infer<typeof tokenDecoder>;
export type TokenListDTO = d.Infer<typeof tokenListDecoder>;

// 签发的响应：明文只在这里出现一次，之后任何接口都不再返回。
const createdTokenDecoder = d.object({ ...tokenShape, token: d.string({ min: 1 }) });

export const decodeCreatedToken = d.defineDecoder(createdTokenDecoder);
export type CreatedTokenDTO = d.Infer<typeof createdTokenDecoder>;

// ---- 记忆（C10）----
// 管家在对话里用 remember 记下的、或用户在设置里手动添加的内容，只属于本人；按更新时间倒序。
// limit 与 max_length 是后端的条数与单条字数上限（按 Unicode 字符计），随列表一起给出，界面不另写常量。

const memoryDecoder = d.object({
  id: d.uuid(),
  /** 记忆的内容来自用户或模型，只按文字显示。 */
  content: d.string({ max: d.unbounded }),
  created_at: d.timestamp(),
  updated_at: d.timestamp(),
});
export const decodeMemory = d.defineDecoder(memoryDecoder);
export type MemoryDTO = d.Infer<typeof memoryDecoder>;

const memoryListDecoder = d.object({
  items: d.array(memoryDecoder, { max: d.unbounded }),
  limit: d.integer({ min: 1 }),
  max_length: d.integer({ min: 1 }),
});
export const decodeMemoryList = d.defineDecoder(memoryListDecoder);
export type MemoryListDTO = d.Infer<typeof memoryListDecoder>;
