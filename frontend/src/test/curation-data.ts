import {
  CONFLICT_CATEGORIES,
  PROGRAM_QUEUE_IDS,
  decodeRedoRun,
  type CorrectionPageDTO,
  type CorrectionProgressDTO,
  type CorrectionSummaryDTO,
  type ConflictPageDTO, type UnmatchedPageDTO,
  type CurationClassificationsDTO,
  type CurationConversationDTO,
  type CurationExceptionDTO,
  type CurationModelProgressDTO,
  type CurationProgressDTO,
  type CurationQueueDTO,
  type CurationSettingsDTO,
  type CurationSourceDTO,
  type ProgramState,
  type RedoPreviewDTO,
  type RedoRunDTO,
  type decodeReleaseMatchResults,
  type PluginCandidatesDTO,
  type ReleaseMatchResultDTO,
  type RelaxedMatchDTO,
  type SuppressionDTO,
} from "../features/curation/api/decoders";
import { sampleBody } from "./api-samples";
import { failure, releaseDetailFor, type ApiResult } from "./catalog-data";
import { operationsOf, respondToRevert, type GovernanceData } from "./governance-data";

// 自动整理管理员接口的有状态替身（Vitest 与 Playwright 共用，只依赖纯模块）。
// 批次的改动数与已撤销数由 governance 替身里的操作记录推出，范围撤销复用同一套单条撤销，
// 所以设置页、操作记录与“不再提出”三处看到的结果一致。

export type CurationData = {
  /** 操作记录（批次计数与范围撤销用）；默认替身没有时批次都是空的。 */
  governance: GovernanceData | null;
  settings: CurationSettingsDTO;
  sources: CurationSourceDTO[];
  /** 后台的内存状态（服务器的 state）；为 null 时按设置推出（开着 → idle 或 paused，关着 → disabled）。 */
  state: ProgramState | null;
  releases: CurationProgressDTO["releases"];
  batches: { id: string; openedAt: string; closedAt: string | null }[];
  suppressions: SuppressionDTO[];
  /** 范围撤销每段的条数（后端是 100；测试调小以覆盖分段）。 */
  revertPageSize: number;
  /** 服务器上的指纹工具能不能用（不能用时 AcoustID 显示 fingerprint_unavailable）。 */
  fingerprintAvailable: boolean;
  bundledKeyRejected: boolean;
  /** 模型层（M7 D）：状态为 null 时按设置推出（关着 disabled、暂停 paused，否则 idle）；今天的用量、各状态的项数。 */
  model: {
    state: CurationModelProgressDTO["state"] | null;
    unavailableReason: CurationModelProgressDTO["unavailable_reason"];
    effectiveModel: string;
    today: { input_tokens: number; output_tokens: number; cached_input_tokens?: number; cache_write_tokens?: number };
    items: CurationModelProgressDTO["items"];
    /** 同时在跑的项数；不设时为 0。 */
    running?: number;
    /** 模型暂停（ADR 0009 第 6.5 节）；不设时没有暂停。 */
    pause?: { kind: NonNullable<CurationModelProgressDTO["pause_kind"]>; detail: string | null; retryAt: string | null };
    /** 能不能手动测试连接；不设时为 false。 */
    canRetry?: boolean;
    /** 整理模型的上下文长度（检测结果）；给出时按它封顶单次发送。 */
    contextWindow?: number;
    /** 收到的“测试模型连接”请求数。 */
    retries?: number;
  };
  /** 例外（新的在前）与当前管理员名下的自动整理会话。 */
  exceptions: CurationExceptionDTO[];
  conversations: CurationConversationDTO[];
  counter: number;
  /** 本地分类的计数（整理链 A）；为 null 时全部算“有缺口”。 */
  classifications: CurationClassificationsDTO["releases"] | null;
  /** 有冲突的专辑（ADR 0009 第 6.3 节）：默认没有；挑选一张后从这里移除。 */
  conflicts: ConflictPageDTO["items"];
  /** 未匹配的专辑：默认没有；点名成功后由测试移除，确认不对应后带 dismissal。 */
  unmatched: UnmatchedPageDTO["items"];
  /** 已登记发行的外部识别结果，可由后端样本设置。 */
  matchResults: Map<string, ReturnType<typeof decodeReleaseMatchResults>>;
  pluginCandidates: Map<string, PluginCandidatesDTO>;
  matchUndo: Map<string, { releaseId: string; restore: () => void }>;
  /** 放宽规则匹配（design 1.7）：默认没有；整批撤销后从这里移除。每张算一条可撤销的操作。 */
  relaxed: RelaxedMatchDTO[];
  /** 放宽规则匹配撤销：幂等键对应的范围（同键换范围回 409）。 */
  relaxedReverts: Map<string, string>;
  /** 五条程序队列（整理链 B）；为 null 时都空闲、已排空。 */
  queues: CurationQueueDTO[] | null;
  /**
   * 模型修正（ADR 0010 第 3 节）：进度计数与修正过的发行，默认都没有。
   * 撤销把对应发行的字段标为不再生效并按仍生效的重算两个计数；记下撤销、重试与重填的请求。
   */
  corrections: {
    progress: CorrectionProgressDTO;
    /** 仍生效的修正总数（修正汇总接口）；默认按 items 重算，用例也可直接设定。 */
    summary: CorrectionSummaryDTO;
    items: CorrectionPageDTO["items"];
    reverts: { key: string | null; body: unknown }[];
    retries: number;
    refills: string[];
    /** 全部撤销每页最多撤几张发行（后端按操作每页 50 个）；用例调小以走到续页。 */
    revertPage: number;
  };
  /** 确认框的计数和最近一次全库重扫，由用例设置；进行中的重扫也出现在预览里。 */
  redo: Pick<RedoPreviewDTO, "reset" | "backup" | "corrections" | "query" | "judgement"> & {
    run: RedoRunDTO | null;
    rejudged: number;
  };
};

const NO_CORRECTIONS: CorrectionProgressDTO = { waiting: 0, in_progress: 0, shelved: 0, rejection_rate: null, pause_reason: null, reason_detail: null, redo_waiting: 0 };

const ADMIN = { id: "00000000-0000-4000-8000-000000000002", username: "curator" };
const ADMIN_BY = { kind: "user" as const, user: ADMIN, model: null };
/** 选定候选的操作编号（撤销对应用）。 */
const matchOperation = (data: CurationData) => `00000000-0000-4000-8000-ca${String(++data.counter).padStart(10, "0")}`;

