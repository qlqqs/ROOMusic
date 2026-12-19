import { artworkDecoder, fieldJSONDecoder } from "../../catalog/api/decoders";
import { decode as d } from "../../../shared/api";
import { handledByDecoder } from "../../governance/api/decoders";
import { PLUGIN_CAPABILITIES } from "./plugins";

// 自动整理的管理员接口（M7 A、B1、C、D；合同 backend curation-contracts.md 第 7、11、15、17 节）。
// 枚举用 oneOf：后端新增取值时样本契约测试先失败，在这里补上才算确认前端已经知道。

const MAX_PAGE_ITEMS = 100;
const paginationDecoder = d.object({
  page: d.integer({ min: 1 }),
  page_size: d.integer({ min: 1, max: MAX_PAGE_ITEMS }),
  total: d.integer({ min: 0 }),
});

const userRefDecoder = d.object({ id: d.uuid(), username: d.string({ max: 200 }) });

// 总开关：enabled 是开关本身，active 是“现在自动写入会不会被接受”；enabled_at 在从未打开过时为 null，关掉之后保留打开时的值。
// model 是整理用的模型（空串 = 开启者的对话模型）；daily_token_limit 是整理与艺人联网共用的每天 token 上限（null = 不限，默认 1000 万；ADR 0009 第 6 节）。
const settingsDecoder = d.object({
  active: d.boolean(),
  daily_token_limit: d.nullable(d.integer({ min: 1 })),
  // 一次请求最多发送的 token（只算输入的估算，含候选与说明），超出时分批；1 到 10¹²，默认 272000。
  max_request_tokens: d.integer({ min: 1, max: 1_000_000_000_000 }),
  // 一次请求最多生成的 token（回复），null = 不限；与日额度余量取小。本地模型发送与回复之和要在上下文以内。
  max_output_tokens: d.nullable(d.integer({ min: 1, max: 1_000_000_000_000 })),
  // 同时运行的模型任务数（整理缺口 R24），1–16。
  model_concurrency: d.integer({ min: 1, max: 16 }),
  model: d.string({ max: 200 }),
  enabled: d.boolean(),
  enabled_at: d.nullable(d.timestamp()),
  enabled_by: d.nullable(userRefDecoder),
  inactive_reason: d.nullable(d.oneOf(["disabled", "enabler_unavailable"] as const)),
  paused: d.boolean(),
  // 模型两层各自的开关与暂停（迁移 0184）：关着或暂停时调度不领这一层的任务；本地归组与整理艺人不受影响。
  correction_enabled: d.boolean(),
  correction_paused: d.boolean(),
  judgement_enabled: d.boolean(),
  judgement_paused: d.boolean(),
});

export const SOURCE_CAPABILITIES = ["release_lookup", "recording_lookup", "artist_lookup", "fingerprint_lookup", ...PLUGIN_CAPABILITIES] as const;
export type SourceCapability = (typeof SOURCE_CAPABILITIES)[number];

export const SOURCE_INACTIVE_REASONS = ["curation_disabled", "enabler_unavailable", "source_disabled", "fingerprint_unavailable", "bundled_key_rejected", "key_missing", "key_invalid", "search_unconfigured"] as const;
export type SourceInactiveReason = (typeof SOURCE_INACTIVE_REASONS)[number];

// 需要密钥的源（AcoustID：发布镜像内置应用密钥时只有用户密钥，自行构建的没有内置时是应用密钥与用户密钥）才有 keys，按声明顺序每把一项：只给出有没有、末四位与服务端用过之后的结论（unchecked 是还没用过）。
const sourceKeyDecoder = d.object({
  configured: d.boolean(),
  last_four: d.string({ max: 4 }),
  name: d.string({ min: 1, max: 32, pattern: /^[a-z_]+$/ }),
  // 可选的密钥（Fanart.tv 的个人密钥；发布镜像内置了项目密钥时项目密钥也是）：不填也能用。
  optional: d.optional(d.boolean()),
  status: d.oneOf(["unchecked", "valid", "invalid"] as const),
});

// 一个外部源：enabled 是它自己的开关，active 是“后台现在能不能用它”；不能用时 inactive_reason 依次是总开关、开启者、源自己的开关、
// 指纹工具、有密钥没填、有密钥无效。
const sourceDecoder = d.object({
  active: d.boolean(),
  capabilities: d.array(d.oneOf(SOURCE_CAPABILITIES), { min: 1, max: SOURCE_CAPABILITIES.length }),
  enabled: d.boolean(),
  // 插件源的标识是 plugin:<插件 id>（M8）。
  id: d.string({ min: 1, max: 64, pattern: /^[a-z0-9._:-]+$/ }),
  inactive_reason: d.nullable(d.oneOf(SOURCE_INACTIVE_REASONS)),
  keys: d.optional(d.array(sourceKeyDecoder, { min: 1, max: 8 })),
  name: d.string({ min: 1, max: 200 }),
  // 网络搜索才有：它依赖的对话模型与搜索来源（都在开启者的管家设置里）是否就绪。
  requirements: d.optional(d.nullable(d.array(d.object({ kind: d.oneOf(["model", "search"] as const), ready: d.boolean() }), { min: 1, max: 4 }))),
  // 插件源才有：插件会访问的上游地址（来自它的清单）。
  upstreams: d.optional(d.array(d.string({ min: 1, max: 2048 }), { max: 16 })),
});
const sourcesDecoder = d.object({ items: d.array(sourceDecoder, { max: 50 }) });

export const PROGRAM_STATES = ["running", "waiting_for_scan", "idle", "paused", "disabled", "unavailable"] as const;
export type ProgramState = (typeof PROGRAM_STATES)[number];

const count = () => d.integer({ min: 0 });

export const MODEL_STATES = ["idle", "running", "waiting_review", "paused", "disabled", "waiting_for_scan", "limit_reached", "unavailable"] as const;
export type ModelState = (typeof MODEL_STATES)[number];
// 模型暂停时，后端把暂停类别（configuration、provider_quota、empty_replies）也写进不可用原因；tool_unsupported_override 是在 Agent 设置里手动标成了不支持工具调用。
export const MODEL_UNAVAILABLE_REASONS = [
  "not_configured",
  "key_needs_reentry",
  "tool_unsupported",
  "tool_unsupported_override",
  "enabler_unavailable",
  "source_disabled",
  "provider_error",
  "configuration",
  "provider_quota",
  "empty_replies",
] as const;
export type ModelUnavailableReason = (typeof MODEL_UNAVAILABLE_REASONS)[number];
/**
 * 模型暂停的原因（ADR 0009 第 6.5 节）：configuration 是配置被拒（密钥、模型名、不支持工具），改配置或手动测试成功才恢复；
 * provider_quota 是上游额度或余额不足，每小时自动探测一次；temporary 是上游临时出错，按退避或上游给的时刻再试；
 * empty_replies 是连续空返回；daily_limit 是本地的每日上限，下个日界恢复。null 表示没有暂停。
 */
export const MODEL_PAUSE_KINDS = ["configuration", "provider_quota", "temporary", "empty_replies", "daily_limit"] as const;
export type ModelPauseKind = (typeof MODEL_PAUSE_KINDS)[number];

