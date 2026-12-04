import type { FieldProvenanceDTO } from "./api/decoders";
import { fieldValueText } from "./format";
import { messagesFor } from "../../shared/i18n";
import { catalogMessages } from "./messages";

type FieldLayer = FieldProvenanceDTO["layer"];
type Candidate = { layer: FieldLayer; source?: string | undefined; value: FieldProvenanceDTO["value"]; valid: boolean; reason?: string | undefined };

/** 对照表一边的值：显示文本、来自哪一层，以及页面是否正显示它。 */
export type DigestSide = { text: string; layer: FieldLayer; source: string | undefined; shown: boolean };

/** 对照表的一行：本地一边与外部一边。曲目层同一字段合成一行，count 是曲目数。 */
export type DigestRow = {
  key: string;
  field: string;
  target: "release" | "track";
  /** 曲目层合成的曲目数；专辑字段为 1。 */
  count: number;
  /** 本地一边（人工、模型、扫描、程序推断里排在最前的有效值）；没有时为 null。 */
  local: DigestSide | null;
  /** 外部一边；没有时为 null。 */
  external: DigestSide | null;
  /** 本地的值被拒用的原因码（如 invalid_value）；本地一边因此为空。 */
  rejected: string | undefined;
  /** 各曲目的值不尽相同时：local、external 是第一首的例子，extra 是其余曲目数。 */
  extra: number;
  /** 各曲目差在哪（大小写、撇号和引号……），用于悬停提示。 */
  differences: readonly DifferenceKind[];
  /** 这一行涉及的曲目；专辑字段为空。 */
  trackIds: readonly string[];
};

/** 外部补上的字段（本地没有值）：专辑字段一项一个，曲目字段按字段与来源合并计数。 */
export type FilledItem = { key: string; field: string; target: "release" | "track"; source: string | undefined; count: number; text: string };

/** 各层一致的字段：专辑字段一项一个，曲目字段按字段合并计数（展开“N 项一致”时列出）。 */
export type ConsistentItem = { key: string; field: string; target: "release" | "track"; count: number };

export type ProvenanceDigest = { rows: DigestRow[]; filled: FilledItem[]; consistent: number; consistentItems: ConsistentItem[] };

const LOCAL_LAYERS: readonly FieldLayer[] = ["manual", "model", "scan", "program"];
/** 本地值被拒用、值得指出的原因；过期、撤回这类是正常的层间更替，不列。 */
const REJECTED_REASONS = new Set(["invalid_value", "placeholder"]);

function present(value: FieldProvenanceDTO["value"]): boolean {
  if (value === null) return false;
  if (typeof value === "string") return value.trim() !== "";
  if (Array.isArray(value)) return value.length > 0;
  return true;
}

function candidates(row: FieldProvenanceDTO): Candidate[] {
  return [{ layer: row.layer, source: row.source, value: row.value, valid: true }, ...row.overridden];
}

function side(row: FieldProvenanceDTO, candidate: Candidate | undefined): DigestSide | null {
  if (candidate === undefined) return null;
  // 页面显示的是排在最前的那一层（row.layer），每一层最多一个值。
  return { text: fieldValueText(row.field, candidate.value), layer: candidate.layer, source: candidate.source, shown: candidate.layer === row.layer && candidate.source === row.source };
}

type Classified =
  | { kind: "differ" | "changed" | "rejected"; local: DigestSide | null; external: DigestSide | null; rejected: string | undefined }
  | { kind: "filled"; external: DigestSide }
  | { kind: "same" };

/** 一个字段（一首曲目的一个字段）归到哪一类。比较的是显示文本：时长差零点几秒、显示相同的不算不同。 */
function classify(row: FieldProvenanceDTO): Classified {
  const all = candidates(row);
  const valid = all.filter((candidate) => candidate.valid && present(candidate.value));
  const local = valid.find((candidate) => LOCAL_LAYERS.includes(candidate.layer));
  const external = valid.find((candidate) => candidate.layer === "external");
  const localSide = side(row, local);
  const externalSide = side(row, external);
  if (localSide !== null && externalSide !== null && localSide.text !== externalSide.text) {
    return { kind: "differ", local: localSide, external: externalSide, rejected: undefined };
  }
  const rejected = all.find((candidate) => !candidate.valid && candidate.reason !== undefined && REJECTED_REASONS.has(candidate.reason) && LOCAL_LAYERS.includes(candidate.layer));
  if (localSide === null && rejected !== undefined) {
    return { kind: "rejected", local: null, external: externalSide, rejected: rejected.reason };
  }
  if ((row.layer === "manual" || row.layer === "model") && localSide !== null) {
    const replaced = valid.some((candidate) => candidate.layer !== row.layer && fieldValueText(row.field, candidate.value) !== localSide.text);
    if (replaced) return { kind: "changed", local: localSide, external: externalSide, rejected: undefined };
  }
  if (localSide === null && externalSide !== null) return { kind: "filled", external: externalSide };
  return { kind: "same" };
}

