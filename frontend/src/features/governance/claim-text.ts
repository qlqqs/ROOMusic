import type { FieldJSON } from "../catalog/api/decoders";
import type { ClaimDetailDTO, ClaimEntryDTO, ClaimItemDTO, ClaimResultDTO, ClaimSuggestionDTO, ReviewableIssue } from "./api/decoders";
import { sourceName } from "./change-summary";
import { displayValue, releaseFieldLabel, reviewIssueLabel, trackFieldLabel } from "./labels";
import { messagesFor } from "../../shared/i18n";
import { governanceMessages } from "./messages";

/** 列表行与详情里一句话说明旧版本留着什么，如“修正 3 项 · 曲目修正 2 项 · 专辑 · 默认版本 · 外部对应 1 项 · 不再提出 1 项 · 核对 1 项”；没有的类别不写。 */
export function holdsText(holds: ClaimEntryDTO["holds"]): string {
  const m = messagesFor(governanceMessages);
  const parts: string[] = [];
  if (holds.corrections.length > 0) parts.push(m.holdsCorrections(holds.corrections.length));
  if (holds.track_corrections > 0) parts.push(m.claimTrackCorrections(holds.track_corrections));
  if (holds.album) parts.push(m.claimAlbum);
  if (holds.default) parts.push(m.claimDefault);
  if (holds.links > 0) parts.push(m.claimLinks(holds.links));
  if (holds.suppressions > 0) parts.push(m.claimSuppressions(holds.suppressions));
  if (holds.reviews.length > 0) parts.push(m.holdsReviews(holds.reviews.length));
  return parts.join(" · ");
}

/** 最后所在的位置：“扫描目录 / 相对目录”；相对目录为空（版本在扫描目录的根上，或目录不安全不返回）时只写扫描目录。 */
export function locationText(location: ClaimEntryDTO["location"]): string {
  return location.directory === "" ? location.root_name : `${location.root_name} / ${location.directory}`;
}

/** 修正字段与核对类别的中文名列表，如“标题、流派”。 */
export function correctionNames(fields: readonly string[]): string {
  const m = messagesFor(governanceMessages);
  return fields.map((field) => releaseFieldLabel(field)).join(m.listJoin);
}

export function reviewNames(issues: readonly ReviewableIssue[]): string {
  const m = messagesFor(governanceMessages);
  return issues.map((issue) => reviewIssueLabel(issue)).join(m.listJoin);
}

/**
 * 推荐的理由：同样的文件写命中的文件数（“同样的文件（12 个）”），同一目录就写“同一目录”，两者都有用顿号连起来。
 * 理由码按字符串解码，后端新增理由时原样显示，不让页面失败。
 */
export function suggestionReasonText(suggestion: Pick<ClaimSuggestionDTO, "reasons" | "same_files">): string {
  const m = messagesFor(governanceMessages);
  return suggestion.reasons
    .map((reason) => {
      switch (reason) {
        case "same_files":
          return m.sameFiles(suggestion.same_files);
        case "same_directory":
          return m.sameDirectory;
        default:
          return reason;
      }
    })
    .join(m.listJoin);
}

/**
 * 认领成功的提示：迁了什么、保留了什么（新版本已有的）、有几张专辑的默认版本改回了自动选择。什么都没迁（新版本已有的都保留了）时说明
 * 新版本已经接替了旧版本。
 */
export function claimResultText(sourceTitle: string, targetTitle: string, result: ClaimResultDTO): string {
  const m = messagesFor(governanceMessages);
  const part = (summary: ClaimResultDTO["moved"]): string | null => {
    const parts = [
      summary.corrections.length === 0 ? null : m.claimCorrections(correctionNames(summary.corrections)),
      summary.track_corrections === undefined ? null : m.claimTrackCorrections(summary.track_corrections),
      summary.album ? m.claimAlbum : null,
      summary.links === undefined ? null : m.claimLinks(summary.links),
      summary.suppressions === undefined ? null : m.claimSuppressions(summary.suppressions),
      summary.reviews.length === 0 ? null : m.claimReviews(reviewNames(summary.reviews)),
    ].filter((item) => item !== null);
    return parts.length === 0 ? null : parts.join(m.itemJoin);
  };
  const moved = [part(result.moved), result.defaults.moved.length === 0 ? null : m.claimDefault].filter((item) => item !== null).join(m.itemJoin);
  const kept = part(result.skipped);
  const sentences = [
    moved === ""
      ? m.claimReplaced(targetTitle, sourceTitle)
      : m.claimMoved(sourceTitle, targetTitle, moved),
    kept === null || moved === "" ? null : m.keptOwn(kept),
    result.defaults.reset.length === 0 ? null : m.defaultsReset(result.defaults.reset.length),
    result.skipped.match_dismissals === undefined ? null : m.dismissalsNotMoved,
  ];
  return sentences.filter((item) => item !== null).join(m.sentenceJoin);
}