// input_tokens 已含缓存读写：cached_input_tokens 是其中的缓存读取，cache_write_tokens 是缓存创建。
const usageDecoder = d.object({
  date: d.string({ pattern: /^\d{4}-\d{2}-\d{2}$/ }),
  input_tokens: count(),
  output_tokens: count(),
  cached_input_tokens: count(),
  cache_write_tokens: count(),
});
// 模型层（M7 D）：状态与不可用的原因、今天（服务器时区）的用量与上限、待定项各状态的数目（只算可见发行）。
const modelProgressDecoder = d.object({
  // 当前同时在跑的项数与并发上限（R24）。
  concurrency: d.integer({ min: 1, max: 16 }),
  running: count(),
  daily_token_limit: d.nullable(d.integer({ min: 1 })),
  items: d.object({ in_progress: count(), shelved: count(), waiting_human: count(), waiting_model: count() }),
  model: d.string({ max: 200 }),
  state: d.oneOf(MODEL_STATES),
  today: usageDecoder,
  unavailable_reason: d.nullable(d.oneOf(MODEL_UNAVAILABLE_REASONS)),
  // 有没有可用的模型配置（开关状态另看 state）。
  configured: d.boolean(),
  pause_kind: d.nullable(d.oneOf(MODEL_PAUSE_KINDS)),
  // 暂停原因的说明（已脱敏的上游原文或本地说明），没有时为 null。
  reason_detail: d.nullable(d.string({ max: 2000 })),
  // 自动再试或恢复的时刻（上游额度的下次探测、退避到期、下个日界），没有时为 null。
  retry_at: d.nullable(d.timestamp()),
  // 现在能不能手动测试一次连接（POST /admin/curation/model/retry）。
  can_retry: d.boolean(),
  // 设置“单次最多发送”的提示（例如本机模型按实际加载的上下文长度设置），没有时为 null。
  context_hint: d.nullable(d.string({ max: 2000 })),
  // 整理模型的上下文长度（开启者端点的检测结果），没有报告时为 null。
  context_window: d.nullable(d.integer({ min: 1 })),
  // 实际单次最多发送：“单次最多发送”与“上下文长度 − 回复额度”中较小的一个；回复额度占满上下文时为 0。
  request_budget: count(),
});
// 程序队列的进度（整理链 B）：固定顺序为识别、封面、歌词、艺人资料、声纹、插件识别、专辑介绍。remaining 含在途与等待中的项，ready 是现在能领取的；
// 速度按最近 5 分钟实测，没有样本时为 null；来源被限流或不可用时带来源与预计恢复时刻。
export const PROGRAM_QUEUE_IDS = ["release", "artwork", "lyrics", "artist_media", "fingerprint", "plugin_release", "album_description"] as const;
// unavailable：没有装配程序层（例如测试或关闭了程序整理）时的占位状态。
export const QUEUE_STATES = ["running", "idle", "paused", "disabled", "waiting_for_scan", "unavailable"] as const;
export const QUEUE_PAUSE_REASONS = [
  "disabled",
  "paused",
  "waiting_for_scan",
  "waiting_for_stability",
  "waiting_for_fingerprint",
  "source_disabled",
  "rate_limited",
  "source_unavailable",
  // 识别队列只剩等重试的专辑时，写那张专辑的出错原因（专辑专属错误，第三次记为查询出错）。
  "invalid_response",
  "invalid_query",
  "fingerprint_failed",
] as const;
const rate = () => d.nullable(d.number({ min: 0 }));
const queueDecoder = d.object({
  inactive_reason: d.optional(d.oneOf(SOURCE_INACTIVE_REASONS)),
  missing_key: d.optional(d.string()),
  id: d.oneOf(PROGRAM_QUEUE_IDS),
  state: d.oneOf(QUEUE_STATES),
  remaining: count(),
  ready: count(),
  successful_requests_per_second: rate(),
  completed_items_per_second: rate(),
  eta_seconds: d.nullable(count()),
  pause_reason: d.nullable(d.oneOf(QUEUE_PAUSE_REASONS)),
  source: d.nullable(d.string({ min: 1, max: 64 })),
  retry_at: d.nullable(d.timestamp()),
});
// 后台的进度：releases 只算可见发行；processed 是按当前规则版本处理过的（输入变了、还没重新处理的仍算在内）。
// 模型修正层（ADR 0010 第 3 节）：waiting、in_progress、shelved 的单位是目录范围；仍生效的修正总数另由修正汇总接口按需读取。
// rejection_rate 是最近完成的范围里核对被拒的比例（0–1），还没有核对过的字段时为 null；pause_reason 为 correction_rejections 时修正已暂停，
// reason_detail 是给人看的说明（不可信文本）。
export const CORRECTION_PAUSE_REASONS = ["correction_rejections"] as const;
// 全库重扫（R6）：两种方式，阶段按执行顺序；没配模型或暂停时模型的两个阶段跳过，MusicBrainz 停用时查询阶段跳过。
// redo_settled 是全新重做（ADR 0013）：先备份、撤销全部整理结果，再从扫描起重跑；keep_settled 没有前两步。
export const REDO_RUN_MODES = ["keep_settled", "redo_settled"] as const;
export type RedoRunMode = (typeof REDO_RUN_MODES)[number];
export const REDO_STAGES = ["backup", "reset", "scan", "corrections", "query", "judgement"] as const;
export type RedoStage = (typeof REDO_STAGES)[number];
const redoRunDecoder = d.object({
  id: d.uuid(),
  mode: d.oneOf(REDO_RUN_MODES),
  state: d.oneOf(["running", "succeeded", "failed", "canceled"] as const),
  stage: d.oneOf([...REDO_STAGES, "done"] as const),
  stage_index: count(),
  // 各阶段的状态与剩余数（还没开始或没有可数的时为 null）；reason 是模型某层关闭而跳过时的说明（按请求语言，不可信文本）。
  stages: d.array(
    d.object({ name: d.oneOf(REDO_STAGES), state: d.oneOf(["pending", "running", "done", "skipped"] as const), remaining: d.nullable(count()), reason: d.optional(d.string({ max: 2000 })) }),
    { max: REDO_STAGES.length },
  ),
  reason: d.nullable(d.string({ max: 2000 })),
  skipped: d.array(d.oneOf(REDO_STAGES), { max: REDO_STAGES.length }),
  // 全新重做开始前自动做的整库备份文件名；备份完成前与 keep_settled 为 null。
  backup_name: d.nullable(d.string({ min: 1, max: 255 })),
  // 撤销一步的结果：已撤销的操作数，没能撤销、改由清扫直接清除的按类型与错误码计数；keep_settled 为 null。
  reset: d.nullable(d.object({ reverted: count(), failed: d.array(d.object({ type: d.string({ min: 1, max: 64 }), code: d.string({ min: 1, max: 64 }), count: count() }), { max: 200 }) })),
  started_at: d.timestamp(),
  finished_at: d.nullable(d.timestamp()),
});
export type RedoRunDTO = d.Infer<typeof redoRunDecoder>;

const correctionProgressDecoder = d.object({
  waiting: count(),
  in_progress: count(),
  shelved: count(),
  rejection_rate: d.nullable(d.number({ min: 0, max: 1 })),
  pause_reason: d.nullable(d.oneOf(CORRECTION_PAUSE_REASONS)),
  reason_detail: d.nullable(d.string({ max: 500 })),
  // 「全部重新修正」排上、还没重做完的目录。
  redo_waiting: count(),
});

const progressDecoder = d.object({
  batch: d.nullable(d.object({ id: d.uuid(), opened_at: d.timestamp(), operations: count() })),
  correction: correctionProgressDecoder,
  last_pass_finished_at: d.nullable(d.timestamp()),
  model: modelProgressDecoder,
  pending: d.object({ waiting_model: count() }),
  // 进行中或最近一次的全库重扫；从没有过时为 null。
  redo_run: d.nullable(redoRunDecoder),
  queues: d.array(queueDecoder, { min: PROGRAM_QUEUE_IDS.length, max: PROGRAM_QUEUE_IDS.length }),
  // 识别结论（ADR 0009 第 4.6 节）：已匹配、未匹配（含候选已撤销）、有冲突；try_later 是等来源恢复后接着查的，
  // query_error 是只和这张专辑有关的错误连续 3 次后停下的（本地文件变了或规则升级才再查）。
  releases: d.object({
    recheckable: d.optional(count()),
    matched: count(),
    unmatched: count(),
    conflict: count(),
    processed: count(),
    total: count(),
    try_later: count(),
    query_error: count(),
  }),
  rule_version: d.integer({ min: 1 }),
  state: d.oneOf(PROGRAM_STATES),
});