const QUOTES = /[‘’‚‛′`´]/g;
const DOUBLE_QUOTES = /[“”„‟″]/g;
const DASHES = /[‐-―−]/g;
const plainQuotes = (text: string) => text.replace(QUOTES, "'").replace(DOUBLE_QUOTES, '"').replace(DASHES, "-");
const plainSpace = (text: string) => text.replace(/\s+/g, " ").trim();

/** 写法差异的类别：quotes 撇号和引号、space 空格、case 大小写、spelling 去掉这些差别仍不同（显示文字见 differenceKindLabel）。 */
export type DifferenceKind = "quotes" | "space" | "case" | "spelling";

const NORMALIZERS: readonly (readonly [DifferenceKind, (text: string) => string])[] = [
  ["quotes", plainQuotes],
  ["space", plainSpace],
  ["case", (text) => text.toLowerCase()],
];

const normalizeExcept = (text: string, skip: DifferenceKind | undefined) => NORMALIZERS.reduce((current, [kind, normalize]) => (kind === skip ? current : normalize(current)), text);

/** 两种写法差在哪：大小写、撇号和引号、空格；去掉这些差别仍不同时写“写法”。只列确实需要的那几种。 */
export function differenceKinds(a: string, b: string): DifferenceKind[] {
  if (a === b) return [];
  if (normalizeExcept(a, undefined) !== normalizeExcept(b, undefined)) return ["spelling"];
  return NORMALIZERS.map(([kind]) => kind).filter((kind) => normalizeExcept(a, kind) !== normalizeExcept(b, kind));
}

type Pending = { field: string; kind: "differ" | "changed" | "rejected"; items: { trackId: string; local: DigestSide | null; external: DigestSide | null; rejected: string | undefined }[] };

const pairKey = (local: DigestSide | null, external: DigestSide | null) => `${local?.text ?? ""}\u0000${external?.text ?? ""}`;

/**
 * 把取值来历归纳成“需要看的”几行：
 * - 本地与外部资料显示不同的、本地值被拒用的、人工或模型改过的，列成对照行；曲目层同一字段同一类合成一行。
 * - 本地没有、由外部补上的，归为补上的字段（曲目层按字段与来源计数）。
 * - 其余各层一致的只计数。
 */
export function digestProvenance(provenance: readonly FieldProvenanceDTO[]): ProvenanceDigest {
  const rows: DigestRow[] = [];
  const filled = new Map<string, FilledItem>();
  const tracks = new Map<string, Pending>();
  const same = new Map<string, ConsistentItem>();
  let consistent = 0;
  for (const row of provenance) {
    const result = classify(row);
    if (result.kind === "same") {
      consistent += 1;
      const target = row.track_id === undefined ? "release" : "track";
      const key = `${target}:${row.field}`;
      const current = same.get(key);
      if (current === undefined) same.set(key, { key, field: row.field, target, count: 1 });
      else current.count += 1;
      continue;
    }
    if (result.kind === "filled") {
      const target = row.track_id === undefined ? "release" : "track";
      const key = `${target}:${row.field}:${result.external.source ?? ""}`;
      const current = filled.get(key);
      if (current === undefined) filled.set(key, { key, field: row.field, target, source: result.external.source, count: 1, text: result.external.text });
      else current.count += 1;
      continue;
    }
    if (row.track_id === undefined) {
      rows.push({ key: `release:${row.field}`, field: row.field, target: "release", count: 1, local: result.local, external: result.external, rejected: result.rejected, extra: 0, differences: [], trackIds: [] });
      continue;
    }
    const key = `${row.field}:${result.kind}`;
    const pending = tracks.get(key) ?? { field: row.field, kind: result.kind, items: [] };
    pending.items.push({ trackId: row.track_id, local: result.local, external: result.external, rejected: result.rejected });
    tracks.set(key, pending);
  }
  for (const [key, pending] of tracks) {
    // 各首不同时，例子挑差别最明显的一首：先挑字母不同（写法、大小写）的，标点和空格的差别最不显眼。
    const visible = (item: Pending["items"][number]) => {
      const kinds = differenceKinds(item.local?.text ?? "", item.external?.text ?? "");
      return kinds.includes("spelling") ? 2 : kinds.includes("case") ? 1 : 0;
    };
    const first = pending.items.reduce<Pending["items"][number] | undefined>((best, item) => (best === undefined || visible(item) > visible(best) ? item : best), undefined);
    if (first === undefined) continue;
    const same = pending.items.every((item) => pairKey(item.local, item.external) === pairKey(first.local, first.external));
    const differences = same || pending.kind !== "differ" ? [] : [...new Set(pending.items.flatMap((item) => differenceKinds(item.local?.text ?? "", item.external?.text ?? "")))];
    rows.push({
      key: `track:${key}`,
      field: pending.field,
      target: "track",
      count: pending.items.length,
      local: first.local,
      external: first.external,
      rejected: first.rejected,
      extra: same ? 0 : pending.items.length - 1,
      differences,
      trackIds: pending.items.map((item) => item.trackId),
    });
  }
  return { rows, filled: [...filled.values()], consistent, consistentItems: [...same.values()] };
}

/** 写法差异类别的显示文字。 */
export function differenceKindLabel(kind: DifferenceKind): string {
  const m = messagesFor(catalogMessages);
  return kind === "quotes" ? m.diffQuotes : kind === "space" ? m.diffSpace : kind === "case" ? m.diffCase : m.diffSpelling;
}
