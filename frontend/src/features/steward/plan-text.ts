import type { PlanBasisDTO } from "./api/decoders";
import { releaseFieldLabels } from "./tool-labels";
import { messagesFor } from "../../shared/i18n";
import { stewardMessages } from "./messages";

// 方案卡片的文字：字段名、旧值与新值的显示、依据的来源。字段键与值来自后端的预览（各工具的 Preview），值来自曲库，是不可信文本，只按文本节点渲染。

const fieldLabels: Readonly<Record<string, string>> = {
  get default_release_id() { return messagesFor(stewardMessages).fDefaultRelease; },
  get group() { return messagesFor(stewardMessages).fGroup; },
  get grouping() { return messagesFor(stewardMessages).fGrouping; },
  get missing_tracks() { return messagesFor(stewardMessages).fMissingTracks; },
  get unidentified() { return messagesFor(stewardMessages).fUnidentified; },
  get correction_shelved() { return messagesFor(stewardMessages).fShelved; },
  get artwork_unselected() { return messagesFor(stewardMessages).fArtworkUnselected; },
  get artwork_missing() { return messagesFor(stewardMessages).fArtworkMissing; },
  get source_type() { return messagesFor(stewardMessages).fSourceType; },
  get media_type() { return messagesFor(stewardMessages).fMediaType; },
  get name() { return messagesFor(stewardMessages).fName; },
  get artist() { return messagesFor(stewardMessages).fArtist; },
  get correction() { return messagesFor(stewardMessages).fCorrection; },
  get group_default() { return messagesFor(stewardMessages).fDefaultRelease; },
  get issue_review() { return messagesFor(stewardMessages).fIssueReview; },
};

/** 字段名：方案自己的字段优先，其次是专辑字段。 */
function fieldLabelOf(key: string): string | undefined {
  return fieldLabels[key] ?? releaseFieldLabels[key];
}

// 核对问题的问题标识（与后端 governance.ReviewableIssue 一致）：“类型:字段”是专辑级，“类型:曲目ID:字段”是曲目级。
const issueKinds: Readonly<Record<string, string>> = {
  get uncertain() { return messagesFor(stewardMessages).ikUncertain; },
  get model_external_mismatch() { return messagesFor(stewardMessages).ikExternalMismatch; },
  get model_rejected() { return messagesFor(stewardMessages).ikRejected; },
  get model_unverified() { return messagesFor(stewardMessages).ikUnverified; },
  get plugin_unverified() { return messagesFor(stewardMessages).ikPlugin; },
};

const trackFieldLabels: Readonly<Record<string, string>> = { get title() { return messagesFor(stewardMessages).trackTitle; }, get artist() { return messagesFor(stewardMessages).trackArtist; } };

/** 问题标识的中文：“曲目艺人：模型修正与外部资料不一致”；不是问题标识时是 null。 */
function issueLabel(field: string): string | null {
  const m = messagesFor(stewardMessages);
  const parts = field.split(":");
  if (parts.length < 2 || parts.length > 3) return null;
  const kind = issueKinds[parts[0] ?? ""];
  const name = parts[parts.length - 1] ?? "";
  if (kind === undefined) return null;
  const subject = parts.length === 3 ? (trackFieldLabels[name] ?? m.trackFieldFallback(fieldLabelOf(name) ?? name)) : (fieldLabelOf(name) ?? name);
  return m.issueLabel(subject, kind);
}

/** 字段键的中文名：认领的键是“类别.字段”（取字段部分），忽略候选的键以 ignored: 开头，核对问题的键是问题标识；不认识的键原样显示。 */
export function planFieldLabel(field: string): string {
  const m = messagesFor(stewardMessages);
  if (field.startsWith("ignored:")) return m.duplicateHint;
  const issue = issueLabel(field);
  if (issue !== null) return issue;
  const known = fieldLabelOf(field);
  if (known !== undefined) return known;
  const dot = field.lastIndexOf(".");
  return dot < 0 ? field : (fieldLabelOf(field.slice(dot + 1)) ?? field);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** 旧值或新值的显示：没有值写“（空）”，列表（流派）用“ · ”连接，对象取它的标题或名字，布尔值写“是/否”。 */
export function planValueText(value: unknown): string {
  const m = messagesFor(stewardMessages);
  if (value === null || value === undefined || value === "") return m.emptyParen;
  if (typeof value === "string") return value;
  if (typeof value === "number") return String(value);
  if (typeof value === "boolean") return value ? m.yes : m.no;
  if (Array.isArray(value)) return value.length === 0 ? m.emptyParen : value.map(planValueText).join(" · ");
  if (isRecord(value)) {
    for (const key of ["title", "name"]) {
      const text = value[key];
      if (typeof text === "string" && text !== "") return text;
    }
  }
  return JSON.stringify(value);
}

const basisSources: Readonly<Record<PlanBasisDTO["source"], string>> = {
  get local() { return messagesFor(stewardMessages).bsLocal; },
  get external() { return messagesFor(stewardMessages).bsExternal; },
  get mixed() { return messagesFor(stewardMessages).bsMixed; },
};

/** 依据的来源：本地证据、外部资料或两者都有（ADR 0005 4.3）。 */
export function basisSourceLabel(source: PlanBasisDTO["source"]): string {
  return basisSources[source];
}
