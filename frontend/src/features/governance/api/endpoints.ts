import type { ApiResponse } from "../../../shared/api";
import { apiRequest, apiUpload } from "../../../shared/api";
import { decodeDescriptionModel, type DescriptionModelDTO } from "../../../shared/api/media-text";
import {
  decodeCorrectionRetry,
  decodeArtistCandidatePage,
  decodeIdentityDecision,
  decodeVerificationDecision,
  decodeArtistIgnoreResult,
  decodeArtistMergeResult,
  decodeArtistMergedSources,
  decodeArtistRenameResult,
  decodeArtistAliasResult,
  decodeArtistSplitPreview,
  decodeArtistSplitResult,
  decodeClaimDetail,
  decodeClaimHints,
  decodeClaimPreview,
  decodeClaimResult,
  decodeCorrectionResult,
  decodeCorrectionState,
  decodeTrackCorrectionResult,
  decodeTrackCorrectionState,
  decodeGroupChangeResult,
  decodeGroupDefaultResult,
  decodeIssueReviewResult,
  decodeMergePreview,
  decodeMergeResult,
  decodeOperationPage,
  decodeOperationGroupPage,
  decodeBatchRevert,
  decodeReleaseIssues,
  decodeReleaseAttachments,
  decodeReleaseArtworkResult,
  decodeReleaseDescriptionResult,
  decodeRevertResult,
  type ArtistCandidateKind,
  type ArtistCandidatePageDTO,
  type BatchRevertDTO,
  type OperationGroupPageDTO,
  type ArtistIgnoreResultDTO,
  type ArtistMergeResultDTO,
  type ArtistMergedSourceDTO,
  type ArtistRenameResultDTO,
  type ArtistAliasResultDTO,
  type ArtistSplitPreviewDTO,
  type ArtistSplitResultDTO,
  type ClaimDetailDTO,
  type ClaimHintsDTO,
  type ClaimPreviewDTO,
  type ClaimResultDTO,
  type MergePreviewDTO,
  type MergeResultDTO,
  type CorrectableField,
  type TrackCorrectableField,
  type CorrectionResultDTO,
  type CorrectionStateDTO,
  type TrackCorrectionResultDTO,
  type TrackCorrectionStateDTO,
  type GroupChangeResultDTO,
  type GroupDefaultResultDTO,
  type IssueReviewResultDTO,
  type OperationPageDTO,
  type ReleaseIssuesDTO,
  type ReleaseAttachmentsDTO,
  type ReleaseArtworkResultDTO,
  type ReleaseDescriptionResultDTO,
  type ReviewableIssue,
  type RevertResultDTO,
} from "./decoders";

/**
 * 对一个字段的修改：set 是改成某个值（等于扫描值也是有效修正，用来确认扫描值），null 是明确设为空，
 * clear 是删除修正、回到当前的扫描值。年份的值是整数，其余是字符串。
 */
export type CorrectionChangeBody = { mode: "set"; value: string | number | string[] } | { mode: "null" } | { mode: "clear" };

export type CorrectionChanges = Partial<Record<CorrectableField, CorrectionChangeBody>>;

// 下面所有写接口都要求幂等键（UUID）与同源请求：同一个键、同一个请求体重放会得到第一次的响应，不会重复执行；
// 发行 ID 与操作 ID 由调用方先用 isUuid 校验，不是 UUID 的值不会发请求。

