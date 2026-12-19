import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import type { CorrectionSummaryDTO, RedoPreviewDTO, RedoRunMode } from "./decoders";
import {
  decodeCurationBatch,
  decodeCurationBatchPage,
  decodeCurationClassifications,
  decodeCorrectionPage,
  decodeCorrectionRevert,
  decodeCorrectionSummary,
  decodeCurationConversationPage,
  decodeCurationModelRetry,
  decodeArtistWebQueue,
  decodeDescriptionModelQueue,
  decodeConflictPage,
  decodeUnmatchedPage,
  decodeExternalMatchPreview,
  decodePluginCandidates,
  decodeExternalMatchResult,
  decodeMatchDismissal,
  decodeShelvedPage,
  decodeRetryCount,
  decodeRedoPreview,
  decodeJudgementRedo,
  decodeRedoRun,
  decodeCurationProgress,
  decodeMatchSelection,
  decodeReleaseMatchResults,
  decodeCurationSettings,
  decodeCurationSource,
  decodeCurationSources,
  decodeRelaxedMatchCounts,
  decodeRelaxedMatchPage,
  decodeRelaxedRevert,
  decodeScopeRevert,
  decodeSuppressionPage,
  type ConflictState,
  type ExternalMatchPreviewDTO,
  type PluginCandidatesDTO,
  type ReleaseMatchResultsDTO,
  type ExternalMatchResultDTO,
  type CurationBatchDTO,
  type CurationBatchPageDTO,
  type CurationClassificationsDTO,
  type CorrectionPageDTO,
  type CorrectionRevertDTO,
  type CurationConversationPageDTO,
  type CurationModelProgressDTO,
  type ArtistWebQueueDTO,
  type DescriptionModelQueueDTO,
  type ConflictCategory,
  type ConflictPageDTO,
  type UnmatchedPageDTO,
  type CorrectionState,
  type CurationProgressDTO,
  type ReleaseMatchResultDTO,
  type CurationSettingsDTO,
  type CurationSourceDTO,
  type CurationSourcesDTO,
  type RelaxedMatchCountsDTO,
  type RelaxedMatchPageDTO,
  type RelaxedRevertDTO,
  type RelaxedScope,
  type ScopeRevertDTO,
  type SuppressionPageDTO,
} from "./decoders";

// 自动整理的管理员接口。写接口都要求同源；范围撤销另要求幂等键（一次撤销的各段用同一个键）。

export const CURATION_PAGE_SIZE = 20;

/** 总开关、开启者与暂停。 */
export function fetchCurationSettings(signal?: AbortSignal): Promise<ApiResponse<CurationSettingsDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/settings", signal }, decodeCurationSettings);
}

/**
 * 改总开关、暂停、整理用的模型、同时运行数、每日 token 上限、单次最多发送或单次最多回复（至少一项）；总开关从关到开时服务器同时解除暂停。
 * model 为空串表示用开启者的对话模型；daily_token_limit 为 null 表示不限；max_request_tokens 是正整数，不能为 null；max_output_tokens 为 null 表示不限。返回改后的设置。
 */
export function updateCurationSettings(change: {
  enabled?: boolean;
  paused?: boolean;
  model?: string;
  daily_token_limit?: number | null;
  max_request_tokens?: number;
  max_output_tokens?: number | null;
  model_concurrency?: number;
}): Promise<ApiResponse<CurationSettingsDTO>> {
  return apiRequest({ method: "PUT", path: "/api/v1/admin/curation/settings", body: change }, decodeCurationSettings);
}

/** 各外部源的开关与能不能用，按注册顺序。 */
export function fetchCurationSources(signal?: AbortSignal): Promise<ApiResponse<CurationSourcesDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/sources", signal }, decodeCurationSources);
}

/** 改一个源的开关；返回这一项。 */
export function setCurationSource(id: string, enabled: boolean): Promise<ApiResponse<CurationSourceDTO>> {
  return apiRequest({ method: "PUT", path: `/api/v1/admin/curation/sources/${encodeURIComponent(id)}`, body: { enabled } }, decodeCurationSource);
}

/** 填写或更换一个源的某一把密钥（key 为 null 时清除）；返回这个源的新状态。 */
export function setCurationSourceKey(id: string, name: string, key: string | null): Promise<ApiResponse<CurationSourceDTO>> {
  const path = `/api/v1/admin/curation/sources/${encodeURIComponent(id)}/keys/${encodeURIComponent(name)}` as const;
  return apiRequest(key === null ? { method: "DELETE", path } : { method: "PUT", path, body: { key } }, decodeCurationSource);
}

