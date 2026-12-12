import { decode as d } from "../../../shared/api";

/** 单个文件里一个标签的改动：before 是文件里现在的值，after 是要写入的值；空数组表示没有这个标签。封面的值是图片摘要。 */
// 歌词等标签可能很长，值不按普通文字字段的长度限制。
const tagValueDecoder = d.string({ max: d.unbounded });
const changeDecoder = d.object({
  field: d.string({ min: 1 }),
  before: d.array(tagValueDecoder, { max: d.unbounded }),
  after: d.array(tagValueDecoder, { max: d.unbounded }),
});
export type TagChangeDTO = d.Infer<typeof changeDecoder>;

/** 保持原样的标签：unverified 是待核实的整理值（整个标签不写），unverified_partial 是其中一部分值待核实（只写已核实的），sidecar_lyrics 是旁边已有歌词文件。 */
export const keptReasons = ["unverified", "unverified_partial", "sidecar_lyrics"] as const;
const keptDecoder = d.object({ field: d.string({ min: 1 }), reason: d.oneOf(keptReasons) });
export type KeptFieldDTO = d.Infer<typeof keptDecoder>;

const fileDecoder = d.object({
  release_id: d.uuid(),
  track_id: d.uuid(),
  root_id: d.uuid(),
  root_name: d.string({ min: 1 }),
  relative_path: d.string({ min: 1 }),
  disc_number: d.integer({ min: 0 }),
  track_number: d.integer({ min: 0 }),
  changes: d.array(changeDecoder, { max: d.unbounded }),
  album_changes: d.array(changeDecoder, { max: d.unbounded }),
  track_changes: d.array(changeDecoder, { max: d.unbounded }),
  kept: d.array(keptDecoder, { max: d.unbounded }),
  reason: d.optional(d.string({ min: 1 })),
});
export type TagFileDTO = d.Infer<typeof fileDecoder>;

/** 范围汇总：fields 是各标签要改的文件数，skipped 是各跳过原因的文件数（键由后端决定，未知的按“其他”显示）。 */
const summaryDecoder = d.object({
  releases: d.integer({ min: 0 }),
  files: d.integer({ min: 0 }),
  changed_files: d.integer({ min: 0 }),
  unchanged_files: d.integer({ min: 0 }),
  fields: d.record(d.integer({ min: 0 })),
  skipped: d.record(d.integer({ min: 0 })),
});
export type TagSummaryDTO = d.Infer<typeof summaryDecoder>;
export const decodeTagSummary = d.defineDecoder(summaryDecoder);

/**
 * GET /admin/tag-writeback/releases/{id}：一张专辑的写入预览。
 * status：changes 有改动；unchanged 文件已和资料库一致；skipped 有文件但都写不了；其余是整张跳过的原因（root_not_authorized、cue_release 等）。
 * written：写过（可以恢复）；restorable_files：能恢复的文件数。
 */
const releasePreviewDecoder = d.object({
  release_id: d.uuid(),
  reason: d.optional(d.string({ min: 1 })),
  files: d.array(fileDecoder, { max: d.unbounded }),
  summary: summaryDecoder,
  status: d.string({ min: 1 }),
  written: d.boolean(),
  restorable_files: d.integer({ min: 0 }),
});
export type TagReleasePreviewDTO = d.Infer<typeof releasePreviewDecoder>;
export const decodeTagReleasePreview = d.defineDecoder(releasePreviewDecoder);

/** GET /admin/tag-writeback/releases/{id}/state：只查数据库，写过没有、能恢复几个文件。 */
const releaseStateDecoder = d.object({ written: d.boolean(), restorable_files: d.integer({ min: 0 }) });
export type TagReleaseStateDTO = d.Infer<typeof releaseStateDecoder>;
export const decodeTagReleaseState = d.defineDecoder(releaseStateDecoder);

export const runKinds = ["write", "restore"] as const;
export const runStates = ["running", "succeeded", "failed", "canceled"] as const;
export const scopeTypes = ["release", "releases", "library", "root", "filter", "run"] as const;
export type TagScopeType = (typeof scopeTypes)[number];

const scopeDecoder = d.object({
  type: d.oneOf(scopeTypes),
  release_id: d.optional(d.uuid()),
  release_ids: d.optional(d.array(d.uuid(), { max: 200 })),
  root_id: d.optional(d.uuid()),
  run_id: d.optional(d.uuid()),
  q: d.optional(d.string()),
  attention: d.optional(d.literal("required")),
  /** 目录名或筛选词，由服务器写入。 */
  name: d.optional(d.string()),
});
export type TagScopeDTO = d.Infer<typeof scopeDecoder>;

/** 一次写入或恢复。waiting 是暂时等待的原因（scan_running 等）；reason 是失败原因；restorable 表示这批写入还有能恢复的文件，restorable_files 是现在能恢复的文件数。 */
const runDecoder = d.object({
  id: d.uuid(),
  kind: d.oneOf(runKinds),
  source: d.oneOf(["ui", "steward"] as const),
  scope: scopeDecoder,
  state: d.oneOf(runStates),
  waiting: d.nullable(d.string({ min: 1 })),
  total_files: d.integer({ min: 0 }),
  processed_files: d.integer({ min: 0 }),
  changed_files: d.integer({ min: 0 }),
  unchanged_files: d.integer({ min: 0 }),
  changed_fields: d.record(d.integer({ min: 0 })),
  skipped: d.record(d.integer({ min: 0 })),
  reason: d.nullable(d.string({ min: 1 })),
  started_at: d.timestamp(),
  finished_at: d.nullable(d.timestamp()),
  restorable: d.boolean(),
  restorable_files: d.integer({ min: 0 }),
});
export type TagRunDTO = d.Infer<typeof runDecoder>;

const runEnvelopeDecoder = d.object({ run: runDecoder });
export const decodeTagRun = d.defineDecoder(runEnvelopeDecoder);

/** current：正在运行的那一次；last_batch：最近结束的一次整库、目录或筛选写入或恢复。 */
const latestDecoder = d.object({ current: d.nullable(runDecoder), last_batch: d.nullable(runDecoder) });
export type TagLatestDTO = d.Infer<typeof latestDecoder>;
export const decodeTagLatest = d.defineDecoder(latestDecoder);