export function curationDataOf(governance: GovernanceData | null = null): CurationData {
  return {
    governance,
    settings: { active: false, enabled: false, enabled_at: null, enabled_by: null, inactive_reason: "disabled", paused: false, model: "", daily_token_limit: 10_000_000, max_request_tokens: 128_000, max_output_tokens: null, model_concurrency: 4, correction_enabled: false, correction_paused: false, judgement_enabled: false, judgement_paused: false, description_enabled: false, description_paused: false },
    sources: [
      { active: false, capabilities: ["release_lookup", "recording_lookup", "artist_lookup"], enabled: true, id: "musicbrainz", inactive_reason: "curation_disabled", name: "MusicBrainz" },
      { active: false, capabilities: ["cover_art"], enabled: true, id: "coverartarchive", inactive_reason: "curation_disabled", name: "Cover Art Archive" },
      { active: false, capabilities: ["lyrics"], enabled: true, id: "lrclib", inactive_reason: "curation_disabled", name: "LRCLIB" },
      {
        active: false,
        capabilities: ["fingerprint_lookup"],
        enabled: true,
        id: "acoustid",
        inactive_reason: "curation_disabled",
        keys: [
          { configured: false, last_four: "", name: "application", status: "unchecked" },
          { configured: false, last_four: "", name: "user", status: "unchecked" },
        ],
        name: "AcoustID",
      },
    ],
    state: null,
    // 默认曲库里没有可整理的发行：现有的管理员概览测试不出现“打开自动整理”的提示。
    releases: { total: 0, processed: 0, matched: 0, unmatched: 0, conflict: 0, try_later: 0, query_error: 0 },
    batches: [],
    suppressions: [],
    classifications: null,
    conflicts: [],
    unmatched: [],
    matchResults: new Map(),
    pluginCandidates: new Map(),
    matchUndo: new Map(),
    relaxed: [],
    relaxedReverts: new Map(),
    queues: null,
    corrections: { progress: { ...NO_CORRECTIONS }, summary: { corrected_releases: 0, written_fields: 0 }, items: [], reverts: [], retries: 0, refills: [], revertPage: 50 },
    redo: {
      reset: { operations: 0 },
      backup: { available: true, reason: null },
      corrections: { scopes: 0 },
      query: { unsettled: 0, all: 0, excluded: 0, available: true, reason: null },
      judgement: { unsettled: 0, all: 0, untraceable: 0 },
      run: null,
      rejudged: 0,
    },
    revertPageSize: 100,
    fingerprintAvailable: true,
    bundledKeyRejected: false,
    model: { state: null, unavailableReason: null, effectiveModel: "", today: { input_tokens: 0, output_tokens: 0 }, items: { in_progress: 0, shelved: 0, waiting_human: 0, waiting_model: 0 } },
    exceptions: [],
    conversations: [],
    counter: 0,
  };
}

// 与后端相同的判断顺序：总开关、开启者、源的开关、指纹工具、内置应用密钥被拒、密钥没填、密钥无效。
function inactiveReason(data: CurationData, source: CurationSourceDTO): CurationSourceDTO["inactive_reason"] {
  if (!data.settings.enabled) return "curation_disabled";
  if (!data.settings.active) return "enabler_unavailable";
  if (!source.enabled) return "source_disabled";
  if (source.keys === undefined) return null;
  if (!data.fingerprintAvailable) return "fingerprint_unavailable";
  if (data.bundledKeyRejected) return "bundled_key_rejected";
  if (source.keys.some((key) => !key.configured)) return "key_missing";
  return source.keys.some((key) => key.status === "invalid") ? "key_invalid" : null;
}

/** 测试与替身共用：按当前设置重新推出各源的 active 与 inactive_reason。 */
export function refreshSources(data: CurationData): void {
  data.sources = data.sources.map((source) => {
    const reason = inactiveReason(data, source);
    return { ...source, active: reason === null, inactive_reason: reason };
  });
}

/** 测试用：直接把设置改成打开（由 curator 在给定时间打开），各源随之生效。 */
export function enableCuration(data: CurationData, at = "2026-01-02T00:00:00Z"): void {
  data.settings = { ...data.settings, active: true, enabled: true, enabled_at: at, enabled_by: ADMIN, inactive_reason: null, paused: false, correction_enabled: true, judgement_enabled: true };
  refreshSources(data);
}

export function respondToCurationSettings(data: CurationData): ApiResult {
  return { status: 200, body: data.settings };
}

export function respondToUpdateCurationSettings(data: CurationData, body: unknown): ApiResult {
  const change = typeof body === "object" && body !== null ? (body as { enabled?: unknown; paused?: unknown; correction_enabled?: unknown; correction_paused?: unknown; judgement_enabled?: unknown; judgement_paused?: unknown; description_enabled?: unknown; description_paused?: unknown; model?: unknown; daily_token_limit?: unknown; max_request_tokens?: unknown; max_output_tokens?: unknown; model_concurrency?: unknown }) : {};
  const enabled = typeof change.enabled === "boolean" ? change.enabled : undefined;
  const paused = typeof change.paused === "boolean" ? change.paused : undefined;
  const model = typeof change.model === "string" ? change.model : undefined;
  const layers = (["correction_enabled", "correction_paused", "judgement_enabled", "judgement_paused", "description_enabled", "description_paused"] as const).filter((key) => typeof change[key] === "boolean");
  const hasLimit = "daily_token_limit" in change;
  const limit = change.daily_token_limit;
  if (hasLimit && limit !== null && !(typeof limit === "number" && Number.isInteger(limit) && limit >= 1 && limit <= 1e12)) return failure(400, "invalid_input", "每日上限无效");
  const hasRequestSize = "max_request_tokens" in change;
  const requestSize = change.max_request_tokens;
  if (hasRequestSize && !(typeof requestSize === "number" && Number.isInteger(requestSize) && requestSize >= 1 && requestSize <= 1e12)) return failure(400, "invalid_input", "单次最多发送无效");
  const hasReply = "max_output_tokens" in change;
  const reply = change.max_output_tokens;
  if (hasReply && reply !== null && !(typeof reply === "number" && Number.isInteger(reply) && reply >= 1 && reply <= 1e12)) return failure(400, "invalid_input", "单次最多回复无效");
  const hasConcurrency = "model_concurrency" in change;
  const concurrency = change.model_concurrency;
  if (hasConcurrency && !(typeof concurrency === "number" && Number.isInteger(concurrency) && concurrency >= 1 && concurrency <= 16)) return failure(400, "invalid_input", "同时运行数无效");
  if (model !== undefined && new TextEncoder().encode(model).length > 200) return failure(400, "invalid_input", "模型名太长");
  if (enabled === undefined && paused === undefined && layers.length === 0 && model === undefined && !hasLimit && !hasRequestSize && !hasReply && !hasConcurrency) return failure(400, "invalid_input", "至少要改一项设置");
  const settings = { ...data.settings };
  if (model !== undefined) settings.model = model;
  if (hasLimit) settings.daily_token_limit = limit as number | null;
  if (hasRequestSize) settings.max_request_tokens = requestSize as number;
  if (hasReply) settings.max_output_tokens = reply as number | null;
  if (hasConcurrency) settings.model_concurrency = concurrency as number;
  if (enabled !== undefined) {
    if (enabled && !settings.enabled) {
      settings.enabled_by = ADMIN;
      data.counter += 1;
      settings.enabled_at = new Date(Date.UTC(2026, 0, 5) + data.counter * 1000).toISOString().replace(".000Z", "Z");
      settings.paused = false;
    }
    settings.enabled = enabled;
  }
  if (paused !== undefined && !(enabled === true && !data.settings.enabled)) settings.paused = paused;
  // 模型两层（design §2.1）：打开一层时清掉它的暂停。
  for (const key of layers) settings[key] = change[key] as boolean;
  if (change.correction_enabled === true) settings.correction_paused = false;
  if (change.judgement_enabled === true) settings.judgement_paused = false;
  if (change.description_enabled === true) settings.description_paused = false;
  settings.active = settings.enabled;
  settings.inactive_reason = settings.enabled ? null : "disabled";
  data.settings = settings;
  refreshSources(data);
  return { status: 200, body: settings };
}