/** 一张发行在各来源的识别结论（ADR 0009 第 4.6 节）：各来源各记各的，互不覆盖。 */
export const MATCH_RESULT_STATUSES = ["matched", "unmatched", "conflict"] as const;
export type MatchResultStatus = (typeof MATCH_RESULT_STATUSES)[number];
const matchText = d.string({ max: d.unbounded });
const matchStrings = d.array(matchText, { max: d.unbounded });
// checked_at 是最近一次成功查询的时刻（UTC），历史记录不知道时为 null；reason 为 candidates_revoked 时表示候选都被撤销或被别的专辑占用；
// conflicts 是冲突在哪的代码（例如 track_count、duration_mismatch）。
// 有冲突时列出几张都对得上的候选，管理员挑一张直接写成对应；snapshot_id 是提交挑选时要带的这次候选快照。
const matchCandidateDecoder = d.object({
  source: d.string({ min: 1, max: 100 }),
  // 单曲专辑的冲突候选是录音（recording），挑选时直接写到该曲目。
  entity: d.oneOf(["release", "release_group", "recording"] as const),
  // MusicBrainz 是 UUID；插件来源是插件自己的编号（如 tw:910001），最长 128 个字符。
  external_id: d.string({ min: 1, max: 128 }),
  title: d.string({ max: 1000 }),
  artist: d.string({ max: 1000 }),
  release_group_id: d.string({ max: 64 }),
  date: d.string({ max: 32 }),
  country: d.string({ max: 32 }),
  barcode: d.string({ max: 64 }),
  catalog_numbers: d.nullable(d.array(d.string({ max: 200 }), { max: 50 })),
  method: d.string({ max: 64 }),
  status: d.string({ max: 64 }),
  track_count: d.integer({ min: 0 }),
  medium: d.optional(matchStrings),
  counts: d.optional(d.object({ total: d.optional(count()), media: d.optional(d.array(d.nullable(count()), { max: d.unbounded })) })),
  conflicts: d.optional(matchStrings),
  score: d.optional(d.number()),
});
// selection 是管理员挑过的那一张；没挑过时为 null。
// operation_id 是撤销这次选定用的操作；by 是谁选的（人或管家）。插件的外部编号不是 UUID。
const matchSelectionDecoder = d.object({
  external_id: d.string({ min: 1, max: 128 }),
  selected_by: d.uuid(),
  selected_at: d.timestamp(),
  operation_ids: d.array(d.uuid(), { max: 50 }),
  operation_id: d.uuid(),
  by: handledByDecoder,
});
// accepted_differences 是程序放行时接受的软差异代码（例如 barcode_mismatch、duration_soft），没有时为空数组；
// found_via_hint 表示候选是按模型给的查询线索找到的，匹配本身仍由程序按规则核对。
// release_summary：认到之后对应的发行（只在 matched 时有）：外部的标题、艺人、厂牌、日期、地区与碟曲数，本地碟曲数，以及按什么认到的；拿不到的为 null。
const releaseSummaryDecoder = d.object({
  external_id: d.nullable(d.string({ min: 1, max: 128 })),
  title: d.nullable(d.string({ max: 2000 })),
  artist: d.nullable(d.string({ max: 2000 })),
  label: d.nullable(d.string({ max: 2000 })),
  date: d.nullable(d.string({ max: 32 })),
  country: d.nullable(d.string({ max: 16 })),
  disc_count: d.nullable(d.integer({ min: 0 })),
  track_count: d.nullable(d.integer({ min: 0 })),
  local_disc_count: d.nullable(d.integer({ min: 0 })),
  local_track_count: d.nullable(d.integer({ min: 0 })),
  method: d.nullable(d.string({ max: 64 })),
});
// 生效的“确认不对应”：哪次操作、理由（不可信文本）与时间；撤销这次操作就回到冲突。没有时为 null（冲突列表待处理项省略）。
const matchDismissalDecoder = d.object({ operation_id: d.uuid(), reason: d.string({ max: 4000 }), created_at: d.timestamp(), by: handledByDecoder });
// source_name：插件来源的显示名（插件作者写的不可信文本）；version_uncertain：插件只对上一部分曲目或同组有几版都对得上，只补了封面、年份与专辑艺人（ADR 0012 D13）。
// route：插件按文件里的编号查到的（ADR 0012 D14）；名字搜索的省略。
const matchResultShape = {
  route: d.optional(d.oneOf(["file_id"] as const)),
  source_name: d.optional(d.string({ max: 200 })),
  version_uncertain: d.optional(d.boolean()),
  dismissal: d.optional(d.nullable(matchDismissalDecoder)),
  release_summary: d.optional(releaseSummaryDecoder),
  source: d.string({ min: 1, max: 100 }),
  status: d.oneOf(MATCH_RESULT_STATUSES),
  checked_at: d.nullable(d.timestamp()),
  reason: d.string({ max: 200 }),
  conflicts: d.array(d.string({ min: 1, max: 100 }), { max: 50 }),
  accepted_differences: d.array(d.string({ min: 1, max: 100 }), { max: 50 }),
  found_via_hint: d.boolean(),
  candidates: d.array(matchCandidateDecoder, { max: 50 }),
  snapshot_id: d.nullable(d.uuid()),
  selection: d.nullable(matchSelectionDecoder),
};
// 识别结果（不含冲突列表）才有 operation_id：已认出时当前对应的那次操作（程序自动对应也有），其他状态为 null。已删除插件的对应靠它撤销。
const matchResultDecoder = d.object({ ...matchResultShape, operation_id: d.nullable(d.uuid()) });
// sources：所有能识别专辑的来源，按识别顺序（MusicBrainz 第一），含停用的；results 只有跑过的来源，按 id 对上。
const identificationSourceDecoder = d.object({
  id: d.string({ min: 1, max: 100 }),
  name: d.string({ max: 200 }),
  enabled: d.boolean(),
  active: d.boolean(),
  // 内置来源与已登记的插件用 SOURCE_INACTIVE_REASONS；还没登记的插件是 source_unavailable 或插件自己的停用原因，按开放字符串解码。
  // removed：插件已删除但这张专辑还留着它的结论，排在已安装来源之后。
  inactive_reason: d.nullable(d.string({ min: 1, max: 200 })),
});
const matchResultsDecoder = d.object({
  recheckable: d.optional(d.boolean()),
  results: d.array(matchResultDecoder, { max: 50 }),
  sources: d.array(identificationSourceDecoder, { max: 50 }),
});
export type IdentificationSourceDTO = d.Infer<typeof identificationSourceDecoder>;
export type ReleaseMatchResultsDTO = d.Infer<typeof matchResultsDecoder>;