/** 修正意图的说明：改成某个值，或明确设为空。值按字段解码（署名、作品等结构化的值也在内），显示交给 displayValue。 */
export function intentText(intent: { mode: "set" | "null"; value?: unknown }, field?: string): string {
  const m = messagesFor(governanceMessages);
  return intent.mode === "null" ? m.intentNull : m.intentSet(displayValue((intent.value ?? null) as FieldJSON, field));
}

/** 曲目项定位旧曲目：“第 1 碟第 3 首《曲名》”；没有碟号曲序（历史核对指向的曲目已离开）时只写曲名或泛称。 */
function trackPlace(item: ClaimItemDTO): string {
  const m = messagesFor(governanceMessages);
  const place = item.disc === undefined || item.position === undefined ? "" : m.trackPlace(item.disc, item.position);
  const title = item.track_title === undefined || item.track_title === "" ? "" : m.work(item.track_title);
  return place === "" && title === "" ? m.aTrack : [place, title].filter((part) => part !== "").join(m.placeJoin);
}

/** “不再提出”标记的类别：字段名，或外部对应、归组等；修正与拆分署名的标记写成“模型修正的标题”“专辑艺人的署名拆分”。 */
const suppressionSubjects: Readonly<Record<string, string>> = {
  get artwork() { return messagesFor(governanceMessages).supArtwork; },
  get lyrics() { return messagesFor(governanceMessages).supLyrics; },
  get artwork_source() { return messagesFor(governanceMessages).supArtworkSource; },
  get lyrics_source() { return messagesFor(governanceMessages).supLyricsSource; },
  get external_link() { return messagesFor(governanceMessages).supExternalLink; },
  get group_join() { return messagesFor(governanceMessages).supGroupJoin; },
  get release_merge() { return messagesFor(governanceMessages).supReleaseMerge; },
  get split_credit() { return messagesFor(governanceMessages).supSplitCredit; },
};
function suppressionSubjectName(item: ClaimItemDTO): string {
  const m = messagesFor(governanceMessages);
  const subject = item.subject ?? "";
  const known = suppressionSubjects[subject];
  if (known !== undefined) return known;
  const label = item.object === "track" ? trackFieldLabel : releaseFieldLabel;
  if (subject.startsWith("correction_")) return m.supModelCorrection(label(subject.slice("correction_".length)));
  if (subject.startsWith("credit_parts_")) return m.supCreditParts(label(subject.slice("credit_parts_".length)));
  return subject === "" ? m.supOneItem : label(subject);
}

/** 预览里一项的去向的短标签：会迁移、保留，还是改回自动选择。用文字表达，不只靠颜色。 */
export function claimActionLabel(item: Pick<ClaimItemDTO, "action">): string {
  const m = messagesFor(governanceMessages);
  switch (item.action) {
    case "move":
      return m.actionMove;
    case "skip":
      return m.actionSkip;
    case "reset":
      return m.actionReset;
  }
}

/** 一张专辑的标题：先在旧版本详情里找（原来所在的专辑、作为默认版本的专辑），找不到就泛称。 */
function albumTitleIn(detail: Pick<ClaimDetailDTO, "album" | "default_of">, groupId: string | undefined): string {
  const m = messagesFor(governanceMessages);
  if (groupId !== undefined) {
    if (detail.album?.id === groupId) return m.work(detail.album.title);
    const named = detail.default_of.find((album) => album.id === groupId);
    if (named !== undefined) return m.work(named.title);
  }
  return m.originalAlbum;
}