/** “整理艺人”全量队列的状态。 */
export function fetchArtistWebQueue(signal?: AbortSignal): Promise<ApiResponse<ArtistWebQueueDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/artist-web-search", signal }, decodeArtistWebQueue);
}

/** 开始或接续“整理艺人”（无请求体，202）；停止（200）。都返回最新的队列状态；没配好模型或网页搜索时 409。 */
export function startArtistWebQueue(): Promise<ApiResponse<ArtistWebQueueDTO>> {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/artist-web-search" }, decodeArtistWebQueue);
}

export function stopArtistWebQueue(): Promise<ApiResponse<ArtistWebQueueDTO>> {
  return apiRequest({ method: "DELETE", path: "/api/v1/admin/curation/artist-web-search" }, decodeArtistWebQueue);
}

/** 管理员：“模型补全”队列的状态。 */
export function fetchDescriptionModelQueue(signal?: AbortSignal): Promise<ApiResponse<DescriptionModelQueueDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/description-model", signal }, decodeDescriptionModelQueue);
}

/** 管理员：开始或接续“模型补全”（无请求体，202）。 */
export function startDescriptionModelQueue(): Promise<ApiResponse<DescriptionModelQueueDTO>> {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/description-model" }, decodeDescriptionModelQueue);
}

/** 管理员：停止“模型补全”；已排队的项保留，下次接续。 */
export function stopDescriptionModelQueue(): Promise<ApiResponse<DescriptionModelQueueDTO>> {
  return apiRequest({ method: "DELETE", path: "/api/v1/admin/curation/description-model" }, decodeDescriptionModelQueue);
}

/** 仍生效的模型修正总数（管理员）；查询较重，只在打开设置页和修正结束、撤销后读取。 */
export function fetchCorrectionSummary(signal?: AbortSignal): Promise<ApiResponse<CorrectionSummaryDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/corrections/summary", signal }, decodeCorrectionSummary);
}

/** 后台循环的状态与进度。 */
export function fetchCurationProgress(signal?: AbortSignal): Promise<ApiResponse<CurationProgressDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/progress", signal }, decodeCurationProgress);
}

/** 一张发行在各来源的识别结论（管理员），按来源排序；没有记录时为空数组。 */
export function fetchReleaseMatchResults(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<ReleaseMatchResultsDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/releases/${releaseId}/match-results`, signal }, decodeReleaseMatchResults);
}

/** 有冲突的专辑一页（管理员）：几版都对得上、分不出是哪一版的，等管理员挑一张。 */
export function fetchCurationConflicts(page: number, pageSize: number, signal?: AbortSignal, category?: ConflictCategory, state: ConflictState = "open"): Promise<ApiResponse<ConflictPageDTO>> {
  const query = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
  if (category) query.set("category", category);
  if (state !== "open") query.set("state", state);
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/conflicts?${query.toString()}`, signal }, decodeConflictPage);
}