export function respondToCurationSources(data: CurationData): ApiResult {
  return { status: 200, body: { items: data.sources } };
}

export function respondToSetCurationSource(data: CurationData, id: string, body: unknown): ApiResult {
  const enabled = typeof body === "object" && body !== null && typeof (body as { enabled?: unknown }).enabled === "boolean" ? (body as { enabled: boolean }).enabled : undefined;
  if (enabled === undefined) return failure(400, "invalid_input", "请求体无效");
  const index = data.sources.findIndex((source) => source.id === id);
  if (index < 0) return failure(404, "not_found", "外部来源不存在。");
  data.sources[index] = { ...(data.sources[index] as CurationSourceDTO), enabled };
  refreshSources(data);
  return { status: 200, body: data.sources[index] };
}

/** 填写或清除一个源的某一把密钥：key 为 null 时清除；只返回末四位，状态回到“还没用过”。 */
export function respondToSetCurationSourceKey(data: CurationData, id: string, name: string, key: string | null): ApiResult {
  const index = data.sources.findIndex((source) => source.id === id);
  if (index < 0) return failure(404, "not_found", "外部来源不存在。");
  const source = data.sources[index] as CurationSourceDTO;
  if (source.keys === undefined) return failure(400, "key_not_supported", "这个外部源不需要密钥");
  if (!source.keys.some((item) => item.name === name)) return failure(404, "not_found", "密钥不存在。");
  if (key !== null && (key.trim() === "" || key.trim().length > 128)) return failure(400, "invalid_input", "密钥无效");
  const trimmed = key?.trim() ?? "";
  const keys = source.keys.map((item) => (item.name === name ? { name, configured: key !== null, last_four: [...trimmed].slice(-4).join(""), status: "unchecked" as const } : item));
  data.sources[index] = { ...source, keys };
  refreshSources(data);
  return { status: 200, body: data.sources[index] };
}

function stateOf(data: CurationData): ProgramState {
  if (data.state !== null) return data.state;
  if (!data.settings.enabled) return "disabled";
  return data.settings.paused ? "paused" : "idle";
}

function batchCounts(data: CurationData, batchId: string): { operations: number; reverted: number } {
  if (data.governance === null) return { operations: 0, reverted: 0 };
  const records = operationsOf(data.governance).filter((record) => record.batchId === batchId);
  return { operations: records.length, reverted: records.filter((record) => record.revertedBy !== null).length };
}

// 五条程序队列都空闲、已排空时的进度（整理链 B）。
export function idleQueues() {
  return PROGRAM_QUEUE_IDS.map((id) => ({
    id,
    state: "idle" as const,
    remaining: 0,
    ready: 0,
    successful_requests_per_second: null,
    completed_items_per_second: null,
    eta_seconds: 0,
    pause_reason: null,
    source: null,
    retry_at: null,
  }));
}

/** 本地分类的计数：没有指定时全部算“有缺口”，四类之和等于 total。 */
export function respondToCurationClassifications(data: CurationData): ApiResult {
  const total = data.releases.total;
  return {
    status: 200,
    body: {
      releases: data.classifications ?? { total, tagged_id: 0, has_gaps: total, local_complete: 0, insufficient: 0 },
      versions: { local_rule: 2, external_match_rule: 102 },
    },
  };
}

/** 测试模型连接：记一次；能测试时解除暂停，返回更新后的模型层状态。 */
export function respondToRetryCurationModel(data: CurationData): ApiResult {
  data.model.retries = (data.model.retries ?? 0) + 1;
  if (data.model.canRetry === true) {
    delete data.model.pause;
    data.model.canRetry = false;
  }
  return { status: 200, body: modelProgressOf(data) };
}

export function respondToCurationProgress(data: CurationData): ApiResult {
  const open = data.batches.find((batch) => batch.closedAt === null);
  return {
    status: 200,
    body: {
      batch: open === undefined ? null : { id: open.id, opened_at: open.openedAt, operations: batchCounts(data, open.id).operations },
      correction: data.corrections.progress,
      last_pass_finished_at: stateOf(data) === "idle" && data.settings.enabled ? "2026-01-05T00:10:00Z" : null,
      model: modelProgressOf(data),
      pending: { waiting_model: data.model.items.waiting_model },
      redo_run: data.redo.run,
      queues: data.queues ?? idleQueues(),
      releases: data.releases,
      rule_version: 101,
      state: stateOf(data),
    },
  };
}

export function respondToRedoPreview(data: CurationData): ApiResult {
  const { reset, backup, corrections, query, judgement, run } = data.redo;
  const model = modelProgressOf(data);
  let reason = null;
  if (!model.configured) reason = "还没配置整理模型";
  else if (model.state === "disabled") reason = "自动整理未启用";
  else if (model.state === "paused") reason = "自动整理已暂停";
  else if (model.pause_kind === "configuration" || model.pause_kind === "empty_replies") reason = "模型层已暂停";
  return {
    status: 200,
    body: {
      reset,
      backup,
      corrections,
      query,
      judgement: { ...judgement, by_kind: {} },
      model: { available: reason === null, reason },
      run: run?.state === "running" ? run : null,
    },
  };
}

function redoConflict(data: CurationData): ApiResult | null {
  const run = data.redo.run;
  if (run?.state !== "running") return null;
  return {
    status: 409,
    body: { error: { code: "redo_running", message: "全库重扫正在进行。请等待当前任务结束。", details: { run } }, request_id: "sample-request" },
  };
}

export function respondToRedoCorrections(data: CurationData): ApiResult {
  const conflict = redoConflict(data);
  if (conflict !== null) return conflict;
  const count = data.redo.corrections.scopes;
  data.corrections.progress = { ...data.corrections.progress, redo_waiting: count };
  return { status: 200, body: { count } };
}

export function respondToRequeryAll(data: CurationData, body: unknown): ApiResult {
  if (typeof body !== "object" || body === null || !("scope" in body) || body.scope !== "all") return failure(400, "invalid_input", "查询范围无效");
  return redoConflict(data) ?? { status: 200, body: { count: data.redo.query.all } };
}