/** 编辑发行信息用的修正状态（仅管理员）：当前人工修改版本号与九个字段的扫描值、修正、有效值与不确定标记。 */
export function fetchCorrections(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<CorrectionStateDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/corrections`, signal }, decodeCorrectionState);
}

/** 修正发行的字段：必须带界面上看到的人工修改版本号，发行在此期间被修改过时返回 409 revision_conflict。 */
export function correctRelease(
  releaseId: string,
  expectedRevision: number,
  changes: CorrectionChanges,
  idempotencyKey: string,
): Promise<ApiResponse<CorrectionResultDTO>> {
  return apiRequest(
    { method: "PATCH", path: `/api/v1/releases/${releaseId}/corrections`, body: { expected_revision: expectedRevision, changes }, idempotencyKey },
    decodeCorrectionResult,
  );
}

export type GroupChangeBody = { action: "join"; group_id: string } | { action: "detach" };

/** 调整发行所在的组：join 归入另一张专辑，detach 移出为独立专辑；同样要带人工修改版本号。 */
export function changeReleaseGroup(
  releaseId: string,
  expectedRevision: number,
  change: GroupChangeBody,
  idempotencyKey: string,
): Promise<ApiResponse<GroupChangeResultDTO>> {
  return apiRequest(
    { method: "POST", path: `/api/v1/releases/${releaseId}/group`, body: { expected_revision: expectedRevision, ...change }, idempotencyKey },
    decodeGroupChangeResult,
  );
}

/**
 * 设定或清除专辑的默认版本：releaseId 是要设为默认版本的发行，null 是改回自动选择。要带界面上看到的专辑的人工修改版本号
 * （组详情的 revision），专辑在此期间被设定过时返回 409 revision_conflict；版本不在这张专辑里是 409 not_in_group。
 */
export function setGroupDefault(groupId: string, expectedRevision: number, releaseId: string | null, idempotencyKey: string): Promise<ApiResponse<GroupDefaultResultDTO>> {
  return apiRequest(
    { method: "POST", path: `/api/v1/release-groups/${groupId}/default`, body: { expected_revision: expectedRevision, release_id: releaseId }, idempotencyKey },
    decodeGroupDefaultResult,
  );
}

export type OperationListParams = {
  page: number;
  pageSize: number;
  /** 只看这个发行的记录。 */
  releaseId?: string | undefined;
  /** 只看这张专辑的记录（专辑目标的记录，如默认版本）；与 releaseId 同时给出时取两者的并集。 */
  groupId?: string | undefined;
  /** 只看这位艺人的记录（M5 ⑤：它作为目标、被并入或被恢复的都算）；与上面两项同时给出时取并集。 */
  artistId?: string | undefined;
  /** 自动整理的筛选（M7 E1）：与上面的目标筛选之间是“并且”；provider 隐含 source=curation。 */
  source?: "curation" | undefined;
  provider?: string | undefined;
  batchId?: string | undefined;
  signal?: AbortSignal | undefined;
};

/** 专辑详情的修改记录（仅管理员）：按批合并，最新的组在前；发行与专辑两个筛选取并集。 */
export function fetchOperationGroups(params: { releaseId: string; groupId: string; limit: number; signal?: AbortSignal | undefined }): Promise<ApiResponse<OperationGroupPageDTO>> {
  const query = new URLSearchParams({ release_id: params.releaseId, group_id: params.groupId, limit: String(params.limit) });
  return apiRequest({ method: "GET", path: `/api/v1/operations/groups?${query}`, signal: params.signal }, decodeOperationGroupPage);
}

/** 撤销一批里这个版本（及其曲目、所在专辑）的修改；一段最多 100 条，有 next_cursor 时用它继续。 */
export function revertOperationBatch(batchId: string, releaseId: string, cursor: string | null, idempotencyKey: string): Promise<ApiResponse<BatchRevertDTO>> {
  const scope = { kind: "batch", id: batchId, release_id: releaseId };
  return apiRequest({ method: "POST", path: "/api/v1/admin/curation/reverts", body: cursor === null ? { scope } : { scope, cursor }, idempotencyKey }, decodeBatchRevert);
}

/** 操作记录（仅管理员）：按时间倒序分页，可按发行与专辑筛选（都给出时取并集）。 */
export function fetchOperations(params: OperationListParams): Promise<ApiResponse<OperationPageDTO>> {
  const query = new URLSearchParams({ page: String(params.page), page_size: String(params.pageSize) });
  if (params.releaseId !== undefined) query.set("release_id", params.releaseId);
  if (params.groupId !== undefined) query.set("group_id", params.groupId);
  if (params.artistId !== undefined) query.set("artist_id", params.artistId);
  if (params.source !== undefined) query.set("source", params.source);
  if (params.provider !== undefined) query.set("provider", params.provider);
  if (params.batchId !== undefined) query.set("batch_id", params.batchId);
  return apiRequest({ method: "GET", path: `/api/v1/operations?${query}`, signal: params.signal }, decodeOperationPage);
}

/** 撤销一条操作：没有请求体；只有目标（发行或专辑）上最近一次修改可以撤销。 */
export function revertOperation(operationId: string, idempotencyKey: string): Promise<ApiResponse<RevertResultDTO>> {
  return apiRequest({ method: "POST", path: `/api/v1/operations/${operationId}/revert`, idempotencyKey }, decodeRevertResult);
}

/** 一个版本的全部问题（仅管理员）：字段、归组冲突与缺失曲目，可以核对的问题带依据令牌与核对状态。 */
export function fetchReleaseIssues(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<ReleaseIssuesDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/issues`, signal }, decodeReleaseIssues);
}

