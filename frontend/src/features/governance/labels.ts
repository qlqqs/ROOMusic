// 直接取 catalog 的格式化模块：这个文件也被 Playwright（Node）里的受控后端间接导入，公开入口连带组件与 CSS 加载不了。
import { formatAlbumTypes, formatGenres } from "../catalog/format";
import { evidenceFieldLabel } from "../catalog/labels";
import { CORRECTABLE_FIELDS, type CorrectableField, type FieldValue, type ReviewableIssue } from "./api/decoders";

/** 可修正字段的中文名；与发行详情、证据里的同名字段一一对应。 */
export const correctionFieldLabels: Readonly<Record<CorrectableField, string>> = {
  title: "标题",
  album_title: "专辑名（显示名）",
  album_artist: "专辑艺人",
  year: "年份",
  release_date: "发行日期",
  first_release_date: "首发日期",
  country: "地区",
  genre: "流派",
  label: "厂牌",
  catalog_number: "编号",
  edition: "版本说明",
  barcode: "条码",
  album_type: "专辑类型",
  media_type: "介质类型",
  source_type: "来源类型",
};

/** 对象级、可以标记为已核对的问题的中文名：问题页、操作记录与“修改记录”共用。 */
export const reviewableIssueLabels: Readonly<Record<"grouping" | "missing_tracks" | "source_type" | "media_type", string>> = {
  grouping: "归组冲突",
  missing_tracks: "缺失曲目",
  source_type: "来源类型",
  media_type: "介质类型",
};

/** 字段条目的种类：扫描拿不准、模型与外部资料给的值不一致、模型的修正没有通过核对。 */
export const fieldIssueKindLabels: Readonly<Record<string, string>> = {
  uncertain: "拿不准",
  model_external_mismatch: "模型与外部不一致",
  model_rejected: "模型修正未通过核对",
};

/**
 * 一条可核对问题的中文名。对象级问题按上表；字段条目的核对键是“种类:字段”或“种类:曲目编号:字段”，
 * 写成“厂牌（模型与外部不一致）”，曲目字段写“曲目的标题（拿不准）”。不认识的键原样显示。
 */
export function reviewIssueLabel(issue: ReviewableIssue): string {
  const fixed = (reviewableIssueLabels as Readonly<Record<string, string>>)[issue];
  if (fixed !== undefined) return fixed;
  const parts = issue.split(":");
  const kind = fieldIssueKindLabels[parts[0] ?? ""];
  const field = parts[parts.length - 1];
  if (kind === undefined || field === undefined || parts.length < 2) return issue;
  return `${parts.length === 3 ? "曲目的" : ""}${evidenceFieldLabel(field)}（${kind}）`;
}

/** 标题、显示名与专辑艺人不能留空；其余字段可以明确设为空。 */
export function canBeEmpty(field: CorrectableField): boolean {
  return field !== "title" && field !== "album_title" && field !== "album_artist";
}

/**
 * 扫描值、修正值或有效值的显示：没有值写“（空）”，年份显示为数字，流派列表写成“国语流行乐 · 台语流行乐”，
 * 专辑类型（传入 field）写成“Album + Live”。
 */
export function displayValue(value: FieldValue | null, field?: string): string {
  const text = Array.isArray(value) ? (field === "album_type" ? formatAlbumTypes(value) : formatGenres(value)) : value === null ? "" : String(value);
  return text === "" ? "（空）" : text;
}

/** 曲目字段（M7 I）的中文名。 */
export const trackFieldLabels: Readonly<Record<"title" | "artist", string>> = { title: "曲目标题", artist: "曲目艺人" };

/** 问题里的字段名（证据字段）对应的可修正字段；不能在“编辑发行信息”里直接修改的字段为 null。 */
export function correctableFieldOf(field: string): CorrectableField | null {
  return CORRECTABLE_FIELDS.find((known) => known === field) ?? null;
}
