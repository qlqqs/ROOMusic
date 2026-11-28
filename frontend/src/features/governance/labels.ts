// 直接取 catalog 的格式化模块：这个文件也被 Playwright（Node）里的受控后端间接导入，公开入口连带组件与 CSS 加载不了。
import { formatAlbumTypes, formatGenres } from "../catalog/format";
import { CORRECTABLE_FIELDS, type CorrectableField, type FieldValue, type ReviewableIssue } from "./api/decoders";

/** 可修正字段的中文名；与发行详情、证据里的同名字段一一对应。 */
export const correctionFieldLabels: Readonly<Record<CorrectableField, string>> = {
  title: "标题",
  album_artist: "专辑艺人",
  year: "年份",
  genre: "流派",
  label: "厂牌",
  catalog_number: "编号",
  edition: "版本说明",
  barcode: "条码",
  album_type: "专辑类型",
};

/** 可以标记为已核对的问题的中文名：问题页、操作记录与“修改记录”共用。 */
export const reviewableIssueLabels: Readonly<Record<ReviewableIssue, string>> = {
  grouping: "归组冲突",
  missing_tracks: "缺失曲目",
  source_type: "来源类型",
  media_type: "介质类型",
};

/** 标题与专辑艺人不能留空；其余字段可以明确设为空。 */
export function canBeEmpty(field: CorrectableField): boolean {
  return field !== "title" && field !== "album_artist";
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
