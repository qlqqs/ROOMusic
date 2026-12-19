import { type CorrectableField, correctionFieldLabels, displayValue, sourceName, trackFieldLabels } from "../governance";
import { formatCount } from "../../shared/lib/number";
import { formatDateTime } from "../../shared/lib/time";
import type {
  ConflictCategory,
  CorrectionEntryDTO,
  CorrectionField,
  CorrectionSourceDTO,
  CurationQueueDTO,
  CurationSourceDTO,
  MatchResultStatus,
  ModelPauseKind,
  ModelState,
  ModelUnavailableReason,
  ProgramState,
  SourceCapability,
  SourceInactiveReason,
  SuppressionDTO,
} from "./api/decoders";
import { messagesFor } from "../../shared/i18n";
import { curationMessages } from "./messages";

/** 后台状态的一句话。 */
export const programStateText: Record<ProgramState, string> = {
  get running() { return messagesFor(curationMessages).programRunning; },
  get waiting_for_scan() { return messagesFor(curationMessages).programWaitingForScan; },
  get idle() { return messagesFor(curationMessages).programIdle; },
  get paused() { return messagesFor(curationMessages).programPaused; },
  get disabled() { return messagesFor(curationMessages).programDisabled; },
  get unavailable() { return messagesFor(curationMessages).programUnavailable; },
};

/** 程序队列的名字（行名用短名，读屏名与提示用“…队列”）。 */
export const queueNames: Record<CurationQueueDTO["id"], string> = {
  get release() { return messagesFor(curationMessages).queueRelease; },
  get artwork() { return messagesFor(curationMessages).queueArtwork; },
  get lyrics() { return messagesFor(curationMessages).queueLyrics; },
  get artist_media() { return messagesFor(curationMessages).queueArtistMedia; },
  get fingerprint() { return messagesFor(curationMessages).queueFingerprint; },
  get plugin_release() { return messagesFor(curationMessages).queuePluginRelease; },
  get album_description() { return messagesFor(curationMessages).queueAlbumDescription; },
};

const queuePauseText: Record<NonNullable<CurationQueueDTO["pause_reason"]>, string> = {
  get disabled() { return messagesFor(curationMessages).pauseDisabled; },
  get paused() { return messagesFor(curationMessages).pausePaused; },
  get waiting_for_scan() { return messagesFor(curationMessages).pauseWaitingForScan; },
  get waiting_for_stability() { return messagesFor(curationMessages).pauseWaitingForStability; },
  get waiting_for_fingerprint() { return messagesFor(curationMessages).pauseWaitingForFingerprint; },
  get source_disabled() { return messagesFor(curationMessages).pauseSourceDisabled; },
  get rate_limited() { return messagesFor(curationMessages).pauseRateLimited; },
  get source_unavailable() { return messagesFor(curationMessages).pauseSourceUnavailable; },
  get invalid_response() { return messagesFor(curationMessages).pauseInvalidResponse; },
  get invalid_query() { return messagesFor(curationMessages).pauseInvalidQuery; },
  get fingerprint_failed() { return messagesFor(curationMessages).pauseFingerprintFailed; },
};

/** 专辑专属错误：等的是这一张的重试，不是整个来源恢复。 */
const albumRetryReasons = new Set<NonNullable<CurationQueueDTO["pause_reason"]>>(["invalid_response", "invalid_query", "fingerprint_failed"]);

/** 预计时间：不到一分钟写“不到 1 分钟”，一小时内按分钟，再长按小时（保留一位小数）。 */
export function etaText(seconds: number): string {
  const m = messagesFor(curationMessages);
  if (seconds < 60) return m.etaUnderMinute;
  if (seconds < 3600) return m.etaMinutes(Math.round(seconds / 60));
  const hours = seconds / 3600;
  return m.etaHours(hours < 10 ? hours.toFixed(1).replace(/\.0$/, "") : formatCount(Math.round(hours)));
}

/**
 * 一条队列的一句话：暂停时写原因（来源限流或连不上时带来源与恢复时刻）；排空写“已完成”；
 * 否则写剩余、实测速度（每分钟多少项）与预计时间，没有速度样本时只写剩余。
 */