// 按名字搜插件的候选（ADR 0012 D12）：外部写法是不可信文本，碟数与曲目数用来和本地对照。
const pluginCandidatesDecoder = d.object({
  source: d.string({ min: 1, max: 100 }),
  release_id: d.uuid(),
  title: d.string({ max: 1000 }),
  artist: d.string({ max: 1000 }),
  local_disc_count: count(),
  local_track_count: count(),
  items: d.array(
    d.object({
      external_id: d.string({ min: 1, max: 128 }),
      title: d.string({ max: 1000 }),
      artist: d.string({ max: 1000 }),
      source_url: d.string({ max: 2048 }),
      // 插件搜索结果常常没有碟数（如 iTunes），曲数也可能缺。
      disc_count: d.nullable(count()),
      track_count: d.nullable(count()),
    }),
    { max: 50 },
  ),
});
/** GET /admin/curation/releases/{id}/plugin-candidates。 */
export const decodePluginCandidates = d.defineDecoder(pluginCandidatesDecoder);
export type PluginCandidatesDTO = d.Infer<typeof pluginCandidatesDecoder>;
/** POST /admin/curation/releases/{id}/match-selection：挑选成功后这一来源的结论（通常为 matched，带 selection）。 */
export const decodeMatchSelection = d.defineDecoder(matchResultDecoder);
export const CONFLICT_CATEGORIES = ["structure", "duration", "text", "identifier", "grouping", "other"] as const;
export type ConflictCategory = (typeof CONFLICT_CATEGORIES)[number];
export type CorrectionState = "active" | "inactive";

const localMatchFieldsDecoder = d.object({
  title: d.optional(matchText), album_artist: d.optional(matchText), artist: d.optional(matchText),
  year: d.optional(d.integer()), edition: d.optional(matchText), release_date: d.optional(matchText),
  label: d.optional(matchText), country: d.optional(matchText), barcode: d.optional(matchText),
  catalog_number: d.optional(matchText), media_type: d.optional(matchText),
});
const localMatchEvidenceDecoder = d.object({
  fields: localMatchFieldsDecoder,
  tracks: d.array(d.object({
    track_id: d.uuid(), disc: count(), position: count(), title: matchText, artist: matchText,
    duration_seconds: d.nullable(d.number({ min: 0 })),
    identifiers: d.array(d.object({ kind: matchText, value: matchText }), { max: d.unbounded }),
  }), { max: d.unbounded }),
});

const conflictPageDecoder = d.object({
  items: d.array(d.object({
    release_id: d.uuid(),
    group_id: d.uuid(),
    directory: d.string({ max: d.unbounded }),
    title: d.string(),
    artist: d.string({ max: d.unbounded }),
    artwork: d.nullable(artworkDecoder),
    categories: d.array(d.oneOf(CONFLICT_CATEGORIES), { max: CONFLICT_CATEGORIES.length }),
    local: d.optional(d.object({
      fields: localMatchFieldsDecoder,
      discs: d.optional(d.array(d.object({ position: count(), track_count: count() }), { max: d.unbounded })),
    })),
    // 已确认不对应的 dismissal 只在 state=dismissed 的列表里出现。
    ...matchResultShape,
  }), { max: MAX_PAGE_ITEMS }),
  pagination: paginationDecoder,
  // total 与各类别只数待处理的冲突；dismissed 是已确认不对应的数目。
  summary: d.object({
    total: count(),
    dismissed: count(),
    categories: d.object({ structure: count(), duration: count(), text: count(), identifier: count(), grouping: count(), other: count() }),
  }),
});
// 模型修正的记录（ADR 0010 第 3 节）：按发行分页，同一发行的字段新的在前。field 是修正层的字段名（album 是专辑名，track_id 不为 null 的 title、artist 是曲目的）；
// before、after 是修正前后的文字（不可信文本）；active 为 false 时这条已不再生效，inactive_reason 写明是哪一种（见 CORRECTION_INACTIVE_REASONS），生效时为 null。
// sources 是逐字出处，四种之一：文件标签（file_id、path、tag，旧编码另有 encoding）、文件路径段（file_id、path、segment）、
// CUE 路径段（file_id、path、cue、cue_segment）、目录路径段（directory、segment）；都带引文 quote。
export const CORRECTION_FIELDS = ["album", "album_artist", "year", "release_date", "label", "genre", "edition", "catalog_number", "barcode", "title", "artist", "isrc", "album_type", "region", "medium", "alias", "group", "lyricist", "composer", "arranger", "conductor", "performer", "producer"] as const;
export type CorrectionField = (typeof CORRECTION_FIELDS)[number];
// 不再生效的原因，多条同时成立时后端按此顺序取第一条：已撤销、有了人工修改、本地文字变了（含目录不在、所在专辑成员变了）、
// 原有依据已失效（同一轮，但扫描依据不符、旧值不过现行字段规则或同字段另一条修正胜出）、这个目录后来又修正了一轮。
export const CORRECTION_INACTIVE_REASONS = ["reverted", "manual", "local_changed", "basis_invalid", "superseded"] as const;
export type CorrectionInactiveReason = (typeof CORRECTION_INACTIVE_REASONS)[number];
const correctionCitationShape = {
  file_id: d.optional(d.string({ min: 1, max: 200 })),
  quote: d.string({ max: d.unbounded }),
  tag: d.optional(d.string({ max: 200 })),
  encoding: d.optional(d.string({ max: 100 })),
  segment: d.optional(d.integer({ min: 0 })),
  cue_segment: d.optional(d.integer({ min: 0 })),
  // 同一标签有多份时是第几份（从 0 起），只在角色署名拆分里出现。
  occurrence_index: d.optional(d.integer({ min: 0 })),
};
const correctionSourceDecoder = d.object({
  ...correctionCitationShape, path: d.optional(matchText), directory: d.optional(matchText), cue: d.optional(matchText),
});
const correctionCheckDecoder = d.object({
  target: matchText, field: matchText, value: matchText,
  source: d.object({ ...correctionCitationShape, directory_id: d.optional(matchText) }),
  repaired: d.boolean(), unverified: d.optional(d.boolean()), parts: d.optional(matchStrings), joins: d.optional(matchStrings),
  accepted: d.boolean(), reason: d.optional(matchText), scan_value: matchText, different: d.boolean(),
});
const correctionEntryDecoder = d.object({
  track_title: d.nullable(matchText),
  model: d.nullable(matchText),
  review_basis: d.nullable(d.array(correctionCheckDecoder, { max: d.unbounded })),
  track_id: d.nullable(d.uuid()),
  field: d.oneOf(CORRECTION_FIELDS),
  before: d.string({ max: d.unbounded }),
  after: d.string({ max: d.unbounded }),
  directory_key: d.string({ min: 1, max: 200 }),
  operation_id: d.uuid(),
  active: d.boolean(),
  inactive_reason: d.nullable(d.oneOf(CORRECTION_INACTIVE_REASONS)),
  sources: d.array(correctionSourceDecoder, { max: 50 }),
});
const correctionPageDecoder = d.object({
  items: d.array(
    d.object({ release_id: d.uuid(), group_id: d.uuid(), title: d.string({ max: d.unbounded }), artist: d.string({ max: d.unbounded }), artwork: d.nullable(artworkDecoder), fields: d.array(correctionEntryDecoder, { max: d.unbounded }) }),
    { max: MAX_PAGE_ITEMS },
  ),
  pagination: paginationDecoder,
  summary: d.object({ active: count(), inactive: count() }),
});
/** GET /admin/curation/corrections：模型修正过的发行，分页。 */
export const decodeCorrectionPage = d.defineDecoder(correctionPageDecoder);
export type CorrectionPageDTO = d.Infer<typeof correctionPageDecoder>;
export type CorrectionEntryDTO = d.Infer<typeof correctionEntryDecoder>;
export type CorrectionSourceDTO = d.Infer<typeof correctionSourceDecoder>;
// 撤销修正的结果：reverted 是撤掉的操作数；skipped 是没撤成的操作（例如 revert_conflict：之后又有别的修改接管）。
const correctionRevertDecoder = d.object({
  reverted: count(),
  skipped: d.array(d.object({ operation_id: d.uuid(), code: d.string({ min: 1, max: 64 }) }), { max: d.unbounded }),
  next_cursor: d.nullable(d.string({ max: 500 })),
});
/** POST /admin/curation/corrections/revert：按发行或全部撤销模型修正。 */
export const decodeCorrectionRevert = d.defineDecoder(correctionRevertDecoder);
export type CorrectionRevertDTO = d.Infer<typeof correctionRevertDecoder>;

