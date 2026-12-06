// 直接取 catalog 的格式化模块：这个文件也被 Playwright（Node）里的受控后端间接导入，公开入口连带组件与 CSS 加载不了。
import { fieldValueText, formatAlbumTypes, formatGenres } from "../catalog/format";
import type { FieldJSON } from "../catalog/api/decoders";
import { evidenceFieldLabel } from "../catalog/labels";
import { CORRECTABLE_FIELDS, type CorrectableField, type FieldValue, type ReviewableIssue, TRACK_CORRECTABLE_FIELDS, type TrackCorrectableField } from "./api/decoders";
import { messagesFor } from "../../shared/i18n";
import { governanceMessages } from "./messages";

/** 可修正字段的中文名；与发行详情、证据里的同名字段一一对应。 */
export const correctionFieldLabels: Readonly<Record<CorrectableField, string>> = {
  get title() { return messagesFor(governanceMessages).fieldTitle; },
  get album_title() { return messagesFor(governanceMessages).fieldAlbumTitle; },
  get album_artist() { return messagesFor(governanceMessages).fieldAlbumArtist; },
  get year() { return messagesFor(governanceMessages).fieldYear; },
  get release_date() { return messagesFor(governanceMessages).fieldReleaseDate; },
  get first_release_date() { return messagesFor(governanceMessages).fieldFirstReleaseDate; },
  get country() { return messagesFor(governanceMessages).fieldCountry; },
  get genre() { return messagesFor(governanceMessages).fieldGenre; },
  get label() { return messagesFor(governanceMessages).fieldLabel; },
  get catalog_number() { return messagesFor(governanceMessages).fieldCatalogNumber; },
  get edition() { return messagesFor(governanceMessages).fieldEdition; },
  get barcode() { return messagesFor(governanceMessages).fieldBarcode; },
  get album_type() { return messagesFor(governanceMessages).fieldAlbumType; },
  get media_type() { return messagesFor(governanceMessages).fieldMediaType; },
  get source_type() { return messagesFor(governanceMessages).fieldSourceType; },
};

/** 对象级、可以标记为已核对的问题的中文名：问题页、操作记录与“修改记录”共用。 */
export const reviewableIssueLabels: Readonly<Record<"grouping" | "missing_tracks" | "source_type" | "media_type" | "unidentified" | "correction_shelved" | "artwork_unselected" | "artwork_missing", string>> = {
  get grouping() { return messagesFor(governanceMessages).issueGrouping; },
  get missing_tracks() { return messagesFor(governanceMessages).issueMissingTracks; },
  get source_type() { return messagesFor(governanceMessages).issueSourceType; },
  get media_type() { return messagesFor(governanceMessages).issueMediaType; },
  get unidentified() { return messagesFor(governanceMessages).issueUnidentified; },
  get correction_shelved() { return messagesFor(governanceMessages).issueCorrectionShelved; },
  get artwork_unselected() { return messagesFor(governanceMessages).issueArtworkUnselected; },
  get artwork_missing() { return messagesFor(governanceMessages).issueArtworkMissing; },
};

/** 字段条目的种类：扫描拿不准、模型的修正没有通过核对、模型的修正已写入但待核实。 */
export const fieldIssueKindLabels: Readonly<Record<string, string>> = {
  get uncertain() { return messagesFor(governanceMessages).issueKindUncertain; },
  get model_rejected() { return messagesFor(governanceMessages).issueKindModelRejected; },
  get model_unverified() { return messagesFor(governanceMessages).issueKindModelUnverified; },
  get plugin_unverified() { return messagesFor(governanceMessages).issueKindPluginUnverified; },
  get model_external_mismatch() { return messagesFor(governanceMessages).issueKindModelExternalMismatch; },
};

/**
 * 一条可核对问题的中文名。对象级问题按上表；字段条目的核对键是“种类:字段”或“种类:曲目编号:字段”，
 * 写成“厂牌（模型修正未通过核对）”，曲目字段写“曲目的标题（拿不准）”。不认识的键原样显示。
 */