export function queueText(queue: CurationQueueDTO, formatTime: (iso: string) => string): string {
  const m = messagesFor(curationMessages);
  if (queue.inactive_reason !== undefined) {
    if (queue.inactive_reason === "key_missing") {
      const name = queue.missing_key === "application" ? m.appKey : queue.missing_key === "user" ? m.userKey : m.key;
      return m.offMissing(name);
    }
    if (queue.inactive_reason === "source_disabled") return m.offSourceSwitch;
    return m.offReason(sourceInactiveText(queue.inactive_reason) ?? m.curationOff);
  }
  if (queue.pause_reason !== null) {
    const reason = queuePauseText[queue.pause_reason];
    const albumRetry = albumRetryReasons.has(queue.pause_reason);
    // 本机算声纹失败时来源是内部的 local_fingerprint，不写出来。
    const source = queue.source === null || queue.pause_reason === "fingerprint_failed" ? "" : `${sourceName(queue.source)} `;
    const until = queue.retry_at === null ? "" : albumRetry ? m.retryAlbumAt(formatTime(queue.retry_at)) : m.resumeAt(formatTime(queue.retry_at));
    const left = queue.remaining > 0 ? m.remainingSuffix(queue.remaining) : "";
    return `${source}${reason}${until}${left}`;
  }
  if (queue.remaining === 0) return m.done;
  const parts = [m.remaining(queue.remaining)];
  if (queue.completed_items_per_second !== null) {
    const perMinute = queue.completed_items_per_second * 60;
    parts.push(m.perMinute(perMinute >= 10 ? formatCount(Math.round(perMinute)) : perMinute.toFixed(1).replace(/\.0$/, "")));
  }
  if (queue.eta_seconds !== null) parts.push(etaText(queue.eta_seconds));
  return parts.join(" · ");
}

const capabilityText: Record<SourceCapability, string> = {
  get release_lookup() { return messagesFor(curationMessages).capabilityReleaseLookup; },
  get recording_lookup() { return messagesFor(curationMessages).capabilityRecordingLookup; },
  get artist_lookup() { return messagesFor(curationMessages).capabilityArtistLookup; },
  get cover_art() { return messagesFor(curationMessages).capabilityCoverArt; },
  get lyrics() { return messagesFor(curationMessages).capabilityLyrics; },
  get fingerprint_lookup() { return messagesFor(curationMessages).capabilityFingerprintLookup; },
  get artist_image() { return messagesFor(curationMessages).capabilityArtistImage; },
  get artist_bio() { return messagesFor(curationMessages).capabilityArtistBio; },
  get album_description() { return messagesFor(curationMessages).capabilityAlbumDescription; },
  get track_search() { return messagesFor(curationMessages).capabilityTrackSearch; },
  get album_search() { return messagesFor(curationMessages).capabilityAlbumSearch; },
  get album_tracks() { return messagesFor(curationMessages).capabilityAlbumTracks; },
  get file_id_lookup() { return messagesFor(curationMessages).capabilityFileIdLookup; },
};

/** 一个源能提供什么，如“发行、录音、艺人”。 */
export function capabilitiesText({ capabilities }: Pick<CurationSourceDTO, "capabilities">): string {
  const m = messagesFor(curationMessages);
  return capabilities.length === 0 ? m.noCapabilities : capabilities.map((capability) => capabilityText[capability]).join(m.listJoin);
}

/**
 * 各行自己的不生效原因（总开关关着、启用者不可用写在分组层面，这里返回 null）。
 * 指纹工具、内置应用密钥与密钥几条只对 AcoustID 出现。
 */
export function sourceInactiveText(reason: SourceInactiveReason | null): string | null {
  const m = messagesFor(curationMessages);
  switch (reason) {
    case "source_disabled":
      return m.inactiveDisabled;
    case "fingerprint_unavailable":
      return m.inactiveNoFpcalc;
    case "bundled_key_rejected":
      return m.inactiveBundledRejected;
    case "key_missing":
      return m.inactiveKeyMissing;
    case "key_invalid":
      return m.inactiveKeyInvalid;
    case "search_unconfigured":
      return m.inactiveSearchUnconfigured;
    default:
      return null;
  }
}