/** 冲突的处理状态：待处理（默认）或已确认不对应。 */
export const CONFLICT_STATES = ["open", "dismissed"] as const;
export type ConflictState = (typeof CONFLICT_STATES)[number];

// 外部编号点名：预览写明认到哪一层（选定后都是 release；release_group 只出现在旧记录）、外部专辑的展示信息（不可信文本）与会改动的字段。
const externalSummaryDecoder = d.object({
  label: d.optional(matchText),
  local_disc_count: d.optional(count()),
  local_track_count: d.optional(count()),
  disc_count: d.optional(d.integer({ min: 0 })),
  track_count: d.optional(d.integer({ min: 0 })),
  title: d.string({ max: 1000 }),
  artist: d.string({ max: 1000 }),
  date: d.string({ max: 32 }),
  country: d.string({ max: 32 }),
});
// 插件点名没有 MusicBrainz 编号：matched_mbid、mbid 只在 MB 时出现；source、external_id 回显请求。
const externalMatchPreviewDecoder = d.object({
  source: d.optional(d.string({ min: 1, max: 100 })),
  external_id: d.optional(d.string({ min: 1, max: 128 })),
  target: d.string({ max: 64 }),
  edition: externalSummaryDecoder,
  level: d.oneOf(["release", "release_group"] as const),
  matched_mbid: d.optional(d.string({ max: 64 })),
  changes: d.nullable(d.array(d.object({ field: d.string({ min: 1, max: 100 }) }), { max: 200 })),
});
/** POST /admin/curation/releases/{id}/external-match/preview。 */
export const decodeExternalMatchPreview = d.defineDecoder(externalMatchPreviewDecoder);
export type ExternalMatchPreviewDTO = d.Infer<typeof externalMatchPreviewDecoder>;
const externalMatchResultDecoder = d.object({
  release_id: d.uuid(),
  entity: d.string({ max: 32 }),
  source: d.optional(d.string({ min: 1, max: 100 })),
  external_id: d.optional(d.string({ min: 1, max: 128 })),
  mbid: d.optional(d.string({ max: 64 })),
  operation_id: d.optional(d.uuid()),
  operation_ids: d.nullable(d.array(d.uuid(), { max: 50 })),
  level: d.oneOf(["release", "release_group"] as const),
  matched_mbid: d.optional(d.string({ max: 64 })),
  message: d.string({ max: 1000 }),
});
/** POST /admin/curation/releases/{id}/external-match。 */
export const decodeExternalMatchResult = d.defineDecoder(externalMatchResultDecoder);
export type ExternalMatchResultDTO = d.Infer<typeof externalMatchResultDecoder>;
/** POST /admin/curation/releases/{id}/match-dismissal：确认不对应的操作。 */
export const decodeMatchDismissal = d.defineDecoder(d.object({ operation_id: d.uuid() }));

/** GET /admin/curation/conflicts：有冲突的专辑，分页。 */
export const decodeConflictPage = d.defineDecoder(conflictPageDecoder);
export type ConflictPageDTO = d.Infer<typeof conflictPageDecoder>;

// 未匹配：程序查过、外部没有找到候选的专辑。查询经过（method、mode、fingerprint）是后端结论的原始字符串，按开放字符串解码；
// 没有候选时 snapshot_id 通常为 null，确认不对应改用 file_digest 绑定看到的那批文件。
const searchPageInfoShape = {
  count: d.nullable(count()), offset: d.nullable(count()), limit: count(), returned: count(), complete: d.boolean(),
};
const searchPageDecoder = d.object({
  ...searchPageInfoShape, kind: matchText, query: d.optional(fieldJSONDecoder),
  parts: d.optional(d.array(d.object({ ...searchPageInfoShape, query: matchText }), { max: d.unbounded })),
  release_counts: d.optional(d.record(count())), ids: d.optional(matchStrings),
  canonical: d.optional(d.boolean()), relaxed: d.optional(d.boolean()),
});
const unmatchedPageDecoder = d.object({
  items: d.array(
    d.object({
      release_id: d.uuid(),
      group_id: d.uuid(),
      title: d.string(),
      artist: d.string({ max: d.unbounded }),
      directory: d.string({ max: d.unbounded }),
      source: d.string({ min: 1, max: 100 }),
      status: d.oneOf(["unmatched"] as const),
      reason: matchResultShape.reason,
      conflicts: matchResultShape.conflicts,
      candidates: matchResultShape.candidates,
      local: localMatchEvidenceDecoder,
      search_pages: d.nullable(d.array(searchPageDecoder, { max: d.unbounded })),
      blocked: d.nullable(d.array(d.object({ external_id: d.uuid(), conflicts: d.nullable(matchStrings) }), { max: d.unbounded })),
      skipped_sources: d.nullable(d.record(matchText)),
      checked_at: d.nullable(d.timestamp()),
      snapshot_id: d.nullable(d.uuid()),
      file_digest: d.nullable(d.string({ max: 128 })),
      track_count: d.integer({ min: 0 }),
      disc_count: d.integer({ min: 0 }),
      discs: d.array(d.object({ position: d.integer({ min: 0 }), track_count: d.integer({ min: 0 }) }), { max: 200 }),
      barcode: d.nullable(d.string({ max: 4096 })),
      catalog_number: d.nullable(d.string({ max: 4096 })),
      has_disc_id: d.boolean(),
      method: d.nullable(d.string({ max: 64 })),
      mode: d.nullable(d.string({ max: 64 })),
      fingerprint: d.nullable(d.string({ max: 64 })),
      artwork: d.nullable(artworkDecoder),
      dismissal: d.nullable(matchDismissalDecoder),
    }),
    { max: MAX_PAGE_ITEMS },
  ),
  pagination: paginationDecoder,
  // total 是未处理的张数，dismissed 是已确认不对应的张数；都不随分页与状态筛选变化。
  summary: d.object({ total: d.integer({ min: 0 }), dismissed: d.integer({ min: 0 }) }),
});
/** GET /admin/curation/unmatched：未匹配的专辑，分页。 */
export const decodeUnmatchedPage = d.defineDecoder(unmatchedPageDecoder);
export type UnmatchedPageDTO = d.Infer<typeof unmatchedPageDecoder>;
export type MatchCandidateDTO = d.Infer<typeof matchCandidateDecoder>;
const sourceCreditDecoder = d.object({ ArtistID: d.string(), Name: matchText, JoinPhrase: matchText });
const sourceCredits = d.array(sourceCreditDecoder, { max: d.unbounded });
const matchVerificationDecoder = d.object({
  method: d.optional(matchText), direct: d.optional(d.boolean()), contradicted: d.optional(d.boolean()),
  local_tracks: d.optional(count()), external_tracks: d.optional(count()), comparable: d.optional(count()), within: d.optional(count()),
  title_match: d.optional(d.boolean()), artist_match: d.optional(d.boolean()),
  matched_track_titles: d.optional(count()), comparable_track_titles: d.optional(count()),
  conflicts: d.optional(matchStrings), accepted_differences: d.optional(matchStrings),
  differences: d.optional(d.array(d.object({ disc: count(), position: count(), difference_ms: d.integer() }), { max: d.unbounded })),
});
/** GET /admin/curation/releases/{id}/match-candidates/{external_id}：候选编号与本页曲目属于同一快照。 */
export const decodeMatchCandidateEvidence = d.defineDecoder(d.object({
  release_id: d.uuid(), snapshot_id: d.uuid(), source: d.string(), external_id: d.uuid(),
  candidate: matchCandidateDecoder,
  verification: d.optional(matchVerificationDecoder),
  tag_text: d.optional(d.object({ title_match: d.boolean(), artist_match: d.boolean(), comparable: count(), matches: count() })),
  labels: d.optional(d.array(d.object({ Name: matchText, CatalogNumber: matchText }), { max: d.unbounded })),
  group: d.optional(d.object({ ID: d.string(), Title: matchText, PrimaryType: matchText, FirstReleaseDate: matchText, SecondaryTypes: d.nullable(matchStrings) })),
  disambiguation: d.optional(matchText),
  recording: d.optional(d.object({
    ID: d.string(), Title: matchText, LengthMS: d.nullable(count()),
    Artists: d.nullable(sourceCredits), ISRCs: d.nullable(matchStrings), Releases: d.nullable(d.array(d.object({}), { max: 0 })),
  })),
  tracklist_status: d.oneOf(["complete", "partial", "unavailable"] as const),
  discs: d.array(d.object({
    position: count(), track_count: count(), saved_tracks: count(), format: matchText, title: d.optional(matchText), disc_ids: d.optional(matchStrings),
  }), { max: d.unbounded }),
  items: d.array(d.object({
    disc: count(), position: count(), title: matchText, length_ms: d.nullable(count()), number: d.optional(matchText), id: d.optional(d.uuid()),
    artist_credits: d.optional(sourceCredits), recording_id: d.optional(d.uuid()), recording_title: d.optional(matchText),
    isrcs: d.optional(matchStrings), difference_ms: d.optional(d.integer()),
  }), { max: MAX_PAGE_ITEMS }),
  pagination: paginationDecoder,
}));
/** GET /admin/curation/releases/{id}/match-results：按来源排序，没有记录时为空数组。 */
export const decodeReleaseMatchResults = d.defineDecoder(matchResultsDecoder);
export type ReleaseMatchResultDTO = d.Infer<typeof matchResultDecoder>;
export type MatchReleaseSummaryDTO = d.Infer<typeof releaseSummaryDecoder>;

