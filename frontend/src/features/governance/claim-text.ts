import type { FieldJSON } from "../catalog/api/decoders";
import type { ClaimDetailDTO, ClaimEntryDTO, ClaimItemDTO, ClaimResultDTO, ClaimSuggestionDTO, ReviewableIssue } from "./api/decoders";
import { sourceName } from "./change-summary";
import { displayValue, releaseFieldLabel, reviewIssueLabel, trackFieldLabel } from "./labels";

/** 列表行与详情里一句话说明旧版本留着什么，如“修正 3 项 · 曲目修正 2 项 · 专辑 · 默认版本 · 外部对应 1 项 · 不再提出 1 项 · 核对 1 项”；没有的类别不写。 */
export function holdsText(holds: ClaimEntryDTO["holds"]): string {
  const parts: string[] = [];
  if (holds.corrections.length > 0) parts.push(`修正 ${holds.corrections.length} 项`);
  if (holds.track_corrections > 0) parts.push(`曲目修正 ${holds.track_corrections} 项`);
  if (holds.album) parts.push("专辑");
  if (holds.default) parts.push("默认版本");
  if (holds.links > 0) parts.push(`外部对应 ${holds.links} 项`);
  if (holds.suppressions > 0) parts.push(`不再提出 ${holds.suppressions} 项`);
  if (holds.reviews.length > 0) parts.push(`核对 ${holds.reviews.length} 项`);
  return parts.join(" · ");
}

/** 最后所在的位置：“扫描目录 / 相对目录”；相对目录为空（版本在扫描目录的根上，或目录不安全不返回）时只写扫描目录。 */
export function locationText(location: ClaimEntryDTO["location"]): string {
  return location.directory === "" ? location.root_name : `${location.root_name} / ${location.directory}`;
}

/** 修正字段与核对类别的中文名列表，如“标题、流派”。 */
export function correctionNames(fields: readonly string[]): string {
  return fields.map((field) => releaseFieldLabel(field)).join("、");
}

export function reviewNames(issues: readonly ReviewableIssue[]): string {
  return issues.map((issue) => reviewIssueLabel(issue)).join("、");
}

/**
 * 推荐的理由：同样的文件写命中的文件数（“同样的文件（12 个）”），同一目录就写“同一目录”，两者都有用顿号连起来。
 * 理由码按字符串解码，后端新增理由时原样显示，不让页面失败。
 */
export function suggestionReasonText(suggestion: Pick<ClaimSuggestionDTO, "reasons" | "same_files">): string {
  return suggestion.reasons
    .map((reason) => {
      switch (reason) {
        case "same_files":
          return `同样的文件（${suggestion.same_files} 个）`;
        case "same_directory":
          return "同一目录";
        default:
          return reason;
      }
    })
    .join("、");
}

/**
 * 认领成功的提示：迁了什么、保留了什么（新版本已有的）、有几张专辑的默认版本改回了自动选择。什么都没迁（新版本已有的都保留了）时说明
 * 新版本已经接替了旧版本。
 */
export function claimResultText(sourceTitle: string, targetTitle: string, result: ClaimResultDTO): string {
  const part = (summary: ClaimResultDTO["moved"]): string | null => {
    const parts = [
      summary.corrections.length === 0 ? null : `修正 ${correctionNames(summary.corrections)}`,
      summary.track_corrections === undefined ? null : `曲目修正 ${summary.track_corrections} 项`,
      summary.album ? "专辑" : null,
      summary.links === undefined ? null : `外部对应 ${summary.links} 项`,
      summary.suppressions === undefined ? null : `不再提出 ${summary.suppressions} 项`,
      summary.reviews.length === 0 ? null : `核对 ${reviewNames(summary.reviews)}`,
    ].filter((item) => item !== null);
    return parts.length === 0 ? null : parts.join("；");
  };
  const moved = [part(result.moved), result.defaults.moved.length === 0 ? null : "默认版本"].filter((item) => item !== null).join("；");
  const kept = part(result.skipped);
  const sentences = [
    moved === ""
      ? `《${targetTitle}》已经接替了《${sourceTitle}》：没有迁移任何修改，它已有的都保留了。`
      : `已把《${sourceTitle}》上的修改认领到《${targetTitle}》：${moved}。`,
    kept === null || moved === "" ? null : `保留了这个版本已有的：${kept}。`,
    result.defaults.reset.length === 0 ? null : `有 ${result.defaults.reset.length} 张专辑的默认版本改回了自动选择。`,
    result.skipped.match_dismissals === undefined ? null : "旧版本上的确认不对应只对它当时的文件有效，没有迁移。",
  ];
  return sentences.filter((item) => item !== null).join("");
}

