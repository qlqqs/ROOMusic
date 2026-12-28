import type { FieldJSON } from "../catalog/api/decoders";
import { displayValue, localGroupingText, sourceName } from "../governance";
import { formatDateTime, formatUpcomingTime } from "../../shared/lib/time";
import type {
  CorrectionEntryDTO,
  CorrectionField,
  CorrectionSourceDTO,
  CurationQueueDTO,
  CurationSourceDTO,
  IdentificationSourceDTO,
  MatchResultStatus,
  ModelPauseKind,
  ModelUnavailableReason,
  ProgramState,
  SourceCapability,
  SourceInactiveReason,
  SuppressionDTO,
  UnresolvedDTO,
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

function unresolvedReasonText({ reason, source, source_name }: UnresolvedDTO, rowSource: string): string | null {
  const m = messagesFor(curationMessages);
  const name = source === rowSource ? null : source_name;
  switch (reason) {
    case "source_unavailable":
      return m.reasonUnavailable(name);
    case "request_failed":
      return m.reasonRequestFailed(name);
    case "rate_limited":
      return m.reasonRateLimited(name);
    case "invalid_response":
      return m.reasonInvalidResponse(name);
    case "invalid_query":
      return m.reasonInvalidQuery(name);
    case "fingerprint_failed":
      return m.reasonFingerprint;
    case "internal_error":
      return m.reasonInternal;
    default:
      return null;
  }
}

/**
 * 一个来源为什么还没有结论，如“无法连接 · 明天 10:20 重试”；出错的是别的来源（识别 MusicBrainz 时的 AcoustID）时写出它的名字。没有原因和时间（线索不足）时是空串。
 * 来源断开得久时，等它恢复的专辑不逐张重试，记下的时间会过去，这时只写原因。
 */
export function unresolvedText({ id, unresolved }: IdentificationSourceDTO, now: number = Date.now()): string {
  if (unresolved === null) return "";
  const { retry_at: retryAt } = unresolved;
  const retry = retryAt === null || Date.parse(retryAt) <= now ? null : messagesFor(curationMessages).retryAt(formatUpcomingTime(retryAt, now));
  return [unresolvedReasonText(unresolved, id), retry].filter((part) => part !== null).join(" · ");
}

/**
 * 各行自己的不生效原因（总开关关着、启用者不可用写在分组层面，这里返回 null）。
 * 指纹工具、内置应用密钥与密钥几条只对 AcoustID 出现，文件被修改与清单无效只对插件出现。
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
    case "hash_changed":
      return m.hashChanged;
    case "invalid_manifest":
      return m.manifestInvalid;
    case "other":
      return m.inactiveOther;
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

const targetText: Record<SuppressionDTO["target_type"], string> = {
  get release() { return messagesFor(curationMessages).targetRelease; },
  get release_group_match() { return messagesFor(curationMessages).targetRelease; },
  get track() { return messagesFor(curationMessages).targetTrack; },
  get release_group() { return messagesFor(curationMessages).targetReleaseGroup; },
  get artist() { return messagesFor(curationMessages).targetArtist; },
  get library_root() { return messagesFor(curationMessages).targetLibraryRoot; },
  get other() { return messagesFor(curationMessages).targetOther; },
};

/** 标记的对象类型。 */
export function suppressionTargetText(item: Pick<SuppressionDTO, "target_type">): string {
  return targetText[item.target_type];
}

/** 列表里隐藏成对标记里按外部编号的那一半（封面、歌词各写两条，清除时一起清除）。 */
export function isPairedIdentityMarker(item: Pick<SuppressionDTO, "subject">): boolean {
  return item.subject === "artwork_source" || item.subject === "lyrics_source";
}

const UNKNOWN_VALUE = "—";

const recordOf = (value: FieldJSON | undefined): Readonly<Record<string, FieldJSON>> => (typeof value === "object" && value !== null && !Array.isArray(value) ? value : {});
const listOf = (value: FieldJSON | undefined): readonly FieldJSON[] => (Array.isArray(value) ? value : []);
const textOf = (value: FieldJSON | undefined): string | null => (typeof value === "string" ? value : null);

/** 几个文件共同所在的目录；没有共同的目录时是空串。 */
function commonDirectory(paths: readonly string[]): string {
  const [first = [], ...others] = paths.map((path) => path.split("/").slice(0, -1));
  const end = first.findIndex((part, index) => others.some((parts) => parts[index] !== part));
  return (end === -1 ? first : first.slice(0, end)).join("/");
}

/**
 * 标记的值（不可信文本），形状由类别决定：字段写值或“留空”，合并写另一方的名字，署名拆分写拆成的名字，模型归组写目录与文件数，
 * 其余写来源与外部编号；认不出的写“—”。
 */
export function suppressionValueText({ subject, value }: Pick<SuppressionDTO, "subject" | "value">): string {
  const m = messagesFor(curationMessages);
  const fields = recordOf(value);
  if (subject === "group_join") return m.joinedOtherAlbum;
  if (subject === "artist_merge") {
    const name = textOf(fields["name"]);
    return name === null ? m.mergedWithAnotherArtist : m.mergedWithArtist(name);
  }
  if (subject === "release_merge") {
    const title = textOf(fields["title"]);
    return title === null ? m.mergedWithAnotherRelease : m.mergedWithRelease(title);
  }
  if (subject === "local_model_grouping") {
    const rows = listOf(value).map(recordOf);
    const directory = commonDirectory(rows.map((row) => textOf(row["path"]) ?? ""));
    return [directory, localGroupingText(rows)].filter((part) => part !== "").join(" · ");
  }
  if (subject === "split_credit") {
    const names = listOf(fields["credits"]).map((credit) => textOf(recordOf(credit)["Name"])).filter((name) => name !== null);
    return m.creditSplitInto(textOf(fields["local_text"]) ?? UNKNOWN_VALUE, names.join(m.listJoin));
  }
  // 撤销署名拆分留下 [各个名字, 名字之间的连接文字]。
  if (subject.startsWith("credit_parts_")) return listOf(listOf(value)[0]).map(textOf).filter((name) => name !== null).join(m.listJoin) || UNKNOWN_VALUE;
  if (typeof value === "string") return displayValue(value);
  if (fields["mode"] === "null") return m.leftBlank;
  if (fields["mode"] === "set") return displayValue(fields["value"] ?? null, subject);
  const source = textOf(fields["source"]);
  return [source === null ? null : sourceName(source), textOf(fields["external_id"])].filter((part) => part !== null).join(" · ") || UNKNOWN_VALUE;
}

// ---- 模型判断（M7 D）----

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
    case "provider_error":
      return m.providerError;
    case "configuration":
      return m.providerRejected;
    case "provider_quota":
      return m.providerQuota;
    case "empty_replies":
      return m.emptyReplies;
    case "other":
      return m.modelUnavailableFailure;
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