/**
 * “整理艺人”的全量队列（ADR 0009 第 7 节）：把没对上 MusicBrainz 的艺人逐个联网查找，专辑艺人在前，合辑各首的艺人在后。
 * idle 是还没开始过，running 是在查，stopped 是停了（未处理的保留，再开始时接着查）。额度用完时仍是 running，retry_at 是下一个本地日界。
 * 整理用的模型与管家的网页搜索都配好时 configured 才为 true；按钮能不能点看 can_start、can_stop。
 */
export const ARTIST_WEB_QUEUE_STATES = ["idle", "running", "stopped"] as const;
const artistWebQueueDecoder = d.object({
  configured: d.boolean(),
  can_start: d.boolean(),
  can_stop: d.boolean(),
  state: d.oneOf(ARTIST_WEB_QUEUE_STATES),
  generation: count(),
  total: count(),
  queued: count(),
  running: count(),
  processed: count(),
  retry_at: d.nullable(d.timestamp()),
});
/** GET/POST/DELETE /admin/curation/artist-web-search：读取、开始或接续、停止，都返回队列的状态。 */
export const decodeArtistWebQueue = d.defineDecoder(artistWebQueueDecoder);
export type ArtistWebQueueDTO = d.Infer<typeof artistWebQueueDecoder>;

/**
 * “模型补全”全量队列（管理员手动启停，艺人简介与专辑介绍共用）：processed 为本轮已处理的项；
 * run_* 是本轮已用的工具调用与 token 及整轮上限；stop_reason 为停止的原因（管理员停止、整轮额度用完、做完），没停过时为 null。
 */
export const DESCRIPTION_MODEL_QUEUE_STATES = ["idle", "running", "stopped"] as const;
const descriptionModelQueueDecoder = d.object({
  configured: d.boolean(),
  can_start: d.boolean(),
  can_stop: d.boolean(),
  state: d.oneOf(DESCRIPTION_MODEL_QUEUE_STATES),
  generation: count(),
  total: count(),
  queued: count(),
  running: count(),
  processed: count(),
  retry_at: d.nullable(d.timestamp()),
  run_tool_calls: count(),
  run_tokens: count(),
  run_tool_call_limit: d.integer({ min: 1 }),
  run_token_limit: d.integer({ min: 1 }),
  stop_reason: d.nullable(d.oneOf(["admin", "run_limit", "done"] as const)),
});
/** GET/POST/DELETE /admin/curation/description-model：读取、开始或接续、停止，都返回队列的状态。 */
export const decodeDescriptionModelQueue = d.defineDecoder(descriptionModelQueueDecoder);
export type DescriptionModelQueueDTO = d.Infer<typeof descriptionModelQueueDecoder>;

// 批次：一段连续的后台工作；closed_at 为空表示还在进行。改动数与已撤销数由后端按操作记录统计。
const batchDecoder = d.object({
  closed_at: d.nullable(d.timestamp()),
  id: d.uuid(),
  opened_at: d.timestamp(),
  operations: count(),
  reverted: count(),
  tier: d.oneOf(["program", "model"] as const),
});
const batchPageDecoder = d.object({ items: d.array(batchDecoder, { max: MAX_PAGE_ITEMS }), pagination: paginationDecoder });

// 范围撤销的一段：reverted 只算这次调用实际撤销的；skipped 的 code 是开放集合（撤销冲突、已撤销，也可能是临时性失败），
// 只约束形状，未知的码有兜底文案。next_cursor 为 null 表示做完。
const scopeRevertDecoder = d.object({
  next_cursor: d.nullable(d.string({ min: 1, max: 200 })),
  reverted: count(),
  skipped: d.array(d.object({ operation_id: d.uuid(), code: d.string({ min: 1, max: 64, pattern: /^[a-z0-9_]+$/ }) }), { max: MAX_PAGE_ITEMS }),
});

// 标记里展示用的值：按主题有不同的形状（字段的意图、外部封面歌词的来源与编号、外部对应的来源与编号、归组的目标专辑），
// 全部是不可信文本。这里只约束为有界的 JSON 对象并原样保留，展示时按已知的键取值。
export type SuppressionValue = { readonly [key: string]: JsonValue };
type JsonValue = string | number | boolean | null | readonly JsonValue[] | { readonly [key: string]: JsonValue };
const MAX_VALUE_DEPTH = 4;
const MAX_VALUE_TEXT = 4096;
function jsonValue(input: unknown, path: string, depth: number): JsonValue {
  if (input === null || typeof input === "boolean") return input;
  if (typeof input === "number") return d.number()(input, path);
  if (typeof input === "string") return d.string({ max: MAX_VALUE_TEXT })(input, path);
  if (depth >= MAX_VALUE_DEPTH) throw new d.DecodeError(path, "嵌套太深");
  if (Array.isArray(input)) {
    if (input.length > 100) throw new d.DecodeError(path, "列表太长");
    return input.map((item, index) => jsonValue(item, `${path}[${index}]`, depth + 1));
  }
  if (typeof input === "object") {
    const entries = Object.entries(input);
    if (entries.length > 50) throw new d.DecodeError(path, "键太多");
    return Object.fromEntries(entries.map(([key, value]) => [key, jsonValue(value, `${path}.${key}`, depth + 1)]));
  }
  throw new d.DecodeError(path, "不是 JSON 值");
}
const suppressionValueDecoder: d.Decoder<SuppressionValue> = (input, path) => {
  if (typeof input !== "object" || input === null || Array.isArray(input)) throw new d.DecodeError(path, "应为对象");
  return jsonValue(input, path, 0) as SuppressionValue;
};