/** 只读查询不会产生归到该来源名下的修改记录。 */
export function writesOwnChanges({ capabilities }: Pick<CurationSourceDTO, "capabilities">): boolean {
  return capabilities.some((capability) => capability !== "fingerprint_lookup" && capability !== "artist_lookup");
}

/** 插件源（标识 plugin:<id>，M8）。 */
export function isPluginSource(source: Pick<CurationSourceDTO, "id">): boolean {
  return source.id.startsWith("plugin:");
}

/** 一个源会收到什么：内置源按下表；插件源写出它会访问的地址（来自它的清单），查询内容由插件决定。 */
export function sentToSourceText(source: Pick<CurationSourceDTO, "id" | "upstreams">): string {
  const m = messagesFor(curationMessages);
  if (isPluginSource(source)) return m.pluginSends((source.upstreams ?? []).join(m.listJoin) || null);
  return sentToSource[source.id] ?? m.queryInfo;
}

/** 打开总开关前列出：每个开着的源会收到什么（ADR 0006 第 8 节）。 */
export const sentToSource: Record<string, string> = {
  get web_search() { return messagesFor(curationMessages).sentWebSearch; },
  get musicbrainz() { return messagesFor(curationMessages).sentMusicbrainz; },
  get coverartarchive() { return messagesFor(curationMessages).sentCoverartarchive; },
  get lrclib() { return messagesFor(curationMessages).sentLrclib; },
  get acoustid() { return messagesFor(curationMessages).sentAcoustid; },
  get wikidata() { return messagesFor(curationMessages).sentWikidata; },
  get commons() { return messagesFor(curationMessages).sentCommons; },
  get wikipedia() { return messagesFor(curationMessages).sentWikipedia; },
  get fanarttv() { return messagesFor(curationMessages).sentFanarttv; },
  get theaudiodb() { return messagesFor(curationMessages).sentTheaudiodb; },
};

/** 范围撤销里跳过的原因；未知的码给兜底文案，临时性失败提示可以再试。 */
export function skippedReason(code: string): string {
  const m = messagesFor(curationMessages);
  switch (code) {
    case "revert_conflict":
      return m.skipRevertConflict;
    case "already_reverted":
      return m.skipAlreadyReverted;
    case "not_revertible":
      return m.skipNotRevertible;
    case "not_found":
      return m.skipNotFound;
    case "database_unavailable":
    case "operation_failed":
      return m.skipRetry;
    default:
      return m.skipNotRevertible;
  }
}

/** 范围撤销的跳过项按原因归类计数，如“之后又被改动 2 条”。 */
export function skippedSummary(skipped: readonly { code: string }[]): string[] {
  const m = messagesFor(curationMessages);
  const counts = new Map<string, number>();
  for (const item of skipped) {
    const reason = skippedReason(item.code);
    counts.set(reason, (counts.get(reason) ?? 0) + 1);
  }
  return [...counts].map(([reason, count]) => m.skippedItem(reason, count));
}

const targetText: Record<SuppressionDTO["target_type"], string> = { get release() { return messagesFor(curationMessages).targetRelease; }, get track() { return messagesFor(curationMessages).targetTrack; }, get release_group() { return messagesFor(curationMessages).targetReleaseGroup; }, get artist() { return messagesFor(curationMessages).targetArtist; } };

/** 标记的对象类型。 */
export function suppressionTargetText(item: SuppressionDTO): string {
  return targetText[item.target_type];
}

const subjectText: Record<string, string> = {
  get artwork() { return messagesFor(curationMessages).subjectArtwork; },
  get lyrics() { return messagesFor(curationMessages).subjectLyrics; },
  get external_link() { return messagesFor(curationMessages).subjectExternalLink; },
  get group_join() { return messagesFor(curationMessages).subjectGroupJoin; },
  // 自动合并的两位艺人（M7 G）：撤销之后不再自动合并。
  get artist_merge() { return messagesFor(curationMessages).subjectArtistMerge; },
  // 自动合并的两个发行（M7 H）：撤销或不采纳之后不再自动提出合并它们。
  get release_merge() { return messagesFor(curationMessages).subjectReleaseMerge; },
};