/** 迁移的核对在新版本上的效果。 */
function reviewEffectText(item: ClaimItemDTO): string {
  const m = messagesFor(governanceMessages);
  if (item.effect === "valid") return m.effectValid;
  if (item.effect === "stale") return m.effectStale;
  if (item.effect === "no_issue") return m.effectNoIssue;
  return "";
}

/** 跳过的原因。 */
function skipReasonText(item: ClaimItemDTO, albumTitle: string): string {
  const m = messagesFor(governanceMessages);
  switch (item.reason) {
    case "target_has_correction":
      return m.skipHasCorrection(item.to === undefined ? "" : intentText(item.to, item.field));
    case "target_has_review":
      return m.skipHasReview;
    case "target_in_album":
      return m.skipInAlbum(albumTitle);
    case "already_in_album":
      return m.skipAlreadyInAlbum(albumTitle);
    case "target_has_link":
      return m.skipHasLink;
    case "target_has_suppression":
      return m.skipHasSuppression;
    case "no_matching_track":
      return m.skipNoTrack;
    case "not_transferable":
      if (item.kind === "match_dismissal") return m.skipDismissal;
      if (item.issue === "unidentified" || item.issue === "correction_shelved") return m.skipFileReview;
      return m.skipMissingTracks;
    default:
      return item.reason ?? "";
  }
}

/** 预览里一项的说明：标题（哪一类）与一句话（会怎样）。detail 用来给专辑项补上专辑的名字。 */
export function claimItemText(item: ClaimItemDTO, detail: Pick<ClaimDetailDTO, "album" | "default_of">): { heading: string; body: string } {
  const m = messagesFor(governanceMessages);
  const albumTitle = albumTitleIn(detail, item.group);
  switch (item.kind) {
    case "correction": {
      const name = item.field === undefined ? m.aField : releaseFieldLabel(item.field);
      const old = item.from === undefined ? "" : intentText(item.from, item.field);
      return item.action === "move"
        ? { heading: m.headCorrection(name), body: m.bodyCorrectionMove(name, old) }
        : { heading: m.headCorrection(name), body: m.bodyCorrectionSkip(skipReasonText(item, albumTitle), name, old) };
    }
    case "album":
      return item.action === "move"
        ? { heading: m.headAlbum, body: m.bodyAlbumMove(albumTitle) }
        : { heading: m.headAlbum, body: m.bodyAlbumSkip(skipReasonText(item, albumTitle), albumTitle) };
    case "default":
      return item.action === "move"
        ? { heading: m.headDefault, body: m.bodyDefaultMove(albumTitle) }
        : { heading: m.headDefault, body: m.bodyDefaultSkip(albumTitle) };
    case "review": {
      const name = item.issue === undefined ? m.anIssue : reviewIssueLabel(item.issue);
      const where = item.track === undefined ? "" : trackPlace(item);
      return item.action === "move"
        ? { heading: m.headReview(name), body: m.bodyReviewMove(where, item.track !== undefined, reviewEffectText(item)) }
        : { heading: m.headReview(name), body: skipReasonText(item, albumTitle).trim() };
    }
    case "track_correction": {
      const name = item.field === undefined ? m.aField : trackFieldLabel(item.field);
      const old = item.from === undefined ? "" : intentText(item.from, item.field);
      const heading = m.headTrackCorrection(trackPlace(item), name);
      return item.action === "move"
        ? { heading, body: m.bodyTrackCorrectionMove(name, old) }
        : { heading, body: m.bodyTrackCorrectionSkip(skipReasonText(item, albumTitle), name, old) };
    }
    case "external_link": {
      const source = item.source === undefined ? m.external : sourceName(item.source);
      const heading = item.object === "track" ? m.headTrackLink(trackPlace(item)) : m.headLink;
      return item.action === "move"
        ? { heading, body: m.bodyLinkMove(item.object === "track", source) }
        : { heading, body: skipReasonText(item, albumTitle).trim() };
    }
    case "suppression": {
      const heading = m.headSuppression(item.object === "track" ? trackPlace(item) : null, suppressionSubjectName(item));
      return item.action === "move"
        ? { heading, body: m.bodySuppressionMove(item.object === "track") }
        : { heading, body: skipReasonText(item, albumTitle).trim() };
    }
    case "match_dismissal":
      return { heading: m.headDismissal(item.source === undefined ? m.external : sourceName(item.source)), body: skipReasonText(item, albumTitle).trim() };
  }
}