/** 未匹配的专辑一页（管理员）：程序查过、外部没有找到候选的，等管家或管理员点名外部编号或确认不对应。 */
export function fetchCurationUnmatched(page: number, pageSize: number, signal?: AbortSignal, state: ConflictState = "open"): Promise<ApiResponse<UnmatchedPageDTO>> {
  const query = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
  if (state !== "open") query.set("state", state);
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/unmatched?${query.toString()}`, signal }, decodeUnmatchedPage);
}

/**
 * 管理员挑一张候选，直接写成对应（不再核对）：带这次候选快照与外部编号，用幂等键防重复提交。
 * 快照过期回 409 item_stale。
 */
export function selectMatchCandidate(releaseId: string, choice: { source: string; snapshotId: string; externalId: string }, idempotencyKey: string): Promise<ApiResponse<ReleaseMatchResultDTO>> {
  return apiRequest(
    {
      method: "POST",
      path: `/api/v1/admin/curation/releases/${releaseId}/match-selection`,
      body: { source: choice.source, snapshot_id: choice.snapshotId, external_id: choice.externalId },
      idempotencyKey,
    },
    decodeMatchSelection,
  );
}

/** 点名的对象：来源（musicbrainz 或 plugin:<id>）与外部编号；MusicBrainz 可以是编号或发行页地址，由后端解析。 */
export type ExternalPick = { source: string; externalId: string };

/** 外部编号点名的预览：看会写成哪一版、改动哪些字段；不核对名字与结构。 */
export function previewExternalMatch(releaseId: string, pick: ExternalPick, signal?: AbortSignal): Promise<ApiResponse<ExternalMatchPreviewDTO>> {
  return apiRequest(
    { method: "POST", path: `/api/v1/admin/curation/releases/${releaseId}/external-match/preview`, body: { entity: "release", source: pick.source, external_id: pick.externalId }, signal },
    decodeExternalMatchPreview,
  );
}

/** 外部编号点名：与预览同样的输入，直接写到所选发行（可以撤销）；状态已变回 409 item_stale。 */
export function applyExternalMatch(releaseId: string, pick: ExternalPick, idempotencyKey: string): Promise<ApiResponse<ExternalMatchResultDTO>> {
  return apiRequest(
    { method: "POST", path: `/api/v1/admin/curation/releases/${releaseId}/external-match`, body: { entity: "release", source: pick.source, external_id: pick.externalId }, idempotencyKey },
    decodeExternalMatchResult,
  );
}

/** 按名字搜一个插件的候选（默认用本地标题与专辑艺人）。 */
export function fetchPluginCandidates(releaseId: string, source: string, signal?: AbortSignal): Promise<ApiResponse<PluginCandidatesDTO>> {
  const query = new URLSearchParams({ source });
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/releases/${releaseId}/plugin-candidates?${query.toString()}`, signal }, decodePluginCandidates);
}

/** 确认都不匹配：一次忽略这张专辑所有没认出的来源（含插件），连带核对“线索不足”；本地文件变了才会重新识别。撤销这次操作全部恢复。 */
export function dismissReleaseSources(releaseId: string, reason: string, idempotencyKey: string): Promise<ApiResponse<{ operation_id: string }>> {
  return apiRequest(
    { method: "POST", path: `/api/v1/admin/curation/releases/${releaseId}/match-dismissal`, body: { scope: "release", reason }, idempotencyKey },
    decodeMatchDismissal,
  );
}

/**
 * 确认不对应：冲突带这次候选快照，未匹配带列表给的文件摘要（有快照时也带上）；本地文件变了才会重新识别。快照、文件或结论已变回 409 item_stale。
 */
export function dismissMatchConflict(
  releaseId: string,
  dismissal: { source: string; snapshotId: string | null; fileDigest?: string | undefined; reason: string },
  idempotencyKey: string,
): Promise<ApiResponse<{ operation_id: string }>> {
  return apiRequest(
    {
      method: "POST",
      path: `/api/v1/admin/curation/releases/${releaseId}/match-dismissal`,
      body: {
        source: dismissal.source,
        ...(dismissal.snapshotId === null ? {} : { snapshot_id: dismissal.snapshotId }),
        ...(dismissal.fileDigest === undefined ? {} : { file_digest: dismissal.fileDigest }),
        reason: dismissal.reason,
      },
      idempotencyKey,
    },
    decodeMatchDismissal,
  );
}

/** 管理员一键采用 MusicBrainz 的写法（自动层，可撤销）；依据过期时回 409。成功只需知道已写入。 */
export function adoptMusicBrainzName(releaseId: string, name: { targetId: string; field: string; basisOperationId: string; revision: number }, idempotencyKey: string): Promise<ApiResponse<null>> {
  return apiRequest(
    {
      method: "POST",
      path: `/api/v1/admin/curation/releases/${releaseId}/adopt-name`,
      body: { target_id: name.targetId, field: name.field, basis_operation_id: name.basisOperationId, expected_revision: name.revision },
      idempotencyKey,
    },
    () => null,
  );
}

/**
 * 整组采用 MusicBrainz 的写法（例如 34 首曲目艺人）：一个事务，任一项依据过期则整组不写，回 409；
 * 写入的修改归为同一批，可在修改记录里整批撤销。成功只需知道已写入。
 */
export function adoptMusicBrainzNames(releaseId: string, names: readonly { targetId: string; field: string; basisOperationId: string; revision: number }[], idempotencyKey: string): Promise<ApiResponse<null>> {
  return apiRequest(
    {
      method: "POST",
      path: `/api/v1/admin/curation/releases/${releaseId}/adopt-names`,
      body: { items: names.map((name) => ({ target_id: name.targetId, field: name.field, basis_operation_id: name.basisOperationId, expected_revision: name.revision })) },
      idempotencyKey,
    },
    () => null,
  );
}