/** 标记的类别：字段名，或封面、歌词、外部对应、归组；曲目上的标题与艺人（M7 I）写“曲目标题”“曲目艺人”。 */
export function suppressionSubjectText(item: SuppressionDTO): string {
  if (item.target_type === "track" && trackFieldLabels[item.subject] !== undefined) return trackFieldLabels[item.subject] ?? item.subject;
  if (item.subject in correctionFieldLabels) return correctionFieldLabels[item.subject as CorrectableField];
  return subjectText[item.subject] ?? item.subject;
}

/** 列表里隐藏成对标记里按外部编号的那一半（封面、歌词各写两条，清除时一起清除）。 */
export function isPairedIdentityMarker(item: SuppressionDTO): boolean {
  return item.subject === "artwork_source" || item.subject === "lyrics_source";
}

/** 标记的值（不可信文本）：字段的意图写值或“留空”，归组写“归入另一张专辑”，其余写来源与外部编号。 */
export function suppressionValueText(item: SuppressionDTO): string {
  const m = messagesFor(curationMessages);
  const value = item.value;
  if (item.subject === "group_join") return m.joinedOtherAlbum;
  if (item.subject === "artist_merge") return typeof value["name"] === "string" ? m.mergedWithArtist(value["name"]) : m.mergedWithAnotherArtist;
  if (item.subject === "release_merge") return typeof value["title"] === "string" ? m.mergedWithRelease(value["title"]) : m.mergedWithAnotherRelease;
  if (item.subject in correctionFieldLabels) {
    if (value["mode"] === "null") return m.leftBlank;
    const raw = value["value"];
    if (typeof raw === "string" || typeof raw === "number") return displayValue(raw);
    if (Array.isArray(raw) && raw.every((part) => typeof part === "string")) return displayValue(raw as string[], item.subject);
    return "—";
  }
  const source = typeof value["source"] === "string" ? sourceName(value["source"]) : null;
  const external = typeof value["external_id"] === "string" ? value["external_id"] : null;
  return [source, external].filter((part) => part !== null).join(" · ") || "—";
}

// ---- 模型判断（M7 D）----

/** 模型层状态的一句话。 */
export const modelStateText: Record<ModelState, string> = {
  get idle() { return messagesFor(curationMessages).modelIdle; },
  get running() { return messagesFor(curationMessages).modelRunning; },
  get waiting_review() { return messagesFor(curationMessages).modelWaitingReview; },
  get paused() { return messagesFor(curationMessages).modelPaused; },
  get disabled() { return messagesFor(curationMessages).modelDisabled; },
  get waiting_for_scan() { return messagesFor(curationMessages).modelWaitingForScan; },
  get limit_reached() { return messagesFor(curationMessages).modelLimitReached; },
  get unavailable() { return messagesFor(curationMessages).modelUnavailable; },
};

/** 模型层不可用的原因；mine 表示当前管理员就是启用者（原因说的是他自己的设置）。 */
export function modelUnavailableText(reason: ModelUnavailableReason, mine: boolean): string {
  const m = messagesFor(curationMessages);
  switch (reason) {
    case "not_configured":
      return mine ? m.notConfiguredMine : m.notConfigured;
    case "key_needs_reentry":
      return mine ? m.keyReentryMine : m.keyReentry;
    case "tool_unsupported":
      return mine ? m.toolUnsupportedMine : m.toolUnsupported;
    case "tool_unsupported_override":
      return mine ? m.toolOverrideMine : m.toolOverride;
    case "enabler_unavailable":
      return m.enablerUnavailable;
    case "source_disabled":
      return m.mbDisabledForModel;
    case "provider_error":
      return m.providerError;
    case "configuration":
      return m.providerRejected;
    case "provider_quota":
      return m.providerQuota;
    case "empty_replies":
      return m.emptyReplies;
  }
}

/**
 * 模型暂停的具体原因与恢复方式（ADR 0009 第 6.5 节）。detail 是已脱敏的上游说明或本地说明，retryAt 是自动再试或恢复的时刻。
 * 本地每日上限由状态本身（limit_reached）说明，调用方不再重复。
 */