export function respondToRedoJudgements(data: CurationData, body: unknown): ApiResult {
  const mode = typeof body === "object" && body !== null && "mode" in body ? body.mode : undefined;
  if (mode !== "unsettled" && mode !== "all") return failure(400, "invalid_input", "重判方式无效。");
  const conflict = redoConflict(data);
  if (conflict !== null) return conflict;
  const count = data.redo.judgement[mode];
  const rejudged = mode === "all" ? data.redo.rejudged : 0;
  return { status: 200, body: { count, reopened: count - rejudged, rejudged } };
}

export function respondToStartRedoRun(data: CurationData, body: unknown): ApiResult {
  const mode = typeof body === "object" && body !== null && "mode" in body ? body.mode : undefined;
  if (mode !== "keep_settled" && mode !== "redo_settled") return failure(400, "invalid_input", "重扫方式无效");
  const conflict = redoConflict(data);
  if (conflict !== null) return conflict;
  if (mode === "redo_settled" && !data.redo.backup.available) return failure(409, "backup_unavailable", data.redo.backup.reason ?? "备份不可用");
  const { run: sample } = decodeRedoRun(sampleBody("curation/redo-run-start"));
  // 样本是全新重做；保留已定的不做备份与撤销，从扫描开始。
  const run: RedoRunDTO = mode === "redo_settled" ? sample : {
    ...sample,
    stage: "scan",
    reset: null,
    stages: sample.stages.filter((stage) => stage.name !== "backup" && stage.name !== "reset").map((stage, index) => ({ ...stage, state: index === 0 ? "running" : "pending" })),
  };
  data.counter += 1;
  data.redo.run = { ...run, mode, id: `00000000-0000-4000-8000-${String(data.counter).padStart(12, "0")}` };
  return { status: 202, body: { run: data.redo.run } };
}

export function respondToCancelRedoRun(data: CurationData, id: string): ApiResult {
  const run = data.redo.run;
  if (run?.id !== id) return failure(404, "not_found", "没有找到全库重扫");
  if (run.state === "running") data.redo.run = { ...run, state: "canceled", finished_at: "2026-01-01T00:00:01Z" };
  return { status: 200, body: { run: data.redo.run } };
}

function batchBody(data: CurationData, batch: CurationData["batches"][number]) {
  return { closed_at: batch.closedAt, id: batch.id, opened_at: batch.openedAt, ...batchCounts(data, batch.id), tier: "program" as const };
}

function paged<T>(items: readonly T[], query: URLSearchParams): ApiResult | { page: number; pageSize: number; slice: T[] } {
  const page = Number(query.get("page") ?? "1");
  const pageSize = Number(query.get("page_size") ?? "50");
  if (!Number.isInteger(page) || page < 1 || !Number.isInteger(pageSize) || pageSize < 1 || pageSize > 100) return failure(400, "invalid_pagination", "分页参数无效。");
  const start = (page - 1) * pageSize;
  return { page, pageSize, slice: items.slice(start, start + pageSize) };
}

export function respondToCurationBatches(data: CurationData, query: URLSearchParams): ApiResult {
  const ordered = [...data.batches].sort((a, b) => b.openedAt.localeCompare(a.openedAt));
  const result = paged(ordered, query);
  if ("status" in result) return result;
  return { status: 200, body: { items: result.slice.map((batch) => batchBody(data, batch)), pagination: { page: result.page, page_size: result.pageSize, total: ordered.length } } };
}

export function respondToCurationBatch(data: CurationData, id: string): ApiResult {
  const batch = data.batches.find((item) => item.id === id);
  return batch === undefined ? failure(404, "not_found", "批次不存在") : { status: 200, body: batchBody(data, batch) };
}

/** 测试用：开一个批次（closedAt 为 null 表示进行中）。 */
export function seedBatch(data: CurationData, batch: { id: string; openedAt: string; closedAt?: string | null }): void {
  data.batches.push({ id: batch.id, openedAt: batch.openedAt, closedAt: batch.closedAt === undefined ? "2026-01-05T01:00:00Z" : batch.closedAt });
}

/**
 * 范围撤销的一段：候选是范围里不是撤销、还没被撤销的记录，按时间倒序，从游标之后开始；每条用请求键与记录 ID 派生的键撤销（与后端一样，
 * 同键重试不会重复撤销）。游标是上一段最后一条的记录 ID。
 */
export function respondToScopeRevert(data: CurationData, key: string | null, body: unknown): ApiResult {
  if (key === null) return failure(400, "invalid_input", "请求缺少 Idempotency-Key（UUID）。");
  const request = typeof body === "object" && body !== null ? (body as { scope?: { kind?: unknown; id?: unknown; provider?: unknown; release_id?: unknown }; cursor?: unknown }) : {};
  const scope = request.scope;
  const matches =
    scope?.kind === "batch" && typeof scope.id === "string"
      ? (record: { batchId?: string; target: { type: string; id: string } }) => record.batchId === scope.id && (scope.release_id === undefined || (record.target.type === "release" && record.target.id === scope.release_id))
      : scope?.kind === "provider" && typeof scope.provider === "string"
        ? (record: { origin?: { source: string; provider?: string | null } }) => record.origin?.source === "curation" && record.origin.provider === scope.provider
        : null;
  if (matches === null) return failure(400, "invalid_input", "范围无效");
  const governance = data.governance;
  if (governance === null) return { status: 200, body: { next_cursor: null, reverted: 0, skipped: [] } };
  const all = [...operationsOf(governance)].reverse().filter((record) => record.type !== "revert" && matches(record));
  const cursor = typeof request.cursor === "string" ? request.cursor : null;
  const after = cursor === null ? all : all.slice(all.findIndex((record) => record.id === cursor) + 1);
  const candidates = after.filter((record) => record.revertedBy === null).slice(0, data.revertPageSize);
  let reverted = 0;
  const skipped: { operation_id: string; code: string }[] = [];
  for (const record of candidates) {
    const result = respondToRevert(governance, record.id, `${key}:${record.id}`);
    if (result.status === 200) reverted += 1;
    else {
      const code = (result.body as { error?: { code?: string } } | null)?.error?.code ?? "operation_failed";
      skipped.push({ operation_id: record.id, code });
    }
  }
  const last = candidates.at(-1);
  const more = last !== undefined && after.filter((record) => record.revertedBy === null && !candidates.includes(record)).length > 0;
  return { status: 200, body: { next_cursor: more && last !== undefined ? last.id : null, reverted, skipped } };
}

/** 放宽规则匹配的计数：按发行去重的全部与版本存疑。 */
export function respondToRelaxedCounts(data: CurationData): ApiResult {
  return { status: 200, body: { all: data.relaxed.length, version_uncertain: data.relaxed.filter((item) => item.version_uncertain).length } };
}