/** 修正意图的说明：改成某个值，或明确设为空。值按字段解码（署名、作品等结构化的值也在内），显示交给 displayValue。 */
export function intentText(intent: { mode: "set" | "null"; value?: unknown }, field?: string): string {
  return intent.mode === "null" ? "设为空" : `改成“${displayValue((intent.value ?? null) as FieldJSON, field)}”`;
}

/** 曲目项定位旧曲目：“第 1 碟第 3 首《曲名》”；没有碟号曲序（历史核对指向的曲目已离开）时只写曲名或泛称。 */
function trackPlace(item: ClaimItemDTO): string {
  const place = item.disc === undefined || item.position === undefined ? "" : `第 ${item.disc} 碟第 ${item.position} 首`;
  const title = item.track_title === undefined || item.track_title === "" ? "" : `《${item.track_title}》`;
  return place === "" && title === "" ? "一首曲目" : `${place}${title}`;
}

/** “不再提出”标记的类别：字段名，或外部对应、归组等；修正与拆分署名的标记写成“模型修正的标题”“专辑艺人的署名拆分”。 */
const suppressionSubjects: Readonly<Record<string, string>> = {
  artwork: "封面",
  lyrics: "歌词",
  artwork_source: "封面来源",
  lyrics_source: "歌词来源",
  external_link: "外部对应",
  group_join: "归组",
  release_merge: "自动合并发行",
  split_credit: "拆分署名",
};
function suppressionSubjectName(item: ClaimItemDTO): string {
  const subject = item.subject ?? "";
  const known = suppressionSubjects[subject];
  if (known !== undefined) return known;
  const label = item.object === "track" ? trackFieldLabel : releaseFieldLabel;
  if (subject.startsWith("correction_")) return `模型修正的${label(subject.slice("correction_".length))}`;
  if (subject.startsWith("credit_parts_")) return `${label(subject.slice("credit_parts_".length))}的署名拆分`;
  return subject === "" ? "一项" : label(subject);
}

/** 预览里一项的去向的短标签：会迁移、保留，还是改回自动选择。用文字表达，不只靠颜色。 */
export function claimActionLabel(item: Pick<ClaimItemDTO, "action">): string {
  switch (item.action) {
    case "move":
      return "迁移";
    case "skip":
      return "保留";
    case "reset":
      return "改回自动选择";
  }
}

/** 一张专辑的标题：先在旧版本详情里找（原来所在的专辑、作为默认版本的专辑），找不到就泛称。 */
function albumTitleIn(detail: Pick<ClaimDetailDTO, "album" | "default_of">, groupId: string | undefined): string {
  if (groupId !== undefined) {
    if (detail.album?.id === groupId) return `《${detail.album.title}》`;
    const named = detail.default_of.find((album) => album.id === groupId);
    if (named !== undefined) return `《${named.title}》`;
  }
  return "那张专辑";
}

/** 迁移的核对在新版本上的效果。 */
function reviewEffectText(item: ClaimItemDTO): string {
  if (item.effect === "valid") return "这个版本有同样的问题，核对会直接生效。";
  if (item.effect === "stale") return "这个版本的同类问题情况不同，核对不会生效，问题会再次提醒。";
  if (item.effect === "no_issue") return "这个版本现在没有这类问题，以后出现同样的问题时才生效。";
  return "";
}