const suppressionDecoder = d.object({
  created_at: d.timestamp(),
  created_by: d.uuid(),
  id: d.uuid(),
  operation_id: d.nullable(d.uuid()),
  subject: d.string({ min: 1, max: 64, pattern: /^[a-z0-9_]+$/ }),
  target_id: d.uuid(),
  target_type: d.oneOf(["release", "track", "release_group", "artist"] as const),
  value: suppressionValueDecoder,
  value_hash: d.string({ min: 1, max: 128 }),
});
const suppressionPageDecoder = d.object({ items: d.array(suppressionDecoder, { max: MAX_PAGE_ITEMS }), pagination: paginationDecoder });

// 例外（M7 D）：后台审查没通过或转人工的一项提案。input 是提出时的工具输入（只取已知的键），preview.changes 是各项的前值与后值；
// 外部来的文字（候选标题、外部编号、审查理由）都是不可信文本。status：open 等处理，accepting 是某位管理员正在采纳（中断后由他续做）。
const jsonDecoder: d.Decoder<JsonValue> = (input, path) => jsonValue(input, path, 0);
export const SUGGESTION_REASONS = ["review_rejected", "review_uncertain", "verification_declined", "no_evidence", "unverified_fact"] as const;
const exceptionChangeDecoder = d.object({ after: jsonDecoder, before: jsonDecoder, field: d.string({ min: 1, max: 64 }) });
const exceptionDecoder = d.object({
  conversation_id: d.nullable(d.uuid()),
  created_at: d.timestamp(),
  decided_at: d.nullable(d.timestamp()),
  decided_by: d.nullable(d.uuid()),
  id: d.uuid(),
  input: suppressionValueDecoder,
  // release_merge（M7 H）：两个本地发行对上同一个外部发行，模型提出整张并入。artist_identity：网络搜索给没有外部对应的艺人提出的身份候选。
  // verify_*（整理链 E）：同位署名是否同一身份、两个艺人是否合并、名字是否错字的核对判断。
  kind: d.oneOf(["release_match", "recording_match", "release_merge", "artist_identity", "verify_artist_credit", "verify_artist_merge", "verify_name"] as const),
  // 目标是发行时有 release，是艺人时有 artist（另一个为 null）。
  artist: d.nullable(d.object({ id: d.uuid(), name: d.string({ max: d.unbounded }) })),
  operation_ids: d.array(d.uuid(), { max: 16 }),
  pending_item_id: d.uuid(),
  preview: d.object({ changes: d.array(exceptionChangeDecoder, { max: 100 }) }),
  release: d.nullable(d.object({ artist: d.string({ max: d.unbounded }), id: d.uuid(), title: d.string({ max: d.unbounded }) })),
  // 整理链 E 起例外改为“未采用的建议”：审查之前就结束的（没有佐证、事实无法核实等）没有 review。
  review: d.nullable(
    d.object({
      decision: d.oneOf(["rejected", "needs_human_confirmation"] as const),
      id: d.uuid(),
      model: d.string({ max: 200 }),
      reasons: d.array(d.string({ max: d.unbounded }), { max: 50 }),
      risk: d.nullable(d.oneOf(["low", "medium", "high"] as const)),
      source: d.oneOf(["model", "policy"] as const),
    }),
  ),
  // 没采用的原因；reasons 是给人看的理由（不可信文本），evidence 是后端取到的佐证；can_accept 为 false 的只能查看（例如判断为写法差异）。
  reason_code: d.oneOf(SUGGESTION_REASONS),
  reasons: d.array(d.string({ max: d.unbounded }), { max: 50 }),
  evidence: jsonDecoder,
  can_accept: d.boolean(),
  // superseded：同一位艺人的另一个身份候选被采纳，这一条随之关闭。
  status: d.oneOf(["open", "accepting", "accepted", "declined", "superseded"] as const),
  tool: d.oneOf(["resolve_release_match", "correct_release", "correct_track", "merge_releases", "resolve_artist_identity", "submit_artist_media", "submit_verification", "observation"] as const),
  // 曲目字段的提案（M7 I）带曲目（提出时的有效标题）。
  track: d.optional(d.object({ id: d.uuid(), title: d.string({ max: d.unbounded }) })),
});
const exceptionPageDecoder = d.object({
  items: d.array(exceptionDecoder, { max: MAX_PAGE_ITEMS }),
  page: d.integer({ min: 1 }),
  page_size: d.integer({ min: 1, max: MAX_PAGE_ITEMS }),
  total: d.integer({ min: 0 }),
});
const exceptionAcceptedDecoder = d.object({ exception: exceptionDecoder, operation_ids: d.array(d.uuid(), { max: 16 }) });
const exceptionDeclinedDecoder = d.object({ exception: exceptionDecoder });

// 自动整理的会话（M7 D）：归当前管理员、模式固定 steward；打开、接回与续聊用管家的会话接口。item_counts 是这个会话领取过的待定项按状态的数目（没有的状态不出现）。
const itemCount = () => d.optional(count());
const curationConversationDecoder = d.object({
  created_at: d.timestamp(),
  id: d.uuid(),
  item_counts: d.object({ in_progress: itemCount(), resolved: itemCount(), shelved: itemCount(), waiting_human: itemCount(), waiting_model: itemCount() }),
  kind: d.literal("curation"),
  last_read_at: d.nullable(d.timestamp()),
  last_run_finished_at: d.nullable(d.timestamp()),
  mode: d.literal("steward"),
  model: d.string(),
  pending_item_count: count(),
  run_status: d.oneOf(["idle", "running", "awaiting_confirmation"] as const),
  status: d.oneOf(["idle", "running"] as const),
  title: d.string(),
  unread: d.boolean(),
  updated_at: d.timestamp(),
});
const curationConversationPageDecoder = d.object({ items: d.array(curationConversationDecoder, { max: MAX_PAGE_ITEMS }), pagination: paginationDecoder });

export const decodeCurationSettings = d.defineDecoder(settingsDecoder);
export const decodeCurationSources = d.defineDecoder(sourcesDecoder);
export const decodeCurationSource = d.defineDecoder(sourceDecoder);
export const decodeCurationProgress = d.defineDecoder(progressDecoder);
// 当前仍生效的模型修正：修正过的发行数与写入的字段数。按需读取，不随进度轮询。
const correctionSummaryDecoder = d.object({ corrected_releases: count(), written_fields: count() });
export const decodeCorrectionSummary = d.defineDecoder(correctionSummaryDecoder);
export type CorrectionSummaryDTO = d.Infer<typeof correctionSummaryDecoder>;
/** POST /admin/curation/model/retry：手动测试一次连接，返回更新后的模型层状态。 */
export const decodeCurationModelRetry = d.defineDecoder(modelProgressDecoder);
export const decodeCurationBatch = d.defineDecoder(batchDecoder);
export const decodeCurationBatchPage = d.defineDecoder(batchPageDecoder);
export const decodeScopeRevert = d.defineDecoder(scopeRevertDecoder);