/** 放宽规则匹配的一页：scope 只认 all 与 version_uncertain，按查询时间从新到旧。 */
export function respondToRelaxedMatches(data: CurationData, query: URLSearchParams): ApiResult {
  const scope = query.get("scope") ?? "all";
  if (scope !== "all" && scope !== "version_uncertain") return failure(400, "invalid_input", "范围无效");
  const releaseId = query.get("release_id");
  const ordered = data.relaxed.filter((item) => (releaseId === null || item.release_id === releaseId) && (scope === "all" || item.version_uncertain)).sort((a, b) => b.checked_at.localeCompare(a.checked_at) || a.release_id.localeCompare(b.release_id));
  const result = paged(ordered, query);
  if ("status" in result) return result;
  return { status: 200, body: { items: result.slice, pagination: { page: result.page, page_size: result.pageSize, total: ordered.length } } };
}

/** 整批撤销放宽规则匹配的一段：每段至多 revertPageSize 张，游标是上一段最后一张的发行编号；同键换范围回 409。 */
export function respondToRelaxedRevert(data: CurationData, key: string | null, body: unknown): ApiResult {
  if (key === null) return failure(400, "invalid_input", "请求缺少 Idempotency-Key（UUID）。");
  const request = typeof body === "object" && body !== null ? (body as { scope?: unknown; cursor?: unknown }) : {};
  const scope = request.scope;
  if (scope !== "all" && scope !== "version_uncertain") return failure(400, "invalid_input", "范围无效");
  const previous = data.relaxedReverts.get(key);
  if (previous !== undefined && previous !== scope) return failure(409, "idempotency_conflict", "同一个幂等键用于不同的范围");
  data.relaxedReverts.set(key, scope);
  const candidates = data.relaxed.filter((item) => scope === "all" || item.version_uncertain).slice(0, data.revertPageSize);
  data.relaxed = data.relaxed.filter((item) => !candidates.includes(item));
  const more = data.relaxed.some((item) => scope === "all" || item.version_uncertain);
  const last = candidates.at(-1);
  return { status: 200, body: { affected_releases: candidates.length, reverted: candidates.length, next_cursor: more && last !== undefined ? last.release_id : null, skipped: [] } };
}

export function respondToSuppressions(data: CurationData, query: URLSearchParams): ApiResult {
  const ordered = [...data.suppressions].sort((a, b) => b.created_at.localeCompare(a.created_at) || b.id.localeCompare(a.id));
  const result = paged(ordered, query);
  if ("status" in result) return result;
  return { status: 200, body: { items: result.slice, pagination: { page: result.page, page_size: result.pageSize, total: ordered.length } } };
}

/** 清除一条标记：封面与歌词的一对一起清除（同一目标、同一操作）。 */
export function respondToClearSuppression(data: CurationData, id: string): ApiResult {
  const target = data.suppressions.find((item) => item.id === id);
  if (target === undefined) return failure(404, "not_found", "已忽略的记录不存在。");
  const pair: Record<string, string> = { artwork: "artwork_source", artwork_source: "artwork", lyrics: "lyrics_source", lyrics_source: "lyrics" };
  const partner = pair[target.subject];
  data.suppressions = data.suppressions.filter(
    (item) => item.id !== id && !(partner !== undefined && target.operation_id !== null && item.subject === partner && item.target_id === target.target_id && item.operation_id === target.operation_id),
  );
  return { status: 204, body: null };
}

/** 测试用：加一条标记。 */
export function seedSuppression(data: CurationData, item: Omit<SuppressionDTO, "value_hash" | "created_by"> & { value_hash?: string }): void {
  data.suppressions.push({ ...item, value_hash: item.value_hash ?? "0".repeat(63) + String(data.suppressions.length + 1), created_by: ADMIN.id });
}

function modelProgressOf(data: CurationData): CurationModelProgressDTO {
  const state = data.model.state ?? (!data.settings.enabled ? "disabled" : data.settings.paused ? "paused" : "idle");
  return {
    concurrency: data.settings.model_concurrency,
    running: data.model.running ?? 0,
    daily_token_limit: data.settings.daily_token_limit,
    items: data.model.items,
    model: state === "idle" || state === "running" ? data.settings.model || data.model.effectiveModel : "",
    state,
    today: { date: "2026-01-05", cached_input_tokens: 0, cache_write_tokens: 0, ...data.model.today },
    unavailable_reason: state === "unavailable" ? data.model.unavailableReason : null,
    configured: !(state === "unavailable" && data.model.unavailableReason === "not_configured"),
    pause_kind: data.model.pause?.kind ?? null,
    reason_detail: data.model.pause?.detail ?? null,
    retry_at: data.model.pause?.retryAt ?? null,
    can_retry: data.model.canRetry ?? false,
    ...contextOf(data),
  };
}

/** 上下文长度与实际单次上限：与后端同一规则，回复额度未设时按 min(8192, 窗口/8)。 */
function contextOf(data: CurationData): Pick<CurationModelProgressDTO, "context_hint" | "context_window" | "request_budget"> {
  const setting = data.settings.max_request_tokens;
  const window = data.model.contextWindow;
  if (window === undefined) return { context_hint: "使用本机模型时，发送与回复之和不要超过模型服务实际加载的上下文长度。", context_window: null, request_budget: setting };
  const reply = data.settings.max_output_tokens ?? Math.min(8192, Math.max(1, Math.floor(window / 8)));
  const budget = Math.min(setting, window - reply);
  return {
    context_hint: budget < setting ? `模型上下文 ${window} token，单次实际最多发送 ${budget} token。` : "使用本机模型时，发送与回复之和不要超过模型服务实际加载的上下文长度。",
    context_window: window,
    request_budget: budget,
  };
}

/** 测试用：一条待处理的例外（字段修正或匹配）。 */
export function seedException(data: CurationData, patch: Partial<CurationExceptionDTO> = {}): CurationExceptionDTO {
  data.counter += 1;
  const n = String(data.counter).padStart(12, "0");
  const exception: CurationExceptionDTO = {
    artist: null,
    conversation_id: `00000000-0000-4000-9000-${n}`,
    created_at: "2026-01-05T08:00:00Z",
    decided_at: null,
    decided_by: null,
    id: `00000000-0000-4000-a000-${n}`,
    reason_code: "review_rejected",
    reasons: [],
    evidence: {},
    can_accept: true,
    input: { release_id: `00000000-0000-4000-b000-${n}`, changes: { title: { mode: "set", value: "新标题" } }, expected_revision: 1, basis: { note: "外部资料" } },
    kind: "release_match",
    operation_ids: [],
    pending_item_id: `00000000-0000-4000-c000-${n}`,
    preview: { changes: [{ field: "title", before: "旧标题", after: "新标题" }] },
    release: { id: `00000000-0000-4000-b000-${n}`, title: "旧标题", artist: "合成艺人" },
    review: { decision: "needs_human_confirmation", id: `00000000-0000-4000-d000-${n}`, model: "review-model", reasons: ["标题需要人工核对"], risk: "medium", source: "model" },
    status: "open",
    tool: "correct_release",
    ...patch,
  };
  data.exceptions.unshift(exception);
  data.model.items = { ...data.model.items, waiting_human: data.model.items.waiting_human + 1 };
  return exception;
}