/** 发行的图片附件与当前手动封面（仅管理员，更换封面用）。 */
export function fetchReleaseAttachments(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<ReleaseAttachmentsDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/attachments`, signal }, decodeReleaseAttachments);
}

/** 把一张附图设为手动封面：带附图列表读到的版本号。 */
export function setReleaseArtwork(releaseId: string, body: { expectedRevision: number; rootId: string; path: string }, idempotencyKey: string): Promise<ApiResponse<ReleaseArtworkResultDTO>> {
  return apiRequest(
    { method: "PUT", path: `/api/v1/releases/${releaseId}/artwork`, body: { source: "attachment", root_id: body.rootId, path: body.path, expected_revision: body.expectedRevision }, idempotencyKey },
    decodeReleaseArtworkResult,
  );
}

/** 上传一张本地图片作为手动封面（存进曲库数据目录，不写音乐文件夹）。 */
export function uploadReleaseArtwork(releaseId: string, params: { expectedRevision: number; file: File }, idempotencyKey: string): Promise<ApiResponse<ReleaseArtworkResultDTO>> {
  const form = new FormData();
  form.set("expected_revision", String(params.expectedRevision));
  form.set("image", params.file);
  return apiUpload({ method: "PUT", path: `/api/v1/releases/${releaseId}/artwork/upload`, form, idempotencyKey }, decodeReleaseArtworkResult);
}

/** 清除手动封面，恢复自动选择。 */
export function clearReleaseArtwork(releaseId: string, expectedRevision: number, idempotencyKey: string): Promise<ApiResponse<ReleaseArtworkResultDTO>> {
  return apiRequest({ method: "DELETE", path: `/api/v1/releases/${releaseId}/artwork`, body: { expected_revision: expectedRevision }, idempotencyKey }, decodeReleaseArtworkResult);
}

/** 保存版本的手动介绍（替换这个版本当前显示的介绍）：带版本详情读到的版本号。 */
export function putReleaseDescription(releaseId: string, body: { expectedRevision: number; text: string; lang: "zh" | "en" }, idempotencyKey: string): Promise<ApiResponse<ReleaseDescriptionResultDTO>> {
  return apiRequest(
    { method: "PUT", path: `/api/v1/releases/${releaseId}/description`, body: { expected_revision: body.expectedRevision, text: body.text, lang: body.lang }, idempotencyKey },
    decodeReleaseDescriptionResult,
  );
}

/** 管理员：这个版本的模型补全状态（介绍由模型联网写）。 */
export function fetchReleaseDescriptionModel(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<DescriptionModelDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/description-model`, signal }, decodeDescriptionModel);
}