export function modelPauseText(kind: ModelPauseKind, detail: string | null, retryAt: string | null): string {
  const m = messagesFor(curationMessages);
  const because = detail === null || detail === "" ? "" : m.because(detail);
  const at = retryAt === null ? null : formatDateTime(retryAt);
  switch (kind) {
    case "configuration":
      return m.pauseConfiguration(because);
    case "provider_quota":
      return m.pauseQuota(because, at);
    case "temporary":
      return m.pauseTemporary(because, at);
    case "empty_replies":
      return m.pauseEmpty(detail);
    case "daily_limit":
      return m.pauseDaily(at);
  }
}

/** 需要启用者去 Agent 设置里处理的原因。 */
export function needsAgentSettings(reason: ModelUnavailableReason | null): boolean {
  return (
    reason === "not_configured" ||
    reason === "key_needs_reentry" ||
    reason === "tool_unsupported" ||
    reason === "tool_unsupported_override" ||
    reason === "configuration" ||
    reason === "empty_replies"
  );
}

/** 一个来源的识别结论（ADR 0009 第 4.6 节）。 */
export const matchStatusText: Record<MatchResultStatus, string> = { get matched() { return messagesFor(curationMessages).matchMatched; }, get unmatched() { return messagesFor(curationMessages).matchUnmatched; }, get conflict() { return messagesFor(curationMessages).matchConflict; } };

/** 按什么认到的（外部识别里的小标签）。 */
export const matchMethodText: Record<string, string> = {
  get acoustid() { return messagesFor(curationMessages).methodAcoustid; },
  get tag_id() { return messagesFor(curationMessages).methodTagId; },
  isrc: "ISRC",
  get artist_credit() { return messagesFor(curationMessages).methodArtistCredit; },
  get split_credit() { return messagesFor(curationMessages).methodSplitCredit; },
  get album_structure() { return messagesFor(curationMessages).methodAlbumStructure; },
  get search() { return messagesFor(curationMessages).methodSearch; },
  get barcode() { return messagesFor(curationMessages).methodBarcode; },
  get catalog_number() { return messagesFor(curationMessages).methodCatalogNumber; },
  get disc_id() { return messagesFor(curationMessages).methodDiscId; },
  get model() { return messagesFor(curationMessages).methodModel; },
  get independent_review() { return messagesFor(curationMessages).methodIndependentReview; },
  get file_id() { return messagesFor(curationMessages).methodFileId; },
};

/** 未匹配专辑的声纹一步：没走到、用不了、用过（后端结论的原始值）。 */
export const fingerprintStepText: Record<string, string> = { get not_reached() { return messagesFor(curationMessages).fpStepNotReached; }, get unavailable() { return messagesFor(curationMessages).fpStepUnavailable; }, get used() { return messagesFor(curationMessages).fpStepUsed; } };