/** 手动重查一张普通未匹配的发行（只走程序，不交模型）；服务器接受后返回 202 空体，结果由后台写回。 */
export function recheckRelease(releaseId: string): Promise<ApiResponse<null>> {
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/releases/${releaseId}/recheck` }, () => null);
}

/**
 * 手动测试一次模型连接（不写库、不建整理会话）：成功时解除配置错误或空返回造成的暂停并唤醒调度；
 * 返回更新后的模型层状态。只在模型层的 can_retry 为 true 时可用。
 */
export function retryCurationModel(): Promise<ApiResponse<CurationModelProgressDTO>> {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/model/retry" }, decodeCurationModelRetry);
}

/** 可见发行按本地分类的计数（每次实时计算，不轮询）。 */
export function fetchCurationClassifications(signal?: AbortSignal): Promise<ApiResponse<CurationClassificationsDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/classifications", signal }, decodeCurationClassifications);
}

/** 批次，最新的在前。 */
export function fetchCurationBatches(page: number, signal?: AbortSignal): Promise<ApiResponse<CurationBatchPageDTO>> {
  const query = new URLSearchParams({ page: String(page), page_size: String(CURATION_PAGE_SIZE) });
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/batches?${query.toString()}`, signal }, decodeCurationBatchPage);
}

/** 单个批次（撤销这一批之后读权威的总数）。 */
export function fetchCurationBatch(id: string, signal?: AbortSignal): Promise<ApiResponse<CurationBatchDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/batches/${encodeURIComponent(id)}`, signal }, decodeCurationBatch);
}

export type RevertScope = { kind: "batch"; id: string } | { kind: "provider"; provider: string };

/**
 * 按批或按来源撤销的一段（至多 100 条）：第一次不带游标，之后带上一段的 next_cursor，同一次撤销的各段用同一个幂等键。
 * 同键重试不会重复撤销（已撤销的不再是候选）。
 */
export function revertCurationScope(scope: RevertScope, cursor: string | null, idempotencyKey: string): Promise<ApiResponse<ScopeRevertDTO>> {
  const body = cursor === null ? { scope } : { scope, cursor };
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/reverts", body, idempotencyKey }, decodeScopeRevert);
}

/** 放宽规则匹配的张数：全部与版本存疑（按发行去重）。 */
export function fetchRelaxedMatchCounts(signal?: AbortSignal): Promise<ApiResponse<RelaxedMatchCountsDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/relaxed-matches/counts", signal }, decodeRelaxedMatchCounts);
}

/** 放宽规则匹配的一页：按查询时间从新到旧。 */
export function fetchRelaxedMatches(scope: RelaxedScope, page: number, pageSize: number, signal?: AbortSignal, releaseId?: string): Promise<ApiResponse<RelaxedMatchPageDTO>> {
  const query = new URLSearchParams({ scope, page: String(page), page_size: String(pageSize) });
  if (releaseId !== undefined) query.set("release_id", releaseId);
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/relaxed-matches?${query.toString()}`, signal }, decodeRelaxedMatchPage);
}

/**
 * 撤销放宽规则匹配的一段（至多 100 张发行）：第一次不带游标，之后带上一段的 next_cursor，同一次撤销的各段用同一个幂等键与范围。
 * 同键同范围同游标重放返回该段第一次的结果；同键换范围是 409 idempotency_conflict。
 */
export function revertRelaxedMatches(scope: RelaxedScope, cursor: string | null, idempotencyKey: string): Promise<ApiResponse<RelaxedRevertDTO>> {
  const body = cursor === null ? { scope } : { scope, cursor };
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/relaxed-matches/revert", body, idempotencyKey }, decodeRelaxedRevert);
}

/** “不再提出”的标记，最新的在前。 */
export function fetchSuppressions(page: number, signal?: AbortSignal): Promise<ApiResponse<SuppressionPageDTO>> {
  const query = new URLSearchParams({ page: String(page), page_size: String(CURATION_PAGE_SIZE) });
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/suppressions?${query.toString()}`, signal }, decodeSuppressionPage);
}

/** 清除一条标记（封面与歌词的一对一起清除）；成功是 204。 */
export function clearSuppression(id: string): Promise<ApiResponse<null>> {
  return apiRequest({ method: "DELETE", path: `/api/v1/admin/curation/suppressions/${encodeURIComponent(id)}` }, () => null);
}

/** 当前管理员名下的自动整理会话（M7 D），新的在前；不在普通会话列表里，打开、接回与续聊用管家的会话页。 */
export function fetchCurationConversations(page: number, pageSize: number, signal?: AbortSignal): Promise<ApiResponse<CurationConversationPageDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/conversations?page=${page}&page_size=${pageSize}`, signal }, decodeCurationConversationPage);
}