/** 管理员：把这个版本排进模型补全（无请求体）。受理时 202 并返回最新状态；没配好时 409，不需要补时 409 description_not_needed。 */
export function startReleaseDescriptionModel(releaseId: string): Promise<ApiResponse<DescriptionModelDTO>> {
  return apiRequest({ method: "POST", path: `/api/v1/releases/${releaseId}/description-model` }, decodeDescriptionModel);
}

/** 标记版本当前显示的介绍有误：手动介绍删掉；外部介绍删掉并不再写入同一条。 */
export function rejectReleaseDescription(releaseId: string, expectedRevision: number, idempotencyKey: string): Promise<ApiResponse<ReleaseDescriptionResultDTO>> {
  return apiRequest({ method: "POST", path: `/api/v1/releases/${releaseId}/description/reject`, body: { expected_revision: expectedRevision }, idempotencyKey }, decodeReleaseDescriptionResult);
}

/** 核对的请求体：review 带页面读到的依据令牌（页面打开之后问题变了时 409 issue_changed），unreview 取消核对。 */
/** reason 只用于两类封面待处理：保持没有封面时必须写理由。 */
export type IssueReviewBody = { action: "review"; basis: string; reason?: string } | { action: "unreview" };

/** 核对或取消核对一类问题：要带页面读到的发行的人工修改版本号。 */
export function reviewReleaseIssue(
  releaseId: string,
  expectedRevision: number,
  issue: ReviewableIssue,
  body: IssueReviewBody,
  idempotencyKey: string,
): Promise<ApiResponse<IssueReviewResultDTO>> {
  return apiRequest(
    { method: "POST", path: `/api/v1/releases/${releaseId}/issue-review`, body: { expected_revision: expectedRevision, issue, ...body }, idempotencyKey },
    decodeIssueReviewResult,
  );
}

/** 一个待认领的旧版本（仅管理员）：留着的修改明细与推荐的新版本；不满足待认领的判定时 404。 */
export function fetchClaim(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<ClaimDetailDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/release-claims/${releaseId}`, signal }, decodeClaimDetail);
}

/** 把这个可见版本列为推荐的待认领旧版本（仅管理员，最多 3 个），专辑详情据此提示“可能接替了已不可见的《…》”。 */
export function fetchClaimHints(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<ClaimHintsDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/claim-hints`, signal }, decodeClaimHints);
}

/**
 * 认领的预览（仅管理员）：把旧版本 sourceId 认领给新版本 releaseId，逐项说明哪些会迁移、哪些因为新版本已有而保留、哪张专辑会改回自动选择，
 * 以及两个版本的版本号和提交时要带回的令牌。新版本不可见或旧版本不存在 404，旧版本现在不需要认领 409 not_claimable。
 */
export function fetchClaimPreview(releaseId: string, sourceId: string, signal?: AbortSignal): Promise<ApiResponse<ClaimPreviewDTO>> {
  const query = new URLSearchParams({ source: sourceId });
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/claim-preview?${query}`, signal }, decodeClaimPreview);
}

export type ClaimBody = {
  /** 新版本的人工修改版本号（预览里的 revision）。 */
  expectedRevision: number;
  sourceId: string;
  /** 旧版本的人工修改版本号（预览里的 source_revision）。 */
  sourceRevision: number;
  /** 预览令牌：提交时状态与预览不同（页面打开之后又扫描或修改过）返回 409 claim_changed。 */
  preview: string;
};

/**
 * 把旧版本上的人工修改一次迁给新版本：要带预览里的两个版本号和令牌，任一过期返回 409 revision_conflict 或 claim_changed，
 * 页面重新读取预览。同样要求幂等键与同源请求。
 */
export function claimRelease(releaseId: string, body: ClaimBody, idempotencyKey: string): Promise<ApiResponse<ClaimResultDTO>> {
  return apiRequest(
    {
      method: "POST",
      path: `/api/v1/releases/${releaseId}/claim`,
      body: { expected_revision: body.expectedRevision, source_release_id: body.sourceId, source_revision: body.sourceRevision, preview: body.preview },
      idempotencyKey,
    },
    decodeClaimResult,
  );
}

/**
 * 发行整张并入的预览（M7 H，仅管理员）：把 sourceId 整张并入 releaseId 之后的碟序、合并期间不显示的内容与收藏的去向，以及提交时要带回的令牌。
 * 已并入别处 409 release_merged，来源已有别的发行并入 409 merge_chain，任一不存在或不可见 404，合起来超过上限 409 release_too_large。
 */
export function fetchMergePreview(releaseId: string, sourceId: string, signal?: AbortSignal): Promise<ApiResponse<MergePreviewDTO>> {
  const query = new URLSearchParams({ source: sourceId });
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/merge-preview?${query}`, signal }, decodeMergePreview);
}

