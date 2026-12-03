import type { PlanBasisDTO } from "./api/decoders";
import { releaseFieldLabels } from "./tool-labels";

// 方案卡片的文字：字段名、旧值与新值的显示、依据的来源。字段键与值来自后端的预览（各工具的 Preview），值来自曲库，是不可信文本，只按文本节点渲染。

const fieldLabels: Readonly<Record<string, string>> = {
  ...releaseFieldLabels,
  default_release_id: "默认发行",
  group: "所在专辑",
  grouping: "归组冲突",
  missing_tracks: "缺失曲目",
  unidentified: "无法识别",
  correction_shelved: "修正搁置",
  source_type: "来源类型",
  media_type: "介质类型",
  name: "主名",
  artist: "艺人",
  correction: "人工修正",
  group_default: "默认发行",
  issue_review: "问题核对",
};

// 核对问题的问题标识（与后端 governance.ReviewableIssue 一致）：“类型:字段”是专辑级，“类型:曲目ID:字段”是曲目级。
const issueKinds: Readonly<Record<string, string>> = {
  uncertain: "无法确定",
  model_external_mismatch: "模型修正与外部信息不一致",
  model_rejected: "模型修正被拒",
  model_unverified: "模型修正待核实",
  plugin_unverified: "插件信息未核对",
};

const trackFieldLabels: Readonly<Record<string, string>> = { title: "曲目标题", artist: "曲目艺人" };

/** 问题标识的中文：“曲目艺人：模型修正与外部资料不一致”；不是问题标识时是 null。 */
function issueLabel(field: string): string | null {
  const parts = field.split(":");
  if (parts.length < 2 || parts.length > 3) return null;
  const kind = issueKinds[parts[0] ?? ""];
  const name = parts[parts.length - 1] ?? "";
  if (kind === undefined) return null;
  const subject = parts.length === 3 ? (trackFieldLabels[name] ?? `曲目${fieldLabels[name] ?? name}`) : (fieldLabels[name] ?? name);
  return `${subject}：${kind}`;
}

/** 字段键的中文名：认领的键是“类别.字段”（取字段部分），忽略候选的键以 ignored: 开头，核对问题的键是问题标识；不认识的键原样显示。 */
export function planFieldLabel(field: string): string {
  if (field.startsWith("ignored:")) return "重复艺人提示";
  const issue = issueLabel(field);
  if (issue !== null) return issue;
  const known = fieldLabels[field];
  if (known !== undefined) return known;
  const dot = field.lastIndexOf(".");
  return dot < 0 ? field : (fieldLabels[field.slice(dot + 1)] ?? field);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** 旧值或新值的显示：没有值写“（空）”，列表（流派）用“ · ”连接，对象取它的标题或名字，布尔值写“是/否”。 */
export function planValueText(value: unknown): string {
  if (value === null || value === undefined || value === "") return "（空）";
  if (typeof value === "string") return value;
  if (typeof value === "number") return String(value);
  if (typeof value === "boolean") return value ? "是" : "否";
  if (Array.isArray(value)) return value.length === 0 ? "（空）" : value.map(planValueText).join(" · ");
  if (isRecord(value)) {
    for (const key of ["title", "name"]) {
      const text = value[key];
      if (typeof text === "string" && text !== "") return text;
    }
  }
  return JSON.stringify(value);
}

const basisSources: Readonly<Record<PlanBasisDTO["source"], string>> = {
  local: "本地证据",
  external: "外部信息",
  mixed: "本地证据与外部信息",
};

/** 依据的来源：本地证据、外部资料或两者都有（ADR 0005 4.3）。 */
export function basisSourceLabel(source: PlanBasisDTO["source"]): string {
  return basisSources[source];
}