// “放宽规则匹配”（design 1.7）：程序接受了软差异，或同组几版都对得上只认到组的自动匹配，按发行去重。
// version_uncertain 指接受的差异含条码、目录号或介质，或同组多版通过后认到组。
export const RELAXED_SCOPES = ["all", "version_uncertain"] as const;
export type RelaxedScope = (typeof RELAXED_SCOPES)[number];
const relaxedCountsDecoder = d.object({ all: count(), version_uncertain: count() });
// artist_credit 和 label_info 保存 MusicBrainz 的原始条目，字段由上游决定。
const externalEditionDecoder = d.object({
  title: d.nullable(matchText), date: d.nullable(matchText), country: d.nullable(matchText), barcode: d.nullable(matchText),
  artist_credit: d.nullable(d.array(d.record(fieldJSONDecoder), { max: d.unbounded })),
  label_info: d.nullable(d.array(d.record(fieldJSONDecoder), { max: d.unbounded })),
  media: d.nullable(d.array(d.object({ position: d.nullable(count()), format: d.nullable(matchText), track_count: d.nullable(count()) }), { max: d.unbounded })),
});
const relaxedMatchDecoder = d.object({
  operation_id: d.uuid(), object_type: d.oneOf(["release", "release_group_match"]), external_id: d.uuid(),
  source: matchText, relaxed: d.boolean(), method: d.nullable(matchText), rule: d.nullable(matchText), basis: d.nullable(matchText),
  external: d.nullable(externalSummaryDecoder), external_edition: d.nullable(externalEditionDecoder),
  verification: d.nullable(matchVerificationDecoder), local: localMatchEvidenceDecoder,
  artwork: d.nullable(artworkDecoder),
  release_id: d.uuid(),
  group_id: d.uuid(),
  title: d.string({ max: 1000 }),
  artist: d.string({ max: 1000 }),
  accepted_differences: d.array(d.string({ min: 1, max: 100 }), { max: 50 }),
  version_uncertain: d.boolean(),
  level: d.oneOf(["release", "release_group"] as const),
  checked_at: d.timestamp(),
});
const relaxedMatchPageDecoder = d.object({
  items: d.array(relaxedMatchDecoder, { max: MAX_PAGE_ITEMS }),
  pagination: d.object({ page: d.integer({ min: 1 }), page_size: d.integer({ min: 1, max: 100 }), total: count() }),
});
// 撤销的一段（至多 100 张发行）：affected_releases 是这一段至少撤掉一项的发行数，reverted 是撤掉的操作条数。
const relaxedRevertDecoder = d.object({
  affected_releases: count(),
  reverted: count(),
  next_cursor: d.nullable(d.string({ min: 1, max: 200 })),
  skipped: d.array(d.object({ operation_id: d.uuid(), code: d.string({ min: 1, max: 64, pattern: /^[a-z0-9_]+$/ }) }), { max: d.unbounded }),
});
/** GET /admin/curation/relaxed-matches/counts */
export const decodeRelaxedMatchCounts = d.defineDecoder(relaxedCountsDecoder);
/** GET /admin/curation/relaxed-matches?scope=&page=&page_size= */
export const decodeRelaxedMatchPage = d.defineDecoder(relaxedMatchPageDecoder);
/** POST /admin/curation/relaxed-matches/revert */
export const decodeRelaxedRevert = d.defineDecoder(relaxedRevertDecoder);
export type RelaxedMatchCountsDTO = d.Infer<typeof relaxedCountsDecoder>;
export type RelaxedMatchDTO = d.Infer<typeof relaxedMatchDecoder>;
export type RelaxedMatchPageDTO = d.Infer<typeof relaxedMatchPageDecoder>;
export type RelaxedRevertDTO = d.Infer<typeof relaxedRevertDecoder>;
export const decodeSuppressionPage = d.defineDecoder(suppressionPageDecoder);
export const decodeCurationExceptionPage = d.defineDecoder(exceptionPageDecoder);
export const decodeCurationExceptionAccepted = d.defineDecoder(exceptionAcceptedDecoder);
export const decodeCurationExceptionDeclined = d.defineDecoder(exceptionDeclinedDecoder);
export const decodeCurationConversationPage = d.defineDecoder(curationConversationPageDecoder);

// 发行的本地分类（整理链 A）：同一快照的计数，四类之和等于 total；versions 是本地规则与外部识别规则的版本。
const classificationsDecoder = d.object({
  releases: d.object({ has_gaps: count(), insufficient: count(), local_complete: count(), tagged_id: count(), total: count() }),
  versions: d.object({ external_match_rule: d.integer({ min: 1 }), local_rule: d.integer({ min: 1 }) }),
});
export const decodeCurationClassifications = d.defineDecoder(classificationsDecoder);

export type CurationSettingsDTO = d.Infer<typeof settingsDecoder>;
export type CurationSourceDTO = d.Infer<typeof sourceDecoder>;
export type CurationSourcesDTO = d.Infer<typeof sourcesDecoder>;
export type CurationProgressDTO = d.Infer<typeof progressDecoder>;
export type CorrectionProgressDTO = d.Infer<typeof correctionProgressDecoder>;
export type CurationQueueDTO = CurationProgressDTO["queues"][number];
export type CurationClassificationsDTO = d.Infer<typeof classificationsDecoder>;
export type CurationModelProgressDTO = d.Infer<typeof modelProgressDecoder>;
export type CurationExceptionDTO = d.Infer<typeof exceptionDecoder>;
export type CurationExceptionPageDTO = d.Infer<typeof exceptionPageDecoder>;
export type CurationExceptionChangeDTO = d.Infer<typeof exceptionChangeDecoder>;
export type CurationConversationDTO = d.Infer<typeof curationConversationDecoder>;
export type CurationConversationPageDTO = d.Infer<typeof curationConversationPageDecoder>;
export type { JsonValue };
export type CurationBatchDTO = d.Infer<typeof batchDecoder>;
export type CurationBatchPageDTO = d.Infer<typeof batchPageDecoder>;
export type ScopeRevertDTO = d.Infer<typeof scopeRevertDecoder>;
export type SuppressionDTO = d.Infer<typeof suppressionDecoder>;
export type SuppressionPageDTO = d.Infer<typeof suppressionPageDecoder>;

export const decodeRetryCount = d.defineDecoder(d.object({ count: count() }));
// 全库重做的确认框只写数量（R7）：各按钮涉及多少，模型与外部查询能不能用，进行中的全库重扫。
export const decodeRedoPreview = d.defineDecoder(d.object({
  corrections: d.object({ scopes: count() }),
  // excluded：人工选定、驳回，管家写的，以及靠模型找到或认定的，全部重新查询也不动。
  query: d.object({ unsettled: count(), all: count(), excluded: count(), available: d.boolean(), reason: d.nullable(d.string({ max: 500 })) }),
  // untraceable：找不到当初执行的操作、没法重判的模型结论。
  judgement: d.object({ unsettled: count(), all: count(), untraceable: count() }),
  model: d.object({ available: d.boolean(), reason: d.nullable(d.string({ max: 500 })) }),
  // 全新重做要撤销的操作数，与开始前的整库备份能不能做（不能做时不能开始全新重做）。
  reset: d.object({ operations: count() }),
  backup: d.object({ available: d.boolean(), reason: d.nullable(d.string({ max: 500 })) }),
  run: d.nullable(redoRunDecoder),
}));
export type RedoPreviewDTO = ReturnType<typeof decodeRedoPreview>;
export const decodeJudgementRedo = d.defineDecoder(d.object({ count: count(), reopened: count(), rejudged: count() }));
export const decodeRedoRun = d.defineDecoder(d.object({ run: redoRunDecoder }));

export const decodeShelvedPage = d.defineDecoder(d.object({
  items: d.array(d.object({
    id: d.uuid(), release_id: d.uuid(), title: d.string(), artist: d.string(),
    reason: d.string(), detail: d.string(), shelved_at: d.timestamp(),
  }), { max: MAX_PAGE_ITEMS }),
  pagination: paginationDecoder,
}));