/** 把 sourceId 整张并入 releaseId：带预览令牌，预览之后有扫描或修改返回 409 merge_changed。要求幂等键与同源请求。 */
export function mergeRelease(releaseId: string, sourceId: string, token: string, idempotencyKey: string): Promise<ApiResponse<MergeResultDTO>> {
  return apiRequest({ method: "POST", path: `/api/v1/releases/${releaseId}/merge`, body: { source_release_id: sourceId, token }, idempotencyKey }, decodeMergeResult);
}

// ---- 艺人的治理（M5 ⑤，管理员）----
// 写接口都要求幂等键与同源请求；预期版本号来自页面读到的艺人详情。艺人数据还在整理时新的写操作返回 409 artist_catalog_not_ready。

/** 把 source 并入路径里的艺人（target）：source 的名字变成 target 的别名。双方都带预期版本号。 */
export function mergeArtist(
  targetId: string,
  body: { expectedRevision: number; sourceId: string; sourceExpectedRevision: number },
  idempotencyKey: string,
): Promise<ApiResponse<ArtistMergeResultDTO>> {
  return apiRequest(
    {
      method: "POST",
      path: `/api/v1/artists/${targetId}/merge`,
      body: { expected_revision: body.expectedRevision, source_artist_id: body.sourceId, source_expected_revision: body.sourceExpectedRevision },
      idempotencyKey,
    },
    decodeArtistMergeResult,
  );
}

/** 之前并入这位艺人、现在可以拆回原身份的艺人（管理员只读）。 */
export function fetchArtistMergedSources(artistId: string, signal?: AbortSignal): Promise<ApiResponse<{ items: ArtistMergedSourceDTO[] }>> {
  return apiRequest({ method: "GET", path: `/api/v1/artists/${artistId}/merged-sources`, signal }, decodeArtistMergedSources);
}

/** 拆开的范围：别名整体拆回，或在选中的专辑上把这些名字分给另一位艺人。 */
export type ArtistSplitScope = { mode: "aliases"; nameKeyIds: readonly string[] } | { mode: "albums"; groupIds: readonly string[]; nameKeyIds: readonly string[] };

function scopeBody(scope: ArtistSplitScope) {
  return scope.mode === "aliases" ? { mode: "aliases", name_key_ids: scope.nameKeyIds } : { mode: "albums", group_ids: scope.groupIds, name_key_ids: scope.nameKeyIds };
}

/** 拆开前的预览（只读，不写操作记录）：会动到多少版本与曲目，以及提交时要带回的依据。 */
export function previewArtistSplit(artistId: string, scope: ArtistSplitScope, signal?: AbortSignal): Promise<ApiResponse<ArtistSplitPreviewDTO>> {
  return apiRequest({ method: "POST", path: `/api/v1/artists/${artistId}/split-preview`, body: scopeBody(scope), signal }, decodeArtistSplitPreview);
}