function decide(data: CurationData, id: string, status: "accepted" | "declined"): { decided: CurationExceptionDTO } | { error: ApiResult } {
  const index = data.exceptions.findIndex((item) => item.id === id);
  const current = data.exceptions[index];
  if (current === undefined) return { error: failure(404, "not_found", "例外不存在。") };
  if (current.status !== "open") return { error: failure(409, "exception_decided", "例外已经有了结论") };
  data.counter += 1;
  const operation = `00000000-0000-4000-e000-${String(data.counter).padStart(12, "0")}`;
  const decided: CurationExceptionDTO = { ...current, status, decided_by: ADMIN.id, decided_at: "2026-01-05T09:00:00Z", operation_ids: status === "accepted" ? [operation] : [] };
  data.exceptions[index] = decided;
  data.model.items = { ...data.model.items, waiting_human: Math.max(0, data.model.items.waiting_human - 1) };
  return { decided };
}

export function respondToAcceptException(data: CurationData, id: string): ApiResult {
  const result = decide(data, id, "accepted");
  return "error" in result ? result.error : { status: 200, body: { exception: result.decided, operation_ids: result.decided.operation_ids } };
}

export function respondToDeclineException(data: CurationData, id: string): ApiResult {
  const result = decide(data, id, "declined");
  return "error" in result ? result.error : { status: 200, body: { exception: result.decided } };
}

export function respondToCurationConversations(data: CurationData, search: URLSearchParams): ApiResult {
  const page = Number(search.get("page") ?? "1");
  const pageSize = Number(search.get("page_size") ?? "20");
  return { status: 200, body: { items: data.conversations.slice((page - 1) * pageSize, page * pageSize), pagination: { page, page_size: pageSize, total: data.conversations.length } } };
}

/** 有冲突的专辑一页。 */
export function respondToCurationConflicts(data: CurationData, search: URLSearchParams): ApiResult {
  const page = Number(search.get("page") ?? "1");
  const size = Number(search.get("page_size") ?? "20");
  const filters = search.getAll("category");
  const category = CONFLICT_CATEGORIES.find((value) => value === filters[0]);
  if (filters.length > 1 || (filters.length === 1 && category === undefined)) return failure(400, "invalid_input", "冲突类别无效。");
  const states = search.getAll("state");
  const state = states[0] ?? "open";
  if (states.length > 1 || (state !== "open" && state !== "dismissed")) return failure(400, "invalid_input", "冲突处理状态无效");
  // 与后端一致：已确认不对应的只出现在 state=dismissed 里，不算进待处理与类别数目。
  const isDismissed = (item: ConflictPageDTO["items"][number]) => item.dismissal !== null && item.dismissal !== undefined;
  const open = data.conflicts.filter((item) => !isDismissed(item));
  const listed = state === "dismissed" ? data.conflicts.filter(isDismissed) : open;
  const rows = category === undefined ? listed : listed.filter((item) => item.categories.includes(category));
  const categories = Object.fromEntries(CONFLICT_CATEGORIES.map((value) => [
    value,
    new Set(open.filter((item) => item.categories.includes(value)).map((item) => item.release_id)).size,
  ]));
  return {
    status: 200,
    body: {
      items: rows.slice((page - 1) * size, page * size),
      pagination: { page, page_size: size, total: rows.length },
      summary: { total: open.length, dismissed: data.conflicts.length - open.length, categories },
    },
  };
}

/** 未匹配的专辑一页：已确认不对应的只在 state=dismissed 里，summary 跨状态。 */
export function respondToCurationUnmatched(data: CurationData, search: URLSearchParams): ApiResult {
  const page = Number(search.get("page") ?? "1");
  const size = Number(search.get("page_size") ?? "20");
  const state = search.get("state") ?? "open";
  if (state !== "open" && state !== "dismissed") return failure(400, "invalid_input", "处理状态无效");
  const open = data.unmatched.filter((item) => item.dismissal === null);
  const rows = state === "dismissed" ? data.unmatched.filter((item) => item.dismissal !== null) : open;
  return {
    status: 200,
    body: { items: rows.slice((page - 1) * size, page * size), pagination: { page, page_size: size, total: rows.length }, summary: { total: open.length, dismissed: data.unmatched.length - open.length } },
  };
}

/** 挑一张候选：快照对不上回 409 item_stale；否则这张专辑记为已匹配并从有冲突的列表里移除。 */
export function respondToMatchSelection(data: CurationData, releaseId: string, body: unknown): ApiResult {
  const choice = body as { source?: string; snapshot_id?: string; external_id?: string };
  const item = matchResultsOf(data, releaseId).results.find((result) => result.source === choice.source && result.snapshot_id === choice.snapshot_id);
  const candidate = item?.candidates.find((entry) => entry.external_id === choice.external_id);
  if (item === undefined || candidate === undefined) return failure(409, "item_stale", "候选已经变了");
  const { result } = selectExternal(data, releaseId, item.source, candidate);
  return { status: 200, body: result };
}

type ExternalCandidate = Pick<PluginCandidatesDTO["items"][number], "external_id" | "title" | "artist" | "track_count">;

function changeMatches(data: CurationData, releaseId: string, operationId: string, results: ReleaseMatchResultDTO[], restoreIssue?: () => void) {
  const previous = data.matchResults.get(releaseId);
  data.matchResults.set(releaseId, { ...matchResultsOf(data, releaseId), results });
  data.matchUndo.set(operationId, { releaseId, restore: () => {
    if (previous === undefined) data.matchResults.delete(releaseId);
    else data.matchResults.set(releaseId, previous);
    restoreIssue?.();
  } });
}

export function unmatchedResult(source: string): ReleaseMatchResultDTO {
  return { source, status: "unmatched", checked_at: "2026-01-05T08:00:00Z", reason: "", conflicts: [], accepted_differences: [], found_via_hint: false, candidates: [], snapshot_id: null, selection: null, dismissal: null, operation_id: null };
}

function selectExternal(data: CurationData, releaseId: string, source: string, candidate: ExternalCandidate) {
  const operationId = matchOperation(data);
  const { results } = matchResultsOf(data, releaseId);
  const previous = results.find((entry) => entry.source === source) ?? unmatchedResult(source);
  const { external_id, title, artist, track_count } = candidate;
  const result: ReleaseMatchResultDTO = {
    ...previous, status: "matched", reason: "", conflicts: [], candidates: [], dismissal: null, operation_id: operationId,
    release_summary: { external_id, title, artist, label: null, date: null, country: null, disc_count: 1, track_count, local_disc_count: 1, local_track_count: track_count, method: "manual" },
    selection: { external_id, selected_by: ADMIN.id, selected_at: "2026-01-05T09:00:00Z", operation_ids: [operationId], operation_id: operationId, by: ADMIN_BY },
  };
  changeMatches(data, releaseId, operationId, [...results.filter((entry) => entry.source !== source), result]);
  return { result, operationId };
}