// 冲突码与放行时接受的软差异码共用一张表（软差异见 design.md 1.2）。
const matchConflictTexts: Record<string, string> = {
  get track_count() { return messagesFor(curationMessages).conflictTrackCount; },
  get media_count_mismatch() { return messagesFor(curationMessages).conflictMediaCountMismatch; },
  get video_media_absent() { return messagesFor(curationMessages).conflictVideoMediaAbsent; },
  get position_conflict() { return messagesFor(curationMessages).conflictPositionConflict; },
  get inferred_positions() { return messagesFor(curationMessages).conflictInferredPositions; },
  get flattened_discs() { return messagesFor(curationMessages).conflictFlattenedDiscs; },
  get duration_mismatch() { return messagesFor(curationMessages).conflictDurationMismatch; },
  get duration_soft() { return messagesFor(curationMessages).conflictDurationSoft; },
  get duration_outlier() { return messagesFor(curationMessages).conflictDurationOutlier; },
  get duration_missing() { return messagesFor(curationMessages).conflictDurationMissing; },
  get title_mismatch() { return messagesFor(curationMessages).conflictTitleMismatch; },
  get artist_mismatch() { return messagesFor(curationMessages).conflictArtistMismatch; },
  get title_artist_mismatch() { return messagesFor(curationMessages).conflictTitleArtistMismatch; },
  get tag_text_mismatch() { return messagesFor(curationMessages).conflictTagTextMismatch; },
  get barcode_mismatch() { return messagesFor(curationMessages).conflictBarcodeMismatch; },
  get catalog_mismatch() { return messagesFor(curationMessages).conflictCatalogMismatch; },
  get media_format_mismatch() { return messagesFor(curationMessages).conflictMediaFormatMismatch; },
  get isrc_mismatch() { return messagesFor(curationMessages).conflictIsrcMismatch; },
  get isrc_spread() { return messagesFor(curationMessages).conflictIsrcSpread; },
  get acoustid_mismatch() { return messagesFor(curationMessages).conflictAcoustidMismatch; },
  get release_tag_mismatch() { return messagesFor(curationMessages).conflictReleaseTagMismatch; },
  get mixed_release_tags() { return messagesFor(curationMessages).conflictMixedReleaseTags; },
  get group_tag_mismatch() { return messagesFor(curationMessages).conflictGroupTagMismatch; },
  get artist_tag_mismatch() { return messagesFor(curationMessages).conflictArtistTagMismatch; },
  get disc_tag_mismatch() { return messagesFor(curationMessages).conflictDiscTagMismatch; },
  get recording_tag_mismatch() { return messagesFor(curationMessages).conflictRecordingTagMismatch; },
  get track_tag_mismatch() { return messagesFor(curationMessages).conflictTrackTagMismatch; },
  get pseudo_release() { return messagesFor(curationMessages).conflictPseudoRelease; },
  get existing_link() { return messagesFor(curationMessages).conflictExistingLink; },
  get suppressed() { return messagesFor(curationMessages).conflictSuppressed; },
  get different_release_groups() { return messagesFor(curationMessages).conflictDifferentReleaseGroups; },
  get too_many() { return messagesFor(curationMessages).conflictTooMany; },
  get list_truncated() { return messagesFor(curationMessages).conflictListTruncated; },
  get ambiguous() { return messagesFor(curationMessages).conflictAmbiguous; },
  get request_limit() { return messagesFor(curationMessages).conflictRequestLimit; },
};

/** 冲突在哪：已知的代码写成短语，其余写“其他差异”。 */
export function matchConflictText(code: string): string {
  const m = messagesFor(curationMessages);
  return matchConflictTexts[code] ?? m.otherDifference;
}

/** 冲突类别（外部匹配页的筛选）：短名放在悬停提示与读屏名里，图标由组件给。 */
export const conflictCategoryLabels: Readonly<Record<ConflictCategory, string>> = {
  get structure() { return messagesFor(curationMessages).categoryStructure; },
  get duration() { return messagesFor(curationMessages).categoryDuration; },
  get text() { return messagesFor(curationMessages).categoryText; },
  get identifier() { return messagesFor(curationMessages).categoryIdentifier; },
  get grouping() { return messagesFor(curationMessages).categoryGrouping; },
  get other() { return messagesFor(curationMessages).categoryOther; },
};

const conflictReasonTexts: Record<string, string> = {
  get ambiguous_editions() { return messagesFor(curationMessages).reasonAmbiguousEditions; },
  get different_release_groups() { return messagesFor(curationMessages).reasonDifferentReleaseGroups; },
};

/** 有冲突的原因：已知的写成一句，其余按冲突代码写“冲突在哪”。 */
export function conflictReasonText(reason: string, conflicts: readonly string[]): string {
  const m = messagesFor(curationMessages);
  const known = conflictReasonTexts[reason];
  if (known !== undefined) return known;
  if (conflicts.length > 0) return m.conflictList([...new Set(conflicts.map(matchConflictText))]);
  return m.differsFromLocal;
}

export function shelvedReasonText(code: string, detail: string): string {
  const m = messagesFor(curationMessages);
  switch (code) {
    case "unhandled": return m.shelvedUnhandled;
    case "no_result": return m.shelvedNoResult;
    case "content_too_long": return m.shelvedTooLong;
    case "item_limit": return m.shelvedItemLimit;
    case "request_rejected": return detail || m.shelvedRejected;
    default: return detail || m.shelvedDefault;
  }
}

// ---- 模型修正（ADR 0010 第 3 节）----