/** 拆给谁：新的艺人（可以给一个显示名），或恢复之前合并进来的那位（它现在指向这位艺人）。 */
export type ArtistSplitTarget = { kind: "new"; displayName?: string | undefined } | { kind: "restore"; artistId: string; expectedRevision: number };

export function splitArtist(
  artistId: string,
  body: { expectedRevision: number; basis: string; scope: ArtistSplitScope; target: ArtistSplitTarget },
  idempotencyKey: string,
): Promise<ApiResponse<ArtistSplitResultDTO>> {
  const target =
    body.target.kind === "new"
      ? { kind: "new", ...(body.target.displayName === undefined ? {} : { display_name: body.target.displayName }) }
      : { kind: "restore", artist_id: body.target.artistId, expected_revision: body.target.expectedRevision };
  return apiRequest(
    { method: "POST", path: `/api/v1/artists/${artistId}/split`, body: { ...scopeBody(body.scope), expected_revision: body.expectedRevision, basis: body.basis, target }, idempotencyKey },
    decodeArtistSplitResult,
  );
}

/** 改主显示名（set），或改回按最常见的写法自动显示（auto）。 */
export function renameArtist(
  artistId: string,
  body: { expectedRevision: number; name: { mode: "set"; name: string } | { mode: "auto" } },
  idempotencyKey: string,
): Promise<ApiResponse<ArtistRenameResultDTO>> {
  return apiRequest(
    { method: "PATCH", path: `/api/v1/artists/${artistId}/name`, body: { expected_revision: body.expectedRevision, ...body.name }, idempotencyKey },
    decodeArtistRenameResult,
  );
}

/** 给艺人加一个手动别名（只用于搜索、名字列表与默认名称的候选，不参与扫描识别）。与这位艺人已有名字重复时 409 alias_exists。 */
export function addArtistAlias(artistId: string, body: { expectedRevision: number; name: string }, idempotencyKey: string): Promise<ApiResponse<ArtistAliasResultDTO>> {
  return apiRequest({ method: "POST", path: `/api/v1/artists/${artistId}/aliases`, body: { expected_revision: body.expectedRevision, name: body.name }, idempotencyKey }, decodeArtistAliasResult);
}

/** 删除一个手动别名；正被用作默认名称时 409 alias_in_use，已不存在时 404 alias_not_found。 */
export function removeArtistAlias(artistId: string, body: { expectedRevision: number; aliasId: string }, idempotencyKey: string): Promise<ApiResponse<ArtistAliasResultDTO>> {
  return apiRequest(
    { method: "DELETE", path: `/api/v1/artists/${artistId}/aliases/${body.aliasId}`, body: { expected_revision: body.expectedRevision }, idempotencyKey },
    decodeArtistAliasResult,
  );
}

/**
 * 忽略（ignored=true）或恢复（false）一条“重复艺人”的提示：名字候选按看到的名字键对记住；同一外部艺人带 externalId、键对为空，
 * 只能忽略，恢复是撤销那次忽略的操作。
 */
export function ignoreArtistCandidate(
  artistId: string,
  body: { expectedRevision: number; otherId: string; otherExpectedRevision: number; keyPairs: readonly { left_key_id: string; right_key_id: string }[]; ignored: boolean; externalId?: string | undefined },
  idempotencyKey: string,
): Promise<ApiResponse<ArtistIgnoreResultDTO>> {
  return apiRequest(
    {
      method: "POST",
      path: `/api/v1/artists/${artistId}/candidate-ignore`,
      body: {
        expected_revision: body.expectedRevision,
        other_artist_id: body.otherId,
        other_expected_revision: body.otherExpectedRevision,
        key_pairs: body.keyPairs,
        ignored: body.ignored,
        ...(body.externalId === undefined ? {} : { external_id: body.externalId }),
      },
      idempotencyKey,
    },
    decodeArtistIgnoreResult,
  );
}