/** 跳过的原因。 */
function skipReasonText(item: ClaimItemDTO, albumTitle: string): string {
  switch (item.reason) {
    case "target_has_correction":
      return `这个版本已经有自己的修正（${item.to === undefined ? "" : intentText(item.to, item.field)}），以它为准。`;
    case "target_has_review":
      return "这个版本已经核对过这一类问题，以它为准。";
    case "target_in_album":
      return `这个版本已经在另一张专辑里，不会归入${albumTitle}，需要的话可以在专辑页手动归入。`;
    case "already_in_album":
      return `这个版本已经在${albumTitle}里。`;
    case "target_has_link":
      return "这个版本已经有自己的外部对应，以它为准。";
    case "target_has_suppression":
      return "这个版本上已经有同样的“不再提出”。";
    case "no_matching_track":
      return "新版本里没有同一个文件的曲目，这一项留在旧版本。";
    case "not_transferable":
      if (item.kind === "match_dismissal") return "确认不对应只对旧版本当时的文件有效，不迁移；新版本对不上时会重新列出。";
      if (item.issue === "unidentified" || item.issue === "correction_shelved") return "这项核对针对旧版本当时的文件，不迁移；新版本有同样的问题时会重新列出。";
      return "缺失曲目的核对只属于旧版本，不迁移。";
    default:
      return item.reason ?? "";
  }
}

/** 预览里一项的说明：标题（哪一类）与一句话（会怎样）。detail 用来给专辑项补上专辑的名字。 */
export function claimItemText(item: ClaimItemDTO, detail: Pick<ClaimDetailDTO, "album" | "default_of">): { heading: string; body: string } {
  const albumTitle = albumTitleIn(detail, item.group);
  switch (item.kind) {
    case "correction": {
      const name = item.field === undefined ? "字段" : releaseFieldLabel(item.field);
      const old = item.from === undefined ? "" : intentText(item.from, item.field);
      return item.action === "move"
        ? { heading: `修正 · ${name}`, body: `旧版本的“${name}”${old}，迁到这个版本。` }
        : { heading: `修正 · ${name}`, body: `${skipReasonText(item, albumTitle)}旧版本的“${name}”${old}。` };
    }
    case "album":
      return item.action === "move"
        ? { heading: "所在的专辑", body: `这个版本会归入旧版本原来的专辑${albumTitle}，旧版本离开这张专辑。` }
        : { heading: "所在的专辑", body: `${skipReasonText(item, albumTitle)}旧版本会离开${albumTitle}。` };
    case "default":
      return item.action === "move"
        ? { heading: "默认版本", body: `这个版本接任${albumTitle}的默认版本。` }
        : { heading: "默认版本", body: `这个版本不会进入${albumTitle}，所以它的默认版本改回自动选择。` };
    case "review": {
      const name = item.issue === undefined ? "问题" : reviewIssueLabel(item.issue);
      const where = item.track === undefined ? "" : trackPlace(item);
      return item.action === "move"
        ? { heading: `核对 · ${name}`, body: `旧版本上${where}的核对迁到这个版本${item.track === undefined ? "" : "的同一首"}。${reviewEffectText(item)}` }
        : { heading: `核对 · ${name}`, body: skipReasonText(item, albumTitle) };
    }
    case "track_correction": {
      const name = item.field === undefined ? "字段" : trackFieldLabel(item.field);
      const old = item.from === undefined ? "" : intentText(item.from, item.field);
      const heading = `曲目修正 · ${trackPlace(item)}的${name}`;
      return item.action === "move"
        ? { heading, body: `旧版本这一首的“${name}”${old}，迁到新版本的同一首。` }
        : { heading, body: `${skipReasonText(item, albumTitle)}旧版本这一首的“${name}”${old}。` };
    }
    case "external_link": {
      const source = item.source === undefined ? "外部" : sourceName(item.source);
      const heading = item.object === "track" ? `外部对应 · ${trackPlace(item)}` : "外部对应";
      return item.action === "move"
        ? { heading, body: `旧版本${item.object === "track" ? "这一首" : ""}在 ${source} 上的人工对应迁到${item.object === "track" ? "新版本的同一首" : "这个版本"}。` }
        : { heading, body: skipReasonText(item, albumTitle) };
    }
    case "suppression": {
      const heading = `不再提出 · ${item.object === "track" ? `${trackPlace(item)}的` : ""}${suppressionSubjectName(item)}`;
      return item.action === "move"
        ? { heading, body: `旧版本上的“不再提出”迁到${item.object === "track" ? "新版本的同一首" : "这个版本"}，程序不会再提出同一项。` }
        : { heading, body: skipReasonText(item, albumTitle) };
    }
    case "match_dismissal":
      return { heading: `确认不对应 · ${item.source === undefined ? "外部" : sourceName(item.source)}`, body: skipReasonText(item, albumTitle) };
  }
}