const modelCorrectionFieldLabels: Record<CorrectionField, string> = {
  get album() { return messagesFor(curationMessages).fieldAlbum; },
  get album_artist() { return messagesFor(curationMessages).fieldAlbumArtist; },
  get year() { return messagesFor(curationMessages).fieldYear; },
  get release_date() { return messagesFor(curationMessages).fieldReleaseDate; },
  get label() { return messagesFor(curationMessages).fieldLabel; },
  get genre() { return messagesFor(curationMessages).fieldGenre; },
  get edition() { return messagesFor(curationMessages).fieldEdition; },
  get catalog_number() { return messagesFor(curationMessages).fieldCatalogNumber; },
  get barcode() { return messagesFor(curationMessages).fieldBarcode; },
  get title() { return messagesFor(curationMessages).fieldTitle; },
  get artist() { return messagesFor(curationMessages).fieldArtist; },
  isrc: "ISRC",
  get album_type() { return messagesFor(curationMessages).fieldAlbumType; },
  get region() { return messagesFor(curationMessages).fieldRegion; },
  get medium() { return messagesFor(curationMessages).fieldMedium; },
  get alias() { return messagesFor(curationMessages).fieldAlias; },
  get group() { return messagesFor(curationMessages).fieldGroup; },
  get lyricist() { return messagesFor(curationMessages).fieldLyricist; },
  get composer() { return messagesFor(curationMessages).fieldComposer; },
  get arranger() { return messagesFor(curationMessages).fieldArranger; },
  get conductor() { return messagesFor(curationMessages).fieldConductor; },
  get performer() { return messagesFor(curationMessages).fieldPerformer; },
  get producer() { return messagesFor(curationMessages).fieldProducer; },
};

/** 修正的字段名；别名按目标写成“专辑艺人的别名”“曲目艺人的别名”。 */
export function correctionFieldText(entry: Pick<CorrectionEntryDTO, "field" | "track_id">): string {
  const m = messagesFor(curationMessages);
  if (entry.field === "alias") return entry.track_id === null ? m.albumArtistAlias : m.trackArtistAlias;
  return modelCorrectionFieldLabels[entry.field];
}

/** 别名参与识别。 */
export function correctionForMatchingOnly(field: CorrectionField): boolean {
  return field === "alias";
}

/** 一处出处拆成三段（不可信文本，按文本节点显示）：文件路径或目录、取自哪里（标签、旧编码、路径段或 CUE 路径段）、引文。 */
export function correctionSourceParts(source: CorrectionSourceDTO): { path: string; where: string; quote: string } {
  const m = messagesFor(curationMessages);
  if (source.directory !== undefined) {
    return { path: source.directory, where: source.segment === undefined ? m.folderName : m.folderSegment(source.segment + 1), quote: source.quote };
  }
  let where = "";
  if (source.tag !== undefined) where = source.encoding === undefined ? m.tagWhere(source.tag) : m.tagEncoded(source.tag, source.encoding);
  if (source.tag !== undefined && source.occurrence_index !== undefined) where += m.occurrence(source.occurrence_index + 1);
  else if (source.cue_segment !== undefined) where = m.cueSegment(source.cue_segment + 1);
  else if (source.segment !== undefined) where = m.pathSegment(source.segment + 1);
  const path = source.cue !== undefined && source.cue_segment !== undefined ? source.cue : (source.path ?? "");
  return { path, where, quote: source.quote };
}

/** 一处出处的一句话（读屏名与悬停提示）：文件路径或目录，取自哪个标签、旧编码、路径段或 CUE 路径段，以及引文。 */
export function correctionSourceText(source: CorrectionSourceDTO): string {
  const m = messagesFor(curationMessages);
  if (source.directory !== undefined) {
    const segment = source.segment === undefined ? "" : m.segmentSuffix(source.segment + 1);
    return m.dirSource(source.directory, segment, source.quote);
  }
  const { path, where, quote } = correctionSourceParts(source);
  return m.fileSource(path, where, quote);
}

/** 修正层暂停的原因。rate 是最近完成范围的拒绝率（0–1）。 */
export function correctionPauseText(rate: number | null): string {
  const m = messagesFor(curationMessages);
  const share = rate === null ? "" : m.because(`${Math.round(rate * 100)}%`);
  return m.correctionPaused(share);
}