/**
 * “重复艺人”的候选，一页（管理员）。待处理的按证据数降序；ignored 为 true 时是已忽略的，最近忽略的在前。
 * 艺人数据还在整理时返回 503 artist_catalog_preparing。
 */
export function fetchArtistCandidates(params: { page: number; pageSize: number; ignored: boolean; kind?: ArtistCandidateKind | undefined; signal?: AbortSignal | undefined }): Promise<ApiResponse<ArtistCandidatePageDTO>> {
  const query = new URLSearchParams({ page: String(params.page), page_size: String(params.pageSize) });
  if (params.kind !== undefined && params.kind !== "name") query.set("kind", params.kind);
  if (params.ignored) query.set("ignored", "true");
  return apiRequest({ method: "GET", path: `/api/v1/artist-candidates?${query}`, signal: params.signal }, decodeArtistCandidatePage);
}

/** 一个曲目字段的修改：set 写人工修正，clear 去掉人工修正（显示回到自动补全的值或扫描值）。两个字段都不能留空。 */
/** 曲目字段的一项修改：set 带统一编码的值（文字、整数、署名或作品数组），null 是明确留空，clear 去掉人工修正。 */
export type TrackCorrectionChange = { mode: "set"; value: unknown } | { mode: "null" } | { mode: "clear" };

/** 修正曲目信息用的状态（M7 I，仅管理员）：这首曲目自己的人工修改版本号与曲目标题、曲目艺人两个字段。 */
export function fetchTrackCorrections(trackId: string, signal?: AbortSignal): Promise<ApiResponse<TrackCorrectionStateDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/tracks/${trackId}/corrections`, signal }, decodeTrackCorrectionState);
}

/** 修正曲目标题或曲目艺人：带读取时的版本号，曲目在此期间被修改过时返回 409 revision_conflict。 */
export function correctTrack(
  trackId: string,
  expectedRevision: number,
  changes: Partial<Record<TrackCorrectableField, TrackCorrectionChange>>,
  idempotencyKey: string,
): Promise<ApiResponse<TrackCorrectionResultDTO>> {
  return apiRequest(
    { method: "PATCH", path: `/api/v1/tracks/${trackId}/corrections`, body: { expected_revision: expectedRevision, changes }, idempotencyKey },
    decodeTrackCorrectionResult,
  );
}

/** 采纳或拒绝一条网页查证的身份建议（自动整理的例外）；只关心成功与否，响应的其余字段不读。 */
export function decideIdentitySuggestion(exceptionId: string, decision: "accept" | "decline", idempotencyKey: string): Promise<ApiResponse<{ operation_ids?: string[] | undefined }>> {
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/exceptions/${exceptionId}/${decision}`, idempotencyKey }, decodeIdentityDecision);
}

/** 对拿不准或搁置的署名、合并核对下结论：same 只建立关联或合并，different 记为不同，keep 保持现状；都能从操作记录撤销。 */
export function decideVerification(pendingItemId: string, verdict: "same" | "different" | "keep", reason: string, idempotencyKey: string) {
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/verifications/${pendingItemId}/decision`, body: { verdict, reason }, idempotencyKey }, decodeVerificationDecision);
}

/** 识别不了的专辑重新查询一次（只走程序）：受理即 202，结果由后台写回。 */
export function recheckReleaseMatch(releaseId: string): Promise<ApiResponse<null>> {
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/releases/${encodeURIComponent(releaseId)}/recheck` }, () => null);
}

/** 修正搁置的专辑重新修正：把它所在的搁置目录放回模型修正的队列，返回放回的目录数。 */
export function retryReleaseCorrection(releaseId: string, idempotencyKey: string): Promise<ApiResponse<{ count: number }>> {
  return apiRequest({ method: "POST", path: `/api/v1/admin/curation/releases/${encodeURIComponent(releaseId)}/correction`, idempotencyKey }, decodeCorrectionRetry);
}