export function respondToPluginCandidates(data: CurationData, releaseId: string, query: URLSearchParams): ApiResult {
  const source = query.get("source");
  const candidates = data.pluginCandidates.get(`${releaseId}/${source}`);
  return candidates === undefined ? failure(404, "not_found", "插件来源不存在") : { status: 200, body: candidates };
}

export function respondToExternalMatch(data: CurationData, releaseId: string, body: unknown, preview: boolean): ApiResult {
  if (typeof body !== "object" || body === null || !("entity" in body) || body.entity !== "release" || "mbid" in body ||
    !("source" in body) || typeof body.source !== "string" || !("external_id" in body) || typeof body.external_id !== "string") {
    return failure(400, "invalid_input", "请求体无效");
  }
  const { source, external_id } = body;
  const local = data.governance === null ? undefined : releaseDetailFor(data.governance.catalog, releaseId);
  const mbid = source === "musicbrainz" ? /^(?:https:\/\/musicbrainz\.org\/release\/)?([\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12})\/?$/i.exec(external_id)?.[1] : undefined;
  const plugin = data.pluginCandidates.get(`${releaseId}/${source}`)?.items.find((entry) => entry.external_id === external_id);
  const candidate = mbid === undefined ? plugin : {
    external_id: mbid, title: `${local?.title ?? "合成专辑"}（外部版本）`, artist: local?.artist ?? "合成艺人",
    disc_count: local?.medium_count ?? 1, track_count: local?.track_count ?? 2,
  };
  if (candidate === undefined) return failure(400, "invalid_input", "外部编号无效");
  if (preview) {
    const { title, artist, disc_count, track_count } = candidate;
    const identity = mbid === undefined ? { source, external_id } : { matched_mbid: mbid };
    return { status: 200, body: { ...identity, target: local?.title ?? title, edition: { title, artist, ...(disc_count === null ? {} : { disc_count }), ...(track_count === null ? {} : { track_count }), date: "2026", country: "JP" }, level: "release", changes: [{ field: "title", before: local?.title ?? null, after: title }] } };
  }
  const { operationId } = selectExternal(data, releaseId, source, candidate);
  const identity = mbid === undefined ? { source, external_id } : { mbid, matched_mbid: mbid };
  return { status: 200, body: { ...identity, release_id: releaseId, entity: "release", operation_id: operationId, operation_ids: [operationId], level: "release", message: "已对应" } };
}

/** 确认不对应：快照对不上回 409 item_stale；否则记下理由，这张专辑移到已忽略。 */
export function respondToMatchDismissal(data: CurationData, releaseId: string, body: unknown, operationId: string): ApiResult {
  const input = body as { scope?: string; source?: string; snapshot_id?: string; file_digest?: string; reason?: string };
  if (typeof input?.reason !== "string" || input.reason.trim() === "") return failure(400, "invalid_input", "请填写不对应理由");
  if (input.scope === "release") {
    const id = matchOperation(data);
    const dismissal = { operation_id: id, reason: input.reason, created_at: "2026-01-05T09:00:00Z", by: ADMIN_BY };
    const { results } = matchResultsOf(data, releaseId);
    const state = data.governance?.issues.get(releaseId);
    const unidentified = state?.seed.unidentified;
    if (!results.some((entry) => (entry.status === "unmatched" || entry.status === "conflict") && entry.dismissal == null) && unidentified?.status !== "open") {
      return failure(409, "item_stale", "识别结论已变化");
    }
    const updated = results.map((entry) =>
      (entry.status === "unmatched" || entry.status === "conflict") && entry.dismissal == null ? { ...entry, dismissal } : entry,
    );
    let restoreIssue: (() => void) | undefined;
    if (state !== undefined && unidentified?.status === "open") {
      const previous = state.seed;
      state.seed = { ...previous, unidentified: { ...unidentified, status: "reviewed", review: { operation_id: id, reviewed_at: dismissal.created_at, reviewer: ADMIN, by: ADMIN_BY } } };
      restoreIssue = () => { state.seed = previous; };
      if (!updated.some((entry) => entry.source === "musicbrainz")) updated.unshift({ ...unmatchedResult("musicbrainz"), dismissal });
    }
    changeMatches(data, releaseId, id, updated, restoreIssue);
    return { status: 200, body: { operation_id: id } };
  }
  const unmatched = data.unmatched.find((entry) => entry.release_id === releaseId && entry.source === input.source);
  if (unmatched !== undefined) {
    // 未匹配按列表给的文件摘要绑定；有快照时快照也要一致。
    if (unmatched.file_digest !== input.file_digest || (unmatched.snapshot_id !== null && unmatched.snapshot_id !== input.snapshot_id)) return failure(409, "item_stale", "本地文件已变化");
    if (typeof input.reason !== "string" || input.reason.trim() === "") return failure(400, "invalid_input", "请填写不对应理由");
    data.unmatched = data.unmatched.map((entry) => (entry === unmatched ? { ...entry, dismissal: { operation_id: operationId, reason: input.reason ?? "", created_at: "2026-01-05T00:30:00Z", by: ADMIN_BY } } : entry));
    return { status: 200, body: { operation_id: operationId } };
  }
  const item = data.conflicts.find((conflict) => conflict.release_id === releaseId && conflict.snapshot_id === input.snapshot_id && conflict.source === input.source);
  if (item === undefined) return failure(409, "item_stale", "冲突快照已变化");
  if (typeof input.reason !== "string" || input.reason.trim() === "") return failure(400, "invalid_input", "请填写不对应理由");
  data.conflicts = data.conflicts.map((conflict) => (conflict === item ? { ...conflict, dismissal: { operation_id: operationId, reason: input.reason ?? "", created_at: "2026-01-05T00:30:00Z", by: ADMIN_BY } } : conflict));
  return { status: 200, body: { operation_id: operationId } };
}

/** 撤销确认不对应：去掉这条记录，专辑回到待处理；不是确认不对应的操作回 404。 */
export function respondToDismissalRevert(data: CurationData, operationId: string): ApiResult {
  const unmatched = data.unmatched.find((entry) => entry.dismissal?.operation_id === operationId);
  if (unmatched !== undefined) {
    data.unmatched = data.unmatched.map((entry) => (entry === unmatched ? { ...entry, dismissal: null } : entry));
    return { status: 200, body: { operation_id: "30000000-0000-4000-8000-0000000000d2", reverts_operation_id: operationId, target_type: "release", target_id: unmatched.release_id, revision: 2 } };
  }
  const item = data.conflicts.find((conflict) => conflict.dismissal?.operation_id === operationId);
  if (item === undefined) return failure(404, "not_found", "没有这条操作");
  data.conflicts = data.conflicts.map((conflict) => (conflict === item ? { ...conflict, dismissal: null } : conflict));
  return { status: 200, body: { operation_id: "30000000-0000-4000-8000-0000000000d2", reverts_operation_id: operationId, target_type: "release", target_id: item.release_id, revision: 2 } };
}

