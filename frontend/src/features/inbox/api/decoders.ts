import { decode as d } from "../../../shared/api";
import { releaseSummaryDecoder } from "../../catalog/api/decoders";
import { candidateRowDecoder, claimEntryDecoder, handledByDecoder } from "../../governance/api/decoders";
import { reportDecoder } from "../../steward";

export type { HandledByDTO } from "../../governance/api/decoders";

/** 待处理里的问题类别：发行的七类（含缺封面）、待认领的旧发行、艺人候选与后台调查的问题报告。 */
export const OPEN_CATEGORIES = ["source", "fields", "artwork", "grouping", "missing_tracks", "correction_shelved", "claim", "artist", "report"] as const;
export type OpenCategory = (typeof OPEN_CATEGORIES)[number];
/** 已处理的四类：已核对、已忽略、放宽匹配、模型修正。 */
export const DONE_CATEGORIES = ["reviewed", "ignored", "relaxed", "corrected"] as const;
export type DoneCategory = (typeof DONE_CATEGORIES)[number];
export type InboxView = "open" | "done";
export const INBOX_ITEM_KINDS = ["release", "claim", "artist", "report"] as const;
export const INBOX_SOURCE_STATES = ["unmatched", "conflict", "query_error", "unidentified"] as const;
export const INBOX_ARTWORK_STATES = ["artwork_unselected", "artwork_missing"] as const;

const MAX_INBOX_PAGE_ITEMS = 100;
const count = () => d.integer({ min: 0 });

// 外部来源的状况：都没认出（unmatched）、分不出版本（conflict，candidates 是对得上的候选数）、查询出错（query_error）、线索不足没法查（unidentified）。
const openMarksDecoder = d.object({
  source: d.nullable(d.object({ state: d.oneOf(INBOX_SOURCE_STATES), candidates: count() })),
  fields: count(),
  plugin: count(),
  grouping: d.boolean(),
  missing_tracks: count(),
  correction_shelved: d.boolean(),
  // 缺封面：有附图未设封面，或没有附图也没有封面；没有这一项时为 null。
  artwork: d.nullable(d.oneOf(INBOX_ARTWORK_STATES)),
});
const doneMarkDecoder = d.object({
  category: d.oneOf(DONE_CATEGORIES),
  count: d.integer({ min: 1 }),
  at: d.timestamp(),
  by: handledByDecoder,
});

const itemShape = {
  key: d.string({ min: 1, max: 300 }),
  at: d.timestamp(),
  open: d.optional(d.nullable(openMarksDecoder)),
  done: d.optional(d.nullable(d.array(doneMarkDecoder, { max: DONE_CATEGORIES.length }))),
};
const releaseItemDecoder = d.object({
  ...itemShape,
  kind: d.literal("release"),
  release: releaseSummaryDecoder,
  group_id: d.uuid(),
  edition: d.nullable(d.string()),
});
const claimItemDecoder = d.object({ ...itemShape, kind: d.literal("claim"), claim: claimEntryDecoder });
const artistItemDecoder = d.object({ ...itemShape, kind: d.literal("artist"), artist: candidateRowDecoder });
const reportItemDecoder = d.object({ ...itemShape, kind: d.literal("report"), report: reportDecoder });

const inboxItemDecoder = (raw: unknown, path: string) => {
  const kind = d.object({ kind: d.oneOf(INBOX_ITEM_KINDS) })(raw, path).kind;
  if (kind === "claim") return claimItemDecoder(raw, path);
  if (kind === "report") return reportItemDecoder(raw, path);
  if (kind === "artist") return artistItemDecoder(raw, path);
  return releaseItemDecoder(raw, path);
};

const openSummaryDecoder = d.object({ all: count(), ...Object.fromEntries(OPEN_CATEGORIES.map((category) => [category, count()])) } as Record<"all" | OpenCategory, d.Decoder<number>>);
const doneSummaryDecoder = d.object({ all: count(), ...Object.fromEntries(DONE_CATEGORIES.map((category) => [category, count()])) } as Record<"all" | DoneCategory, d.Decoder<number>>);

const inboxPageDecoder = d.object({
  items: d.array(inboxItemDecoder, { max: MAX_INBOX_PAGE_ITEMS }),
  pagination: d.object({ page: d.integer({ min: 1 }), page_size: d.integer({ min: 1, max: MAX_INBOX_PAGE_ITEMS }), total: count() }),
  // 按对象计数，不随视图、类别与分页变化。
  summary: d.object({ open: openSummaryDecoder, done: doneSummaryDecoder }),
});

/** GET /api/v1/admin/inbox：一个对象一行（发行、待认领的旧发行、艺人候选、问题报告）。 */
export const decodeInboxPage = d.defineDecoder(inboxPageDecoder);
export type InboxPageDTO = d.Infer<typeof inboxPageDecoder>;
export type InboxItemDTO = InboxPageDTO["items"][number];
export type ReleaseInboxItemDTO = d.Infer<typeof releaseItemDecoder>;
export type ClaimInboxItemDTO = d.Infer<typeof claimItemDecoder>;
export type ArtistInboxItemDTO = d.Infer<typeof artistItemDecoder>;
export type ReportInboxItemDTO = d.Infer<typeof reportItemDecoder>;
export type OpenMarksDTO = d.Infer<typeof openMarksDecoder>;
export type DoneMarkDTO = d.Infer<typeof doneMarkDecoder>;