export function reviewIssueLabel(issue: ReviewableIssue): string {
  const m = messagesFor(governanceMessages);
  const fixed = (reviewableIssueLabels as Readonly<Record<string, string>>)[issue];
  if (fixed !== undefined) return fixed;
  const parts = issue.split(":");
  const kind = fieldIssueKindLabels[parts[0] ?? ""];
  const field = parts[parts.length - 1];
  if (kind === undefined || field === undefined || parts.length < 2) return issue;
  return m.issueWithKind(parts.length === 3 ? m.trackPrefix : "", evidenceFieldLabel(field), kind);
}

/** 标题、显示名与专辑艺人不能留空；其余字段可以明确设为空。 */
export function canBeEmpty(field: CorrectableField): boolean {
  return field !== "title" && field !== "album_title" && field !== "album_artist";
}

/**
 * 扫描值、修正值或有效值的显示：没有值写“（空）”，年份显示为数字，流派列表写成“国语流行乐 · 台语流行乐”，
 * 专辑类型（传入 field）写成“Album + Live”。
 */
export function displayValue(value: FieldValue | FieldJSON | null, field?: string): string {
  const m = messagesFor(governanceMessages);
  if (value === null) return m.emptyParen;
  const plainList = Array.isArray(value) && value.every((item) => typeof item === "string");
  const plain = typeof value === "string" || typeof value === "number" || plainList;
  // 旧有的九个字段（文字、年份、流派与类型列表）照原来的写法；新字段与结构化的值（署名、作品、日期、地区等）用目录的格式化。
  if (!plain || (field !== undefined && !(LEGACY_FIELDS as readonly string[]).includes(field))) {
    const text = fieldValueText(field === "album_type" ? "album_types" : (field ?? ""), value);
    return text === "—" ? m.emptyParen : text;
  }
  const text = Array.isArray(value) ? (field === "album_type" ? formatAlbumTypes(value as string[]) : formatGenres(value as string[])) : String(value);
  return text === "" ? m.emptyParen : text;
}

const LEGACY_FIELDS = ["title", "album_artist", "year", "genre", "label", "catalog_number", "edition", "barcode", "album_type", "artist"] as const;

/** 曲目字段（M7 I）的中文名。 */
export const trackFieldLabels: Readonly<Record<string, string>> = {
  get title() { return messagesFor(governanceMessages).trackFieldTitle; },
  get artist() { return messagesFor(governanceMessages).trackFieldArtist; },
  get track_number() { return messagesFor(governanceMessages).trackFieldTrackNumber; },
  get disc_number() { return messagesFor(governanceMessages).trackFieldDiscNumber; },
  get role_credits() { return messagesFor(governanceMessages).trackFieldRoleCredits; },
  get works() { return messagesFor(governanceMessages).trackFieldWorks; },
  get lyrics() { return messagesFor(governanceMessages).trackFieldLyrics; },
};

/** 修改记录里发行字段的中文名：编辑框里的名字优先，其余（外部资料补上的字段）用取值来历的字段名；不认识的原样显示。 */
export function releaseFieldLabel(field: string): string {
  return (correctionFieldLabels as Readonly<Record<string, string>>)[field] ?? evidenceFieldLabel(field === "album_types" ? "album_types" : field);
}

/** 修改记录里曲目字段的中文名。 */
export function trackFieldLabel(field: string): string {
  const m = messagesFor(governanceMessages);
  return trackFieldLabels[field] ?? m.trackFieldFallback(evidenceFieldLabel(field));
}

/** 问题里的字段名（证据字段）对应的可修正字段；不能在“编辑发行信息”里直接修改的字段为 null。 */
export function correctableFieldOf(field: string): CorrectableField | null {
  return CORRECTABLE_FIELDS.find((known) => known === field) ?? null;
}

/** 曲目字段条目的字段名对应的曲目可修正字段；不能在“修正曲目信息”里修改的为 null。 */
export function trackCorrectableFieldOf(field: string): TrackCorrectableField | null {
  return TRACK_CORRECTABLE_FIELDS.find((known) => known === field) ?? null;
}