export function respondToCurationOperationRevert(data: CurationData, operationId: string): ApiResult | undefined {
  const match = data.matchUndo.get(operationId);
  const relaxed = data.relaxed.find((item) => item.operation_id === operationId);
  const corrected = data.corrections.items.find((item) => item.fields.some((field) => field.active && field.operation_id === operationId));
  const releaseId = match?.releaseId ?? relaxed?.release_id ?? corrected?.release_id;
  if (releaseId === undefined) {
    const legacy = respondToDismissalRevert(data, operationId);
    return legacy.status === 404 ? undefined : legacy;
  }
  if (match !== undefined) {
    match.restore();
    data.matchUndo.delete(operationId);
  }
  if (relaxed !== undefined) data.relaxed = data.relaxed.filter((item) => item !== relaxed);
  if (corrected !== undefined) {
    corrected.fields = corrected.fields.map((field) => field.operation_id === operationId ? { ...field, active: false, inactive_reason: "reverted" } : field);
    recountCorrections(data);
  }
  return { status: 200, body: { operation_id: matchOperation(data), reverts_operation_id: operationId, target_type: "release", target_id: releaseId, revision: 2 } };
}

/** 汇总与详情共用同一份识别结论；旧冲突及未匹配夹具也可以供新列表使用。 */
export function matchResultsOf(data: CurationData, releaseId: string): ReturnType<typeof decodeReleaseMatchResults> {
  const registered = data.matchResults.get(releaseId);
  if (registered !== undefined) return registered;
  const conflicts = data.conflicts.filter((conflict) => conflict.release_id === releaseId)
    .map(({ release_id: _release, group_id: _group, directory: _directory, title: _title, artist: _artist, artwork: _artwork, categories: _categories, ...result }) => ({ ...result, operation_id: null }));
  const unmatched = data.unmatched.filter((item) => item.release_id === releaseId).map((item) => ({
    ...unmatchedResult(item.source), checked_at: item.checked_at, snapshot_id: item.snapshot_id, dismissal: item.dismissal, operation_id: null,
  }));
  const results = [...conflicts, ...unmatched];
  const sources = data.sources.filter((source) => source.id === "musicbrainz" || (source.id.startsWith("plugin:") && source.capabilities.includes("track_search")))
    .map(({ id, name, enabled, active, inactive_reason }) => ({ id, name, enabled, active, inactive_reason }));
  return { recheckable: results.length > 0, results, sources };
}

export function respondToMatchResults(data: CurationData, releaseId: string): ApiResult {
  return { status: 200, body: matchResultsOf(data, releaseId) };
}

// ---- 模型修正（ADR 0010 第 3 节）----

function recountCorrections(data: CurationData) {
  const active = data.corrections.items.flatMap((item) => item.fields.filter((entry) => entry.active).map(() => item.release_id));
  data.corrections.summary = { corrected_releases: new Set(active).size, written_fields: active.length };
}

export function respondToCorrectionSummary(data: CurationData): ApiResult {
  return { status: 200, body: data.corrections.summary };
}

export function respondToCorrections(data: CurationData, query: URLSearchParams): ApiResult {
  const filters = query.getAll("state");
  const state = filters[0] ?? "active";
  if (filters.length > 1 || (state !== "active" && state !== "inactive")) return failure(400, "invalid_input", "模型修正状态无效。");
  const releaseId = query.get("release_id");
  const items = data.corrections.items.filter((item) => releaseId === null || item.release_id === releaseId);
  const active = items.filter((item) => item.fields.some((entry) => entry.active));
  const inactive = items.filter((item) => item.fields.every((entry) => !entry.active));
  const rows = state === "active" ? active.map((item) => releaseId === null ? item : { ...item, fields: item.fields.filter((entry) => entry.active) }) : inactive;
  const result = paged(rows, query);
  if ("status" in result) return result;
  return {
    status: 200,
    body: {
      items: result.slice,
      pagination: { page: result.page, page_size: result.pageSize, total: rows.length },
      summary: { active: active.length, inactive: inactive.length },
    },
  };
}

/** 撤销修正：全部，或一张发行的；被撤的字段标为不再生效，每张算一次操作。 */
export function respondToCorrectionRevert(data: CurationData, key: string | null, body: unknown): ApiResult {
  data.corrections.reverts.push({ key, body });
  if (key === null) return failure(400, "invalid_input", "请求缺少 Idempotency-Key（UUID）。");
  const request = typeof body === "object" && body !== null ? (body as { scope?: unknown; release_id?: unknown; cursor?: unknown }) : {};
  if (request.scope !== "all" && !(request.scope === "release" && typeof request.release_id === "string")) return failure(400, "invalid_input", "撤销范围无效。");
  const all = request.scope === "all";
  const active = (item: CorrectionPageDTO["items"][number]) => item.fields.some((entry) => entry.active);
  const matched = data.corrections.items.filter((item) => all || item.release_id === request.release_id);
  if (!all && matched.length === 0) return failure(404, "not_found", "发行不存在。");
  // 全部撤销分页：每页至多 revertPage 张，游标是已撤的张数；还有生效的就给下一页游标。
  const targets = all ? matched.filter(active).slice(0, data.corrections.revertPage) : matched;
  let reverted = 0;
  for (const item of targets) {
    if (!active(item)) continue;
    reverted += 1;
    item.fields = item.fields.map((entry) => (entry.active ? { ...entry, active: false, inactive_reason: "reverted" as const } : entry));
  }
  recountCorrections(data);
  const done = Number(typeof request.cursor === "string" ? request.cursor : "0") + reverted;
  const next = all && data.corrections.items.some(active) ? String(done) : null;
  return { status: 200, body: { reverted, skipped: [], next_cursor: next } };
}

/** 重试：搁置的范围回到待修正，并解除拒绝率暂停。 */
export function respondToCorrectionRetry(data: CurationData): ApiResult {
  data.corrections.retries += 1;
  const progress = data.corrections.progress;
  const count = progress.shelved;
  data.corrections.progress = { ...progress, waiting: progress.waiting + count, shelved: 0, pause_reason: null, reason_detail: null };
  return { status: 200, body: { count } };
}

/** 手动重填一张发行所在的范围。 */
export function respondToCorrectionRefill(data: CurationData, releaseId: string): ApiResult {
  const shelved = data.governance?.issues.get(releaseId)?.seed.correctionShelved;
  if (shelved == null && !data.corrections.items.some((item) => item.release_id === releaseId)) return failure(404, "not_found", "此发行没有可修正的目录。");
  data.corrections.refills.push(releaseId);
  data.corrections.progress = { ...data.corrections.progress, waiting: data.corrections.progress.waiting + 1 };
  return { status: 200, body: { count: 1 } };
}