export function fetchShelvedItems(page: number, signal?: AbortSignal) {
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/shelved?page=${page}&page_size=${CURATION_PAGE_SIZE}`, signal }, decodeShelvedPage);
}

export function retryCuration(target: string, idempotencyKey: string) {
  const path = target === "releases" ? "recheck" : target === "shelved" ? "shelved/retry" : `shelved/${encodeURIComponent(target)}/retry`;
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/${path}`, idempotencyKey }, decodeRetryCount);
}

// ---- 模型修正（ADR 0010 第 3 节）----

/** 模型修正过的发行，分页；每页至多 100 张。 */
export function fetchCorrections(page: number, pageSize: number, signal?: AbortSignal, state?: CorrectionState, releaseId?: string): Promise<ApiResponse<CorrectionPageDTO>> {
  const query = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
  if (state) query.set("state", state);
  if (releaseId !== undefined) query.set("release_id", releaseId);
  return apiRequest({ method: "GET", path: `/api/v1/admin/curation/corrections?${query.toString()}`, signal }, decodeCorrectionPage);
}

export type CorrectionRevertTarget = { scope: "all" } | { scope: "release"; releaseId: string };

/**
 * 撤销模型修正：全部，或一张发行的（同一目录里其他发行的修正保留）；同一个幂等键重放返回原结果。
 * 全部撤销分页进行，续页带上一页的 next_cursor；按发行一次完成，不带游标。
 */
export function revertCorrections(target: CorrectionRevertTarget, cursor: string | null, idempotencyKey: string): Promise<ApiResponse<CorrectionRevertDTO>> {
  const body = target.scope === "release" ? { scope: "release", release_id: target.releaseId } : cursor === null ? { scope: "all" } : { scope: "all", cursor };
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/corrections/revert", body, idempotencyKey }, decodeCorrectionRevert);
}

/** 把搁置的目录范围放回待修正，并解除拒绝率暂停；count 是放回的范围数。 */
export function retryCorrections(idempotencyKey: string): Promise<ApiResponse<{ count: number }>> {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/corrections/retry", idempotencyKey }, decodeRetryCount);
}

/** 重新修正一张发行所在的目录范围（不论来源文字有没有变）。 */
export function refillCorrection(releaseId: string, idempotencyKey: string): Promise<ApiResponse<{ count: number }>> {
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/releases/${encodeURIComponent(releaseId)}/correction`, idempotencyKey }, decodeRetryCount);
}

// ---- 全库重做（全部重新修正、查询、判断与全库重扫）----

/** 各个全部重做涉及的数量、模型与外部查询能不能用、进行中的全库重扫；确认框打开时读。 */
export function fetchRedoPreview(signal?: AbortSignal): Promise<ApiResponse<RedoPreviewDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/curation/redo/preview", signal }, decodeRedoPreview);
}

/** 全部重新修正：所有目录交给模型重做，新结果出来前旧的修正照常显示。 */
export function redoCorrections(idempotencyKey: string) {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/corrections/redo", idempotencyKey }, decodeRetryCount);
}

/** 全部重新查询：已确定的匹配也重查（人工选定的等不动），排在平时的工作之后。 */
export function requeryAll(idempotencyKey: string) {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/requery", body: { scope: "all" }, idempotencyKey }, decodeRetryCount);
}

/** 全部重新判断：unsettled 只重判没定论的，all 模型判过的全部重判、结论变了才替换。 */
export function redoJudgements(mode: "unsettled" | "all", idempotencyKey: string) {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/judgements/redo", body: { mode }, idempotencyKey }, decodeJudgementRedo);
}

/** 开始全库重扫：程序扫描、模型修正、外部查询、模型判断依次执行。 */
export function startRedoRun(mode: RedoRunMode, idempotencyKey: string) {
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/redo-runs", body: { mode }, idempotencyKey }, decodeRedoRun);
}

/** 停止全库重扫：在扫描阶段同时停止扫描，已经排上但还没做的撤回，在途的做完。 */
export function cancelRedoRun(runId: string, idempotencyKey: string) {
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/redo-runs/${encodeURIComponent(runId)}/cancel`, idempotencyKey }, decodeRedoRun);
}
