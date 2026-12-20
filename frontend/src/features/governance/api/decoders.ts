import { decode as d } from "../../../shared/api";
import { mediaTextDecoder } from "../../../shared/api/media-text";
// 直接取 catalog 的解码器模块而不是公开入口：公开入口连带导入组件与 CSS，Playwright（Node）里的受控后端导入这个文件时加载不了。
import { fieldJSONDecoder, releaseDescriptionDecoder, releaseSummaryDecoder } from "../../catalog/api/decoders";
import { artistRoles, artistSummaryDecoder } from "../../catalog/api/artist-summary";

// 发行字段修正（M3）的响应解码。可修正的字段与后端 backend/internal/catalog/corrections.go 的 correctableFields 一致，
// 顺序也是接口返回的顺序。后端新增可修正字段时，样本契约测试先失败，在这里补上才算确认前端已经知道。
// 编辑发行信息里能改的字段：页面上显示的发行字段（封面另有入口）。顺序由接口给出。
export const CORRECTABLE_FIELDS = [
  "title",
  "album_title",
  "album_artist",
  "year",
  "release_date",
  "first_release_date",
  "country",
  "genre",
  "label",
  "catalog_number",
  "edition",
  "barcode",
  "album_type",
  "media_type",
  "source_type",
] as const;
export type CorrectableField = (typeof CORRECTABLE_FIELDS)[number];

const MAX_FIELD_TEXT = 4096; // 修正值的字节上限（后端 maxCorrectionTextBytes）；扫描值同样有界

export const MAX_GENRES = 20; // 每张专辑最多的流派数（后端同样的上限）

// 年份是 1 到 9999 的整数，流派与专辑类型是字符串列表，其余字段是字符串；按值的运行时类型选择解码器，字段与类型的对应由后端保证。
export type FieldValue = string | number | string[];
const fieldValueDecoder: d.Decoder<FieldValue> = (input, path) =>
  typeof input === "number"
    ? d.integer({ min: 1, max: 9999 })(input, path)
    : Array.isArray(input)
      ? d.array(d.string({ min: 1, max: MAX_FIELD_TEXT }), { min: 1, max: MAX_GENRES })(input, path)
      : d.string({ max: MAX_FIELD_TEXT })(input, path);

// 当前的修正意图：set 带值，null 表示明确设为空（没有 value）。没有修正时整个 correction 为 null。
const correctionDecoder = d.object({
  mode: d.oneOf(["set", "null"] as const),
  value: d.optional(fieldValueDecoder),
});

// 自动层的值（M7 A）：后台自动整理写下的意图，带写入它的操作与来源（外部源或模型的标识）。没有自动值时整个 auto 为 null。
// 有效值按 人工修正 → 自动层 → 扫描值 取。provider 按不可信文本显示。
const MAX_PROVIDER = 64; // 来源标识的字节上限（后端同样的上限）
const autoValueDecoder = d.object({
  mode: d.oneOf(["set", "null"] as const),
  value: d.optional(fieldValueDecoder),
  operation_id: d.uuid(),
  provider_kind: d.oneOf(["source", "model"] as const),
  provider: d.string({ min: 1, max: MAX_PROVIDER }),
});

const correctionFieldDecoder = d.object({
  field: d.oneOf(CORRECTABLE_FIELDS),
  scan_value: d.nullable(fieldValueDecoder),
  correction: d.nullable(correctionDecoder),
  auto: d.nullable(autoValueDecoder),
  effective_value: d.nullable(fieldValueDecoder),
  uncertain: d.boolean(),
});

const releaseManualFields = [...CORRECTABLE_FIELDS, "album_types", "release_date", "album_title", "media_type", "source_type", "country", "status", "packaging", "language", "script", "release_group_title", "first_release_date", "media_formats", "disc_ids", "artwork"] as const;
const trackManualFields = ["title", "artist", "role_credits", "track_number", "disc_number", "duration_ms", "lyrics", "isrc", "artwork", "recording_title", "works"] as const;
const credit = d.object({ role: d.string(), name: d.string(), mbid: d.optional(d.string()) });
const credits = d.array(credit, { max: d.unbounded });
const work = d.object({ title: d.string(), mbid: d.optional(d.string()), credits });
const artworkRef = d.object({ ref: d.string({ min: 1, max: d.unbounded }) });
type ManualValue = FieldValue | d.Infer<typeof artworkRef> | d.Infer<typeof credit>[] | d.Infer<typeof work>[];

function manualValueDecoder(field: string): d.Decoder<ManualValue> {
  switch (field) {
    case "year": return d.integer({ min: 1, max: 9999 });
    case "disc_number": case "duration_ms": return d.integer();
    case "genre": case "album_types": case "album_type": case "disc_ids": case "isrc": case "media_formats":
      return d.array(d.string({ max: d.unbounded }), { max: d.unbounded });
    case "role_credits": return credits;
    case "works": return d.array(work, { max: d.unbounded });
    case "artwork": return artworkRef;
    case "lyrics": return d.string({ max: 65536 });
    default: return d.string({ max: MAX_FIELD_TEXT });
  }
}

function manualFields(names: readonly string[]) {
  const fieldKey = d.oneOf(names);
  const named = d.object({ field: fieldKey });
  return d.array((raw, path) => {
    const value = manualValueDecoder(named(raw, path).field);
    const intent = { mode: d.oneOf(["set", "null"]), value: d.optional(value) };
    return d.object({
      field: fieldKey, scan_value: d.nullable(value), correction: d.nullable(d.object(intent)),
      auto: d.nullable(d.object({ ...intent, operation_id: d.uuid(), provider_kind: d.oneOf(["source", "model"]), provider: d.string({ max: MAX_PROVIDER }) })),
      effective_value: d.nullable(value), uncertain: d.boolean(),
    })(raw, path);
  }, { max: names.length });
}

export const releaseManualFieldsDecoder = manualFields(releaseManualFields);
export const trackManualFieldsDecoder = manualFields(trackManualFields);

// 现有编辑页沿用已实现的控件；新界面可直接使用完整字段解码器。
function editorFields<T>(rows: typeof releaseManualFieldsDecoder, editorNames: readonly string[], decodeField: d.Decoder<T>): d.Decoder<T[]> {
  return (input, path) => {
    const seen = new Set<string>();
    return rows(input, path).flatMap((item, index) => {
      const field = item.field === "album_types" ? "album_type" : item.field;
      if (seen.has(field)) throw new d.DecodeError(`${path}[${index}].field`, "字段重复");
      seen.add(field);
      return editorNames.includes(field) ? [{ order: editorNames.indexOf(field), value: decodeField({ ...item, field }, `${path}[${index}]`) }] : [];
    })
      // 编辑框按页面上的字段顺序排（显示名紧跟标题、日期与地区跟着年份），不按接口返回的顺序。
      .sort((a, b) => a.order - b.order)
      .map((entry) => entry.value);
  };
}

const correctionStateShape = {
  release_id: d.uuid(),
  revision: d.integer({ min: 1 }),
  fields: editorFields(releaseManualFieldsDecoder, CORRECTABLE_FIELDS, correctionFieldDecoder),
};

const correctionStateDecoder = d.object(correctionStateShape);

// 曲目字段修正（M7 I）：页面上显示的曲目字段，各自的人工修改版本号（不占发行的版本号）。曲目标题与曲目艺人必填；
// 其余字段可以明确设空。值按统一编码（曲号是文字，碟号是整数，角色署名与作品是对象数组，歌词保留换行）。
export const TRACK_CORRECTABLE_FIELDS = ["title", "artist", "track_number", "disc_number", "role_credits", "works", "lyrics"] as const;
export type TrackCorrectableField = (typeof TRACK_CORRECTABLE_FIELDS)[number];
type TrackManualRow = d.Infer<typeof trackManualFieldsDecoder>[number];
// 行已经按字段的值种类解码过（manualFields），这里只收窄字段名。
const trackCorrectionFieldDecoder: d.Decoder<TrackManualRow & { field: TrackCorrectableField }> = (input) => input as TrackManualRow & { field: TrackCorrectableField };
const trackCorrectionStateShape = {
  track_id: d.uuid(),
  release_id: d.uuid(),
  revision: d.integer({ min: 1 }),
  fields: editorFields(trackManualFieldsDecoder, TRACK_CORRECTABLE_FIELDS, trackCorrectionFieldDecoder),
};
const trackCorrectionStateDecoder = d.object(trackCorrectionStateShape);
const trackCorrectionResultDecoder = d.object({ ...trackCorrectionStateShape, operation_id: d.uuid() });
// 修正成功的响应：与读取相同的状态，加上这次操作的 ID（撤销用）。
const correctionResultDecoder = d.object({ ...correctionStateShape, operation_id: d.uuid() });

// 人工归组成功的响应：发行现在所在的组、原来的组、新的人工修改版本号与这次操作的 ID（撤销用）。
const groupChangeResultDecoder = d.object({
  release_id: d.uuid(),
  group_id: d.uuid(),
  previous_group_id: d.uuid(),
  revision: d.integer({ min: 1 }),
  operation_id: d.uuid(),
});

// 设定默认版本成功的响应：专辑、设定之后的默认版本（改回自动选择时为 null）、专辑新的人工修改版本号与这次操作的 ID（撤销用）。
const groupDefaultResultDecoder = d.object({
  group_id: d.uuid(),
  default_release_id: d.nullable(d.uuid()),
  revision: d.integer({ min: 1 }),
  operation_id: d.uuid(),
});

// 核对问题（M4 第二项）：可以标记为已核对的四类问题，与后端 backend/internal/catalog/issue_review.go 的取值一致。
export const REVIEWABLE_ISSUES = ["grouping", "missing_tracks", "source_type", "media_type", "unidentified", "correction_shelved", "artwork_unselected", "artwork_missing"] as const;
const FIELD_ISSUE_KINDS = ["uncertain", "model_rejected", "model_unverified", "plugin_unverified"] as const;
type FieldIssueKind = (typeof FIELD_ISSUE_KINDS)[number];
export type ReviewableIssue = (typeof REVIEWABLE_ISSUES)[number] | `${FieldIssueKind}:${string}`;
const issueKeyDecoder = d.string({
  max: 128,
  pattern: /^(grouping|missing_tracks|source_type|media_type|unidentified|correction_shelved|artwork_unselected|artwork_missing|(uncertain|model_rejected|model_unverified|plugin_unverified):([0-9a-f-]{36}:)?[a-z0-9_]+)$/,
}) as d.Decoder<ReviewableIssue>;

// 核对或取消核对成功的响应：发行、问题、现在是否有核对、新的人工修改版本号与这次操作的 ID（撤销用）。
const issueReviewResultDecoder = d.object({
  release_id: d.uuid(),
  issue: issueKeyDecoder,
  reviewed: d.boolean(),
  revision: d.integer({ min: 1 }),
  operation_id: d.uuid(),
});

// 问题列表与版本的问题（管理员）。上限与后端一致（backend/internal/catalog/issue_read.go）：超界的响应整体拒绝。
const MAX_ISSUE_PAGE_ITEMS = 100;
const MAX_ISSUE_CANDIDATES = 20;
const MAX_ISSUE_SOURCE_REFS = 100;
const MAX_ISSUE_SIBLINGS = 20;
const MAX_ISSUE_MISSING_TRACKS = 1000;
const MAX_ISSUE_TEXT = 500; // 值、候选、原因码与来源路径，后端按 500 字节截断

const ISSUE_STATUSES = ["open", "reviewed"] as const;
export type IssueStatus = (typeof ISSUE_STATUSES)[number];

const fieldIssueCounts = {
  fields: d.integer({ min: 0 }),
  uncertain: d.integer({ min: 0 }),
  model_rejected: d.integer({ min: 0 }),
  model_unverified: d.integer({ min: 0 }),
  plugin_unverified: d.integer({ min: 0 }),
};
// 识别不了、修正搁置是发行级的问题：每个版本每种状态最多 1。
const issueCountsDecoder = d.object({
  ...fieldIssueCounts,
  grouping: d.integer({ min: 0, max: 1 }),
  missing_tracks: d.integer({ min: 0 }),
  unidentified: d.integer({ min: 0, max: 1 }),
  correction_shelved: d.integer({ min: 0, max: 1 }),
  artwork_unselected: d.integer({ min: 0, max: 1 }),
  artwork_missing: d.integer({ min: 0, max: 1 }),
});
const issueSummaryCountsDecoder = d.object({
  all: d.integer({ min: 0 }),
  ...fieldIssueCounts,
  grouping: d.integer({ min: 0 }),
  missing_tracks: d.integer({ min: 0 }),
  unidentified: d.integer({ min: 0 }),
  correction_shelved: d.integer({ min: 0 }),
  artwork_unselected: d.integer({ min: 0 }),
  artwork_missing: d.integer({ min: 0 }),
});

// 插件资料未核对的条目才有：是哪个插件给的（名称是插件作者写的不可信文本）。列表与详情共用。
const issuePluginDecoder = d.object({ source: d.string({ min: 1, max: 100 }), source_name: d.string({ max: 200 }), external_id: d.string({ max: 128 }) });

// 列表的一行：版本摘要（attention_count 等于 open 三项之和）、所在的组、版本说明，以及待处理与已核对的数目；
// summary 是筛选项上的数字，不随类别筛选与分页变化。
const issueListItemDecoder = d.object({
  issues: d.array(d.object({
    kind: d.string(), issue: d.string(), field: d.string(), track_id: d.nullable(d.uuid()), track_title: d.nullable(d.string()),
    reviewed: d.boolean(), shown_value: fieldJSONDecoder, candidates: d.nullable(d.array(fieldJSONDecoder, { max: d.unbounded })),
    reason: d.nullable(d.string()), basis: d.record(fieldJSONDecoder), plugin: d.optional(issuePluginDecoder),
  }), { max: d.unbounded }),
  release: releaseSummaryDecoder,
  group_id: d.uuid(),
  edition: d.nullable(d.string()),
  open: issueCountsDecoder,
  reviewed: issueCountsDecoder,
});
const issuePageDecoder = d.object({
  items: d.array(issueListItemDecoder, { max: MAX_ISSUE_PAGE_ITEMS }),
  summary: d.object({ open: issueSummaryCountsDecoder, reviewed: issueSummaryCountsDecoder, processing: d.optional(d.integer({ min: 0 })) }),
  pagination: d.object({
    page: d.integer({ min: 1 }),
    page_size: d.integer({ min: 1, max: MAX_ISSUE_PAGE_ITEMS }),
    total: d.integer({ min: 0 }),
  }),
});

/**
 * 处理者：人（带用户，查看者本人显示“你”）、管家、程序或模型（带模型名）。
 * 由操作的来源推出：网页是人，对话与 MCP 是管家，整理流程里模型修正是模型、其余是程序。待处理页、外部识别与核对共用。
 */
export const handledByDecoder = d.object({
  kind: d.oneOf(["user", "steward", "program", "model"] as const),
  user: d.nullable(d.object({ id: d.uuid(), username: d.string({ max: 200 }) })),
  model: d.nullable(d.string({ max: 200 })),
});
export type HandledByDTO = d.Infer<typeof handledByDecoder>;

// 核对状态：设下它的操作、时间、核对人（用户已不存在时用户名为空串）与处理者（人、管家）。
const issueReviewDecoder = d.object({
  operation_id: d.uuid(),
  reviewed_at: d.timestamp(),
  reviewer: d.object({ id: d.uuid(), username: d.string({ max: 200 }) }),
  by: handledByDecoder,
});
// 依据令牌：问题依据的 SHA-256，核对时原样带回。
const basisDecoder = d.string({ min: 64, max: 64 });
const issueTextDecoder = d.string({ max: MAX_ISSUE_TEXT });

// 每个字段条目带独立核对键，曲目字段同时给出曲目编号。
const fieldIssueDecoder = d.object({
  plugin: d.optional(issuePluginDecoder),
  shown_value: d.optional(fieldJSONDecoder),
  evidence: d.optional(d.record(fieldJSONDecoder)),
  kind: d.optional(d.oneOf(FIELD_ISSUE_KINDS)),
  track_id: d.optional(d.nullable(d.uuid())),
  track_title: d.nullable(d.string()),
  disc: d.nullable(d.integer({ min: 0 })),
  position: d.nullable(d.integer({ min: 0 })),
  issue: d.optional(issueKeyDecoder),
  field: d.string({ min: 1, max: 64 }),
  value: d.nullable(issueTextDecoder),
  reason_code: d.nullable(issueTextDecoder),
  candidates: d.array(issueTextDecoder, { max: MAX_ISSUE_CANDIDATES }),
  candidate_track_counts: d.nullable(d.array(d.integer({ min: 0 }), { max: MAX_ISSUE_CANDIDATES })),
  reviewable: d.boolean(),
  basis: d.nullable(basisDecoder),
  status: d.oneOf(ISSUE_STATUSES),
  review: d.nullable(issueReviewDecoder),
});
const groupingIssueDecoder = d.object({
  reason_codes: d.array(issueTextDecoder, { max: MAX_ISSUE_CANDIDATES }),
  source_refs: d.array(issueTextDecoder, { max: MAX_ISSUE_SOURCE_REFS }),
  truncated: d.boolean(),
  siblings: d.array(d.object({ release_id: d.uuid(), group_id: d.uuid(), title: d.string() }), { max: MAX_ISSUE_SIBLINGS }),
  basis: basisDecoder,
  status: d.oneOf(ISSUE_STATUSES),
  review: d.nullable(issueReviewDecoder),
});
const missingTrackDecoder = d.object({
  id: d.uuid(),
  title: d.string(),
  medium_position: d.integer({ min: 0 }),
  position: d.integer({ min: 0 }),
  source: issueTextDecoder,
  last_seen_at: d.timestamp(),
  reviewed: d.boolean(),
});
const missingTracksIssueDecoder = d.object({
  count: d.integer({ min: 1 }),
  tracks: d.array(missingTrackDecoder, { min: 1, max: MAX_ISSUE_MISSING_TRACKS }),
  truncated: d.boolean(),
  basis: basisDecoder,
  status: d.oneOf(ISSUE_STATUSES),
  review: d.nullable(issueReviewDecoder),
});

// 识别不了：匹配程序没能从本地资料认出这张专辑（mode、method 是后端的原始值）。
const unidentifiedIssueDecoder = d.object({
  mode: d.string({ max: 64 }),
  method: d.string({ max: 64 }),
  basis: basisDecoder,
  status: d.oneOf(ISSUE_STATUSES),
  review: d.nullable(issueReviewDecoder),
});
// 修正搁置：模型修正几次都没成功的目录（一个版本可能跨几个目录）；last_error 是错误码，模型可能为空。
const correctionShelvedIssueDecoder = d.object({
  scopes: d.array(
    d.object({ directory_key: issueTextDecoder, last_error: d.nullable(d.string({ max: 200 })), attempts: d.integer({ min: 0 }), model: d.nullable(d.string({ max: 200 })) }),
    { min: 1, max: 100 },
  ),
  basis: basisDecoder,
  status: d.oneOf(ISSUE_STATUSES),
  review: d.nullable(issueReviewDecoder),
});

// 缺封面：有附图却没选出封面（列出附图的相对路径与尺寸），或没有附图、外部来源也没补上（列出已有的外部对应）。
const MAX_ARTWORK_ATTACHMENTS = 200;
const artworkUnselectedIssueDecoder = d.object({
  attachments: d.array(d.object({ path: issueTextDecoder, width: d.integer({ min: 1 }), height: d.integer({ min: 1 }) }), { min: 1, max: MAX_ARTWORK_ATTACHMENTS }),
  basis: basisDecoder,
  status: d.oneOf(ISSUE_STATUSES),
  reason: d.nullable(d.string({ max: 1000 })),
  review: d.nullable(issueReviewDecoder),
});
const artworkMissingIssueDecoder = d.object({
  links: d.array(d.object({ source: d.string({ min: 1, max: 100 }), external_id: d.string({ min: 1, max: 128 }) }), { max: 100 }),
  basis: basisDecoder,
  status: d.oneOf(ISSUE_STATUSES),
  reason: d.nullable(d.string({ max: 1000 })),
  review: d.nullable(issueReviewDecoder),
});

// 一个版本的全部问题：release 是版本摘要（页面的标题与“需要关注”），edition 是版本说明；
// status 为 open 而 review 不为 null，就是“核对之后情况变了”。
const releaseIssuesDecoder = d.object({
  release_id: d.uuid(),
  group_id: d.uuid(),
  revision: d.integer({ min: 1 }),
  release: releaseSummaryDecoder,
  edition: d.nullable(d.string()),
  fields: d.array(fieldIssueDecoder, { max: Number.MAX_SAFE_INTEGER }),
  grouping: d.nullable(groupingIssueDecoder),
  missing_tracks: d.nullable(missingTracksIssueDecoder),
  unidentified: d.nullable(unidentifiedIssueDecoder),
  correction_shelved: d.nullable(correctionShelvedIssueDecoder),
  artwork_unselected: d.nullable(artworkUnselectedIssueDecoder),
  artwork_missing: d.nullable(artworkMissingIssueDecoder),
});

// 发行的图片附件（管理员，更换封面用）：revision 是发行的人工修改版本号；manual_ref 是当前手动封面（没有为 null），
// 手动封面来自附图时 manual_path 是那张附图的相对路径。缩略图地址是同源的库根图片接口。
const releaseAttachmentsDecoder = d.object({
  release_id: d.uuid(),
  revision: d.integer({ min: 1 }),
  manual_ref: d.nullable(d.string({ min: 1, max: 200 })),
  manual_path: d.nullable(d.string({ min: 1, max: 4096 })),
  items: d.array(
    d.object({ root_id: d.uuid(), path: d.string({ min: 1, max: 4096 }), width: d.integer({ min: 1 }), height: d.integer({ min: 1 }), thumbnail_url: d.string({ min: 1, max: 8192 }) }),
    { max: MAX_ARTWORK_ATTACHMENTS },
  ),
});
// 保存或标记版本介绍的结果：这次操作（撤销用）与发行新的版本号。
const releaseDescriptionResultDecoder = d.object({
  operation_id: d.uuid(),
  release_id: d.uuid(),
  revision: d.integer({ min: 1 }),
});
// 设封面、上传或恢复自动的结果：新的版本号、这次操作（撤销用）、手动封面与现在显示的封面（恢复自动后可能没有）。
const releaseArtworkResultDecoder = d.object({
  release_id: d.uuid(),
  revision: d.integer({ min: 1 }),
  operation_id: d.uuid(),
  manual_ref: d.nullable(d.string({ min: 1, max: 200 })),
  artwork: d.nullable(d.object({ resource_id: d.string({ min: 1, max: 200 }), mime: d.string({ min: 1, max: 100 }), width: d.integer({ min: 1 }), height: d.integer({ min: 1 }) })),
});
// 外部来源正封面的预览（只读，管家用）：原图尺寸与缩小后的图片。
const externalCoverDecoder = d.object({
  width: d.integer({ min: 1 }),
  height: d.integer({ min: 1 }),
  mime: d.string({ min: 1, max: 100 }),
  preview: d.string({ min: 1, max: Number.MAX_SAFE_INTEGER }),
});

// 操作记录（管理员）。type 是记录自己的类型；changes.kind 是前后状态按哪种类型解释（撤销记录与它所撤销的操作同类型）。
// 目标是发行的记录给 release、album 为 null，目标是专辑的记录反过来；目标已不存在时对应的一项也是 null；
// 撤销记录与被撤销的记录互相指向（reverts、reverted_by）。
const MAX_OPERATION_PAGE_ITEMS = 100;
const OPERATION_TYPES = [
  "release_correction",
  "release_group_change",
  "release_group_default",
  "release_issue_review",
  "release_claim",
  "release_merge",
  "release_auto_merge",
  "local_model_grouping",
  "release_auto_correction",
  "release_external_artwork",
  "track_external_lyrics",
  "external_link",
  "track_correction",
  "track_auto_correction",
  "revert",
  "artist_merge",
  "artist_split",
  "artist_rename",
  "artist_alias_add",
  "artist_alias_remove",
  "artist_candidate_ignore",
  "artist_external_artwork",
  "artist_external_bio",
  "release_external_description",
  "release_manual_description",
  "model_correction",
  "model_correction_withdrawal",
  "curation_match_dismissal",
  "verification_decision",
] as const;
export type OperationType = (typeof OPERATION_TYPES)[number];

const operationActorDecoder = d.object({ id: d.uuid(), username: d.string({ max: 200 }) });
const operationReleaseDecoder = d.object({ id: d.uuid(), title: d.string(), group_id: d.uuid(), visible: d.boolean() });
const operationAlbumDecoder = d.object({ id: d.uuid(), title: d.string(), visible: d.boolean() });
// 目标是艺人的记录（M5 ⑤）：艺人现在的名字；已经合并进别的艺人时 redirect_artist_id 是现在的艺人，没有可显示的曲目时 visible 为 false。
const operationArtistDecoder = d.object({ id: d.uuid(), name: d.string(), visible: d.boolean(), redirect_artist_id: d.nullable(d.uuid()) });

// 修改记录里的字段与值：字段是统一字段名（人工能改的发行与曲目字段、外部资料补上的全部字段），值按统一编码原样记录（任意 JSON）。
// 新字段不会让操作记录读不出来；显示时字段名与值由 labels 与 catalog 的格式化给出，不认识的原样显示。
const historyFieldDecoder = d.string({ min: 1, max: 64 });
const historyValueDecoder = fieldJSONDecoder;
const historyIntentDecoder = d.object({ mode: d.oneOf(["set", "null"] as const), value: d.optional(historyValueDecoder) });
const fieldStateDecoder = d.object({ correction: d.nullable(historyIntentDecoder), effective: d.nullable(historyValueDecoder) });
const correctionChangesDecoder = d.object({
  kind: d.literal("release_correction"),
  fields: d.array(d.object({ field: historyFieldDecoder, before: fieldStateDecoder, after: fieldStateDecoder }), { max: d.unbounded }),
});
// 自动整理写入发行字段（M7 A）：前后是自动层的意图（没有自动值为 null）与当时的有效值。有效值按层序得出，自动值被排在前面的值盖住时不变。
// auto 另带写入这个值的操作：撤销恢复的是前态的值与它原来的写入者。
// 整理链 F 起另带写入方级别（4 程序依据外部源 … 1 模型从本地文字整理）与写入时依据的扫描值；升级前写入的没有这两项。
const writerLevelDecoder = d.optional(d.integer({ min: 1, max: 4 }));
const ownedAutoDecoder = d.object({
  mode: d.oneOf(["set", "null"] as const),
  value: d.optional(historyValueDecoder),
  operation_id: d.uuid(),
  writer_level: writerLevelDecoder,
  scan_basis: d.optional(d.nullable(historyValueDecoder)),
});
const autoFieldStateDecoder = d.object({ auto: d.nullable(ownedAutoDecoder), effective: d.nullable(historyValueDecoder) });
const autoCorrectionChangesDecoder = d.object({
  kind: d.literal("release_auto_correction"),
  fields: d.array(d.object({ field: historyFieldDecoder, before: autoFieldStateDecoder, after: autoFieldStateDecoder }), { max: d.unbounded }),
});
// 曲目字段的人工修正与自动补全（M7 I）：形状同发行的两种，另带曲目（当前的有效标题）。
const trackRefDecoder = d.object({ id: d.uuid(), title: d.string() });
const trackCorrectionChangesDecoder = d.object({
  kind: d.literal("track_correction"),
  track: trackRefDecoder,
  fields: d.array(d.object({ field: historyFieldDecoder, before: fieldStateDecoder, after: fieldStateDecoder }), { max: d.unbounded }),
});
const trackAutoCorrectionChangesDecoder = d.object({
  kind: d.literal("track_auto_correction"),
  track: trackRefDecoder,
  fields: d.array(d.object({ field: historyFieldDecoder, before: autoFieldStateDecoder, after: autoFieldStateDecoder }), { max: d.unbounded }),
});
// 自动值作废（整理链 F）：自动值依据的扫描值变了（例如标签改了），自动值退出有效值。记录沿用自动修正的操作类型，
// 前后两侧另带当时的扫描值；撤销作废恢复原来的自动值。
const invalidationFieldStateDecoder = d.object({ auto: d.nullable(ownedAutoDecoder), effective: d.nullable(historyValueDecoder), scan_value: d.nullable(historyValueDecoder) });
const autoInvalidationChangesDecoder = d.object({
  kind: d.literal("release_auto_invalidation"),
  fields: d.array(d.object({ field: historyFieldDecoder, before: invalidationFieldStateDecoder, after: invalidationFieldStateDecoder }), { max: d.unbounded }),
});
const trackAutoInvalidationChangesDecoder = d.object({
  kind: d.literal("track_auto_invalidation"),
  track: trackRefDecoder,
  fields: d.array(d.object({ field: historyFieldDecoder, before: invalidationFieldStateDecoder, after: invalidationFieldStateDecoder }), { max: d.unbounded }),
});
// 自动整理补的外部封面与外部歌词（M7 B2）：本地没有时才写入，一个发行一张、一首曲目一份；撤销就是去掉它。
// 来源是外部源的标识，外部编号按不可信文本显示。封面的 resource_id 在撤销之后可能已经读不到图片。
const externalArtworkChangesDecoder = d.object({
  kind: d.literal("release_external_artwork"),
  source: d.string({ min: 1, max: MAX_PROVIDER }),
  external_id: d.string({ min: 1, max: 128 }),
  artwork: d.object({
    resource_id: d.string({ min: 1, max: 255 }),
    mime: d.string({ min: 1, max: 100 }),
    width: d.integer({ min: 1, max: 100_000 }),
    height: d.integer({ min: 1, max: 100_000 }),
  }),
});
// 自动整理补的艺人图片与简介（M8）：艺人没有时才写入，每位艺人一张图、一段简介；撤销就是去掉它。
const artistExternalArtworkChangesDecoder = d.object({
  kind: d.literal("artist_external_artwork"),
  source: d.string({ min: 1, max: MAX_PROVIDER }),
  external_id: d.string({ min: 1, max: 512 }),
  artwork: d.object({
    resource_id: d.string({ min: 1, max: 255 }),
    mime: d.string({ min: 1, max: 100 }),
    width: d.integer({ min: 1, max: 100_000 }),
    height: d.integer({ min: 1, max: 100_000 }),
  }),
});
const artistExternalBioChangesDecoder = d.object({
  kind: d.literal("artist_external_bio"),
  source: d.string({ min: 1, max: MAX_PROVIDER }),
  external_id: d.string({ min: 1, max: 512 }),
  lang: d.oneOf(["zh", "en"] as const),
  length: d.integer({ min: 1, max: 4000 }),
});
// 版本介绍：自动补全的带来源、外部编号与正文（撤销记录带被撤销的那一份）；管理员的带前后快照，没有时为 null（删除、首次填写）。
const releaseExternalDescriptionChangesDecoder = d.object({
  kind: d.literal("release_external_description"),
  source: d.string({ min: 1, max: MAX_PROVIDER }),
  external_id: d.string({ min: 1, max: 2048 }),
  text: mediaTextDecoder,
  lang: d.oneOf(["zh", "en"] as const),
});
const manualDescriptionSnapshotDecoder = d.nullable(d.object({ text: mediaTextDecoder, lang: d.oneOf(["zh", "en"] as const), operation_id: d.uuid() }));
const releaseManualDescriptionChangesDecoder = d.object({
  kind: d.literal("release_manual_description"),
  before: manualDescriptionSnapshotDecoder,
  after: manualDescriptionSnapshotDecoder,
});
const externalLyricsChangesDecoder = d.object({
  kind: d.literal("track_external_lyrics"),
  source: d.string({ min: 1, max: MAX_PROVIDER }),
  external_id: d.string({ min: 1, max: 128 }),
  track: d.object({ id: d.uuid(), title: d.string() }),
  lyrics_kind: d.oneOf(["synced", "plain"] as const),
  lines: d.integer({ min: 1, max: 2000 }),
});
// 自动整理建立的外部对应（M7 C）：一次匹配是一条记录，含发行、配对上的曲目与必要时它所在的专辑；external 是外部发行的展示信息，按不可信文本显示。
// 撤销记录带的是被撤销的那一条的内容（撤销就是去掉这些对应）。
const externalLinkChangesDecoder = d.object({
  kind: d.literal("external_link"),
  source: d.string({ min: 1, max: MAX_PROVIDER }),
  method: d.string({ min: 1, max: 32 }),
  confidence: d.string({ min: 1, max: 32 }),
  external: d.object({ title: d.string(), artist: d.string(), date: d.string(), country: d.string() }),
  links: d.array(
    d.object({
      // 艺人对应（M7 G）：程序层在匹配上的发行里把本地艺人对上外部艺人。
      // 发行组级对应（整理链 C）：只认定到外部专辑这一层，object_id 是这张本地发行。
      object_type: d.oneOf(["release", "release_group", "release_group_match", "track", "artist"] as const),
      object_id: d.uuid(),
      external_id: d.string({ min: 1, max: 128 }),
      external_group_id: d.optional(d.string({ min: 1, max: 128 })),
    }),
    { min: 1, max: 1000 },
  ),
});
const groupSnapshotDecoder = d.object({ group_id: d.uuid(), group_title: d.string() });
const groupChangesDecoder = d.object({ kind: d.literal("release_group_change"), from: groupSnapshotDecoder, to: groupSnapshotDecoder });

// 设定默认版本：前后的专辑状态是当时的专辑标题与已存的默认版本（null 是自动选择；快照取当时的标题、年份与版本说明，
// 版本之后改名或变得不可见，记录仍能读）。
const defaultVersionDecoder = d.object({
  release_id: d.uuid(),
  title: d.string(),
  year: d.nullable(d.integer({ min: 1, max: 9999 })),
  edition: d.nullable(d.string()),
});
const defaultStateDecoder = d.object({ group_title: d.string(), default: d.nullable(defaultVersionDecoder) });
const defaultChangesDecoder = d.object({ kind: d.literal("release_group_default"), from: defaultStateDecoder, to: defaultStateDecoder });

// 核对问题：前后是否有核对；缺失曲目的核对另给依据里的曲目数（其余为 null）。
const issueReviewStateDecoder = d.object({ reviewed: d.boolean(), track_count: d.nullable(d.integer({ min: 0 })) });
const issueReviewChangesDecoder = d.object({
  kind: d.literal("release_issue_review"),
  issue: issueKeyDecoder,
  from: issueReviewStateDecoder,
  to: issueReviewStateDecoder,
});

// 认领里的核对键：对象级问题（含只属于旧版本文件的识别不了、修正搁置），以及字段级的“种类:字段”或“种类:曲目编号:字段”
// （含历史上的 model_external_mismatch 与 model_rejected:model_output）。
const claimIssueDecoder = d.string({
  max: 128,
  pattern: /^(grouping|missing_tracks|source_type|media_type|unidentified|correction_shelved|artwork_unselected|artwork_missing|(uncertain|model_rejected|model_unverified|plugin_unverified|model_external_mismatch):([0-9a-f-]{36}:)?[a-z0-9_]+)$/,
}) as d.Decoder<ReviewableIssue>; // 历史核对里的 model_external_mismatch 键在类型上按字段级键处理
// 认领迁移的发行修正可以是编辑发行信息里的任何字段（含外部资料补上的那些，如 album_types、status）。
const claimReleaseField = d.oneOf(releaseManualFields);
const MAX_CLAIM_FIELDS = releaseManualFields.length;
// 新四类的数目非零才返回（缺键即零）；match_dismissals 只在 skipped 里出现。reviews 返回来源键。
const claimCountsShape = {
  track_corrections: d.optional(d.integer({ min: 1 })),
  links: d.optional(d.integer({ min: 1 })),
  suppressions: d.optional(d.integer({ min: 1 })),
  match_dismissals: d.optional(d.integer({ min: 1 })),
};
// 认领（M4 第三项）：改动摘要写明来源（已不可见的旧版本）、迁移了什么与保留了什么；撤销记录只带来源，没有 moved 与 skipped。
// defaults 是接任默认版本的专辑数（改回自动选择的不算）。
const claimSummaryDecoder = d.object({
  corrections: d.array(d.oneOf(releaseManualFields), { max: releaseManualFields.length }),
  album: d.boolean(),
  defaults: d.integer({ min: 0 }),
  reviews: d.array(claimIssueDecoder, { max: d.unbounded }),
  ...claimCountsShape,
});
const claimChangesDecoder = d.object({
  kind: d.literal("release_claim"),
  source: d.object({ id: d.uuid(), title: d.string(), visible: d.boolean() }),
  // 认领之前新版本所在的组：从记录撤销认领时页面跟着新版本回到那里；撤销记录没有它。
  previous_group_id: d.optional(d.uuid()),
  moved: d.optional(claimSummaryDecoder),
  skipped: d.optional(claimSummaryDecoder),
});

// 发行整张并入（M7 H）：来源是被并入的发行（当时的标题），medium_count 是并进来的碟数；人工与自动整理的形状相同。
// 撤销记录带同样的内容（撤销就是把这些碟还给来源）。
const mergeChangesShape = { source: d.object({ id: d.uuid(), title: d.string() }), medium_count: d.integer({ min: 0 }) };
const releaseMergeChangesDecoder = d.object({ kind: d.literal("release_merge"), ...mergeChangesShape });
const releaseAutoMergeChangesDecoder = d.object({ kind: d.literal("release_auto_merge"), ...mergeChangesShape });
// 模型归组（本地辅助，ADR 0009 第 6.2 节）：一次答复把一个目录里的文件归成几张专辑并定碟号、曲号。album 是这次答复里的专辑序号标签，
// 只用来分组；path 是根内相对路径。previous 是写入前由模型归组的分配（原来按扫描规则归组时为 null）；撤销记录两者互换。
// file 是来源文件（CUE 虚拟轨时是父音频），size 与 modified（微秒）是核对时的文件状态，root_id 是所在的曲库目录。
const localGroupingAssignmentDecoder = d.object({
  album: d.string({ min: 1, max: 200 }),
  disc: d.integer({ min: 1 }),
  track: d.integer({ min: 1 }),
  path: d.string({ min: 1, max: 4096 }),
  file: d.string({ min: 1, max: 4096 }),
  root_id: d.uuid(),
  size: d.integer({ min: 0 }),
  modified: d.integer(),
});
const localModelGroupingChangesDecoder = d.object({
  kind: d.literal("local_model_grouping"),
  assignments: d.nullable(d.array(localGroupingAssignmentDecoder, { max: d.unbounded })),
  previous: d.nullable(d.array(localGroupingAssignmentDecoder, { max: d.unbounded })),
});

// 模型修正（ADR 0010 第 3 节）：一个目录范围的一次修正，fields 是这次写入、当前仍未撤回的字段数；可以整条撤销。
// 按发行撤回其中一张时另记一条 model_correction_withdrawal（它自己不能再撤销）。
const modelCorrectionChangesDecoder = d.object({ kind: d.literal("model_correction"), fields: d.integer({ min: 0 }) });
const modelCorrectionWithdrawalChangesDecoder = d.object({ kind: d.literal("model_correction_withdrawal") });
// 外部匹配冲突确认不对应：来源、当时的候选快照与理由（不可信文本）；撤销记录带的是被撤销的那一条的内容。
const matchDismissalChangesDecoder = d.object({
  kind: d.literal("curation_match_dismissal"),
  source: d.string({ min: 1, max: MAX_PROVIDER }),
  snapshot_id: d.uuid(),
  reason: d.string({ max: 4000 }),
});
// 身份核对的结论：same 沿用关联或合并自己的记录，这里只有 different（记为不同）和 keep（保持现状）；理由是不可信文本。
const verificationDecisionChangesDecoder = d.object({
  kind: d.literal("verification_decision"),
  verdict: d.oneOf(["different", "keep"] as const),
  reason: d.string({ max: 4000 }),
});

// 艺人的治理（M5 ⑤，都不能撤销：合并的反向是拆开，改名的反向是再改名）。名字是当时的快照。
const artistSnapshotDecoder = d.object({ id: d.uuid(), name: d.string() });
const artistScopeCounts = { name_count: d.integer({ min: 0 }), release_count: d.integer({ min: 0 }), track_count: d.integer({ min: 0 }) };
const artistMergeChangesDecoder = d.object({ kind: d.literal("artist_merge"), source: artistSnapshotDecoder, target: artistSnapshotDecoder, ...artistScopeCounts });
const artistSplitChangesDecoder = d.object({
  kind: d.literal("artist_split"),
  mode: d.oneOf(["aliases", "albums"]),
  source: artistSnapshotDecoder,
  target: artistSnapshotDecoder,
  ...artistScopeCounts,
});
const artistNameStateDecoder = d.object({ name: d.string(), source: d.oneOf(["auto", "manual"]) });
const artistRenameChangesDecoder = d.object({ kind: d.literal("artist_rename"), from: artistNameStateDecoder, to: artistNameStateDecoder });
const artistIgnoreChangesDecoder = d.object({ kind: d.literal("artist_candidate_ignore"), other_artist: artistSnapshotDecoder, ignored: d.boolean() });
// 手动别名的增删：name 是那个别名（可以撤销；撤销记录带被撤销的那一条）。
const artistAliasAddChangesDecoder = d.object({ kind: d.literal("artist_alias_add"), name: d.string() });
const artistAliasRemoveChangesDecoder = d.object({ kind: d.literal("artist_alias_remove"), name: d.string() });

type OperationChanges =
  | d.Infer<typeof artistMergeChangesDecoder>
  | d.Infer<typeof artistSplitChangesDecoder>
  | d.Infer<typeof artistRenameChangesDecoder>
  | d.Infer<typeof artistAliasAddChangesDecoder>
  | d.Infer<typeof artistAliasRemoveChangesDecoder>
  | d.Infer<typeof artistIgnoreChangesDecoder>
  | d.Infer<typeof correctionChangesDecoder>
  | d.Infer<typeof autoCorrectionChangesDecoder>
  | d.Infer<typeof trackCorrectionChangesDecoder>
  | d.Infer<typeof trackAutoCorrectionChangesDecoder>
  | d.Infer<typeof externalArtworkChangesDecoder>
  | d.Infer<typeof externalLyricsChangesDecoder>
  | d.Infer<typeof artistExternalArtworkChangesDecoder>
  | d.Infer<typeof artistExternalBioChangesDecoder>
  | d.Infer<typeof releaseExternalDescriptionChangesDecoder>
  | d.Infer<typeof releaseManualDescriptionChangesDecoder>
  | d.Infer<typeof externalLinkChangesDecoder>
  | d.Infer<typeof groupChangesDecoder>
  | d.Infer<typeof defaultChangesDecoder>
  | d.Infer<typeof issueReviewChangesDecoder>
  | d.Infer<typeof claimChangesDecoder>
  | d.Infer<typeof releaseMergeChangesDecoder>
  | d.Infer<typeof releaseAutoMergeChangesDecoder>
  | d.Infer<typeof localModelGroupingChangesDecoder>
  | d.Infer<typeof autoInvalidationChangesDecoder>
  | d.Infer<typeof trackAutoInvalidationChangesDecoder>
  | d.Infer<typeof modelCorrectionChangesDecoder>
  | d.Infer<typeof modelCorrectionWithdrawalChangesDecoder>
  | d.Infer<typeof matchDismissalChangesDecoder>
  | d.Infer<typeof verificationDecisionChangesDecoder>;
// 按 kind 选择解码器；未知的 kind 整体拒绝（后端新增操作类型时，样本契约测试先失败，在这里补上才算确认前端已经知道）。
const operationChangesDecoder: d.Decoder<OperationChanges> = (input, path) => {
  const kind = typeof input === "object" && input !== null && "kind" in input ? input.kind : undefined;
  if (kind === "release_correction") return correctionChangesDecoder(input, path);
  if (kind === "release_auto_correction") return autoCorrectionChangesDecoder(input, path);
  if (kind === "track_correction") return trackCorrectionChangesDecoder(input, path);
  if (kind === "track_auto_correction") return trackAutoCorrectionChangesDecoder(input, path);
  if (kind === "release_auto_invalidation") return autoInvalidationChangesDecoder(input, path);
  if (kind === "track_auto_invalidation") return trackAutoInvalidationChangesDecoder(input, path);
  if (kind === "release_external_artwork") return externalArtworkChangesDecoder(input, path);
  if (kind === "track_external_lyrics") return externalLyricsChangesDecoder(input, path);
  if (kind === "artist_external_artwork") return artistExternalArtworkChangesDecoder(input, path);
  if (kind === "artist_external_bio") return artistExternalBioChangesDecoder(input, path);
  if (kind === "release_external_description") return releaseExternalDescriptionChangesDecoder(input, path);
  if (kind === "release_manual_description") return releaseManualDescriptionChangesDecoder(input, path);
  if (kind === "external_link") return externalLinkChangesDecoder(input, path);
  if (kind === "release_group_change") return groupChangesDecoder(input, path);
  if (kind === "release_group_default") return defaultChangesDecoder(input, path);
  if (kind === "release_issue_review") return issueReviewChangesDecoder(input, path);
  if (kind === "release_claim") return claimChangesDecoder(input, path);
  if (kind === "release_merge") return releaseMergeChangesDecoder(input, path);
  if (kind === "release_auto_merge") return releaseAutoMergeChangesDecoder(input, path);
  if (kind === "local_model_grouping") return localModelGroupingChangesDecoder(input, path);
  if (kind === "artist_merge") return artistMergeChangesDecoder(input, path);
  if (kind === "artist_split") return artistSplitChangesDecoder(input, path);
  if (kind === "artist_rename") return artistRenameChangesDecoder(input, path);
  if (kind === "artist_alias_add") return artistAliasAddChangesDecoder(input, path);
  if (kind === "artist_alias_remove") return artistAliasRemoveChangesDecoder(input, path);
  if (kind === "artist_candidate_ignore") return artistIgnoreChangesDecoder(input, path);
  if (kind === "model_correction") return modelCorrectionChangesDecoder(input, path);
  if (kind === "model_correction_withdrawal") return modelCorrectionWithdrawalChangesDecoder(input, path);
  if (kind === "curation_match_dismissal") return matchDismissalChangesDecoder(input, path);
  if (kind === "verification_decision") return verificationDecisionChangesDecoder(input, path);
  throw new d.DecodeError(`${path}.kind`, "不是已知的操作类型");
};

// 操作的来源（M6 C6）：经管家对话（确认方案后执行时带 plan_id，直接执行时没有）或 MCP 令牌；页面上的操作没有来源（null 或省略）。
// C7：Steward 模式下审查批准后执行的项另带 review_id 与该项的审查结论 review_decision。
// M7 A：后台自动整理的操作来源是 curation，带来源的种类（外部源或模型）、标识与依据的摘要；标识与依据按不可信文本显示。
// web：页面上的外部编号点名（与管家共用写入，须带来源），显示上与没有来源的页面操作相同。
const operationOriginDecoder = d.object({
  source: d.oneOf(["chat", "mcp", "curation", "web"] as const),
  provider_kind: d.optional(d.nullable(d.oneOf(["source", "model"] as const))),
  provider: d.optional(d.nullable(d.string({ max: MAX_PROVIDER }))),
  basis: d.optional(d.nullable(d.string({ max: 500 }))),
  plan_id: d.optional(d.nullable(d.uuid())),
  mode: d.optional(d.nullable(d.string())),
  review_id: d.optional(d.nullable(d.uuid())),
  review_decision: d.optional(d.nullable(d.string())),
});

const operationItemDecoder = d.object({
  id: d.uuid(),
  origin: d.optional(d.nullable(operationOriginDecoder)),
  // 自动整理的批次（M7 A）；不属于任何批次的操作是 null。
  batch_id: d.optional(d.nullable(d.uuid())),
  type: d.oneOf(OPERATION_TYPES),
  created_at: d.timestamp(),
  actor: operationActorDecoder,
  release: d.nullable(operationReleaseDecoder),
  album: d.nullable(operationAlbumDecoder),
  artist: d.nullable(operationArtistDecoder),
  changes: d.nullable(operationChangesDecoder),
  reverts: d.nullable(d.uuid()),
  reverted_by: d.nullable(d.uuid()),
  revertible: d.boolean(),
});

const operationPageDecoder = d.object({
  items: d.array(operationItemDecoder, { max: MAX_OPERATION_PAGE_ITEMS }),
  pagination: d.object({
    page: d.integer({ min: 1 }),
    page_size: d.integer({ min: 1, max: MAX_OPERATION_PAGE_ITEMS }),
    total: d.integer({ min: 0 }),
  }),
});

// 专辑详情的修改记录按批合并（GET /operations/groups）：同一批的记录一组，没有批号的各自一组；field_summary 按字段汇总条数，
// shown_count 是写入后页面确实显示新值的条数；组里只有一条时 item 是这条记录（走单条撤销），多条时为 null（整批撤销）。
const MAX_OPERATION_GROUPS = 50;
const operationGroupDecoder = d.object({
  batch_id: d.nullable(d.uuid()),
  release_id: d.optional(d.nullable(d.uuid())),
  created_at: d.timestamp(),
  earliest_at: d.timestamp(),
  actor: operationActorDecoder,
  origin: d.nullable(operationOriginDecoder),
  type: d.oneOf([...OPERATION_TYPES, "mixed"] as const),
  count: d.integer({ min: 1 }),
  // 组内各操作类型与条数（条数多的在前）：一批里常混着几种，标题据此写。
  types: d.optional(d.array(d.object({ type: d.oneOf(OPERATION_TYPES), count: d.integer({ min: 1 }) }), { max: 64 })),
  field_summary: d.array(d.object({ field: d.string({ min: 1, max: 64 }), target: d.oneOf(["release", "track"] as const), count: d.integer({ min: 0 }), shown_count: d.integer({ min: 0 }) }), { max: 200 }),
  revertable: d.boolean(),
  not_revertible_reason: d.nullable(d.string({ max: 200 })),
  item: d.optional(d.nullable(operationItemDecoder)),
});
const operationGroupPageDecoder = d.object({ items: d.array(operationGroupDecoder, { max: MAX_OPERATION_GROUPS }), total: d.integer({ min: 0 }) });
// 按批撤销（专辑详情里“撤销这批”）：这一段撤了几条、跳过哪些（之后又被改过等）、下一段的游标。
const batchRevertDecoder = d.object({
  reverted: d.integer({ min: 0 }),
  skipped: d.array(d.object({ operation_id: d.uuid(), code: d.string({ min: 1, max: 100 }) }), { max: 1000 }),
  next_cursor: d.nullable(d.string({ max: 500 })),
});

// 撤销成功的响应：新的撤销记录、被撤销的记录、目标（发行或专辑）与目标新的人工修改版本号。
const revertResultDecoder = d.object({
  operation_id: d.uuid(),
  reverts_operation_id: d.uuid(),
  target_type: d.oneOf(["release", "release_group", "artist"] as const),
  target_id: d.uuid(),
  revision: d.integer({ min: 1 }),
});

// 发行整张并入的预览（M7 H，管理员）：并入后目标的全部碟（含并进来的，position_after 是并入后的碟号）、合并期间不显示的来源上的内容、
// 会转到目标专辑的专辑收藏数，以及提交时要带回的令牌。上限与后端一致（发行详情最多 256 碟）。
const MAX_MERGE_MEDIA = 256;
const mergeReleaseRefDecoder = d.object({ id: d.uuid(), title: d.string(), group_id: d.uuid() });
const mergePreviewDecoder = d.object({
  target: mergeReleaseRefDecoder,
  source: mergeReleaseRefDecoder,
  media: d.array(
    d.object({ medium_id: d.uuid(), from_release: d.uuid(), title: d.string(), position_after: d.integer({ min: 1 }), track_count: d.integer({ min: 0 }) }),
    { max: MAX_MERGE_MEDIA },
  ),
  hidden: d.object({
    corrections: d.integer({ min: 0 }),
    reviews: d.integer({ min: 0 }),
    default_version: d.boolean(),
    external_artwork: d.boolean(),
    links: d.integer({ min: 0 }),
    artist_overrides: d.integer({ min: 0 }),
  }),
  favorites_moved: d.integer({ min: 0 }),
  token: d.string({ min: 1, max: 128 }),
});
const mergeResultDecoder = d.object({ operation: d.object({ id: d.uuid() }), release: mergeReleaseRefDecoder });

// 待认领（M4 第三项，管理员）：已不可见、但留有人工修改的旧版本。上限与后端一致（backend/internal/catalog/claim_read.go）。
const MAX_CLAIM_PAGE_ITEMS = 100;
const MAX_CLAIM_SIBLINGS = 20;
const MAX_CLAIM_SUGGESTIONS = 5;
const MAX_CLAIM_HINTS = 3;
const MAX_CLAIM_PATH = 500; // 目录与名称，后端按 500 字节截断

const claimReleaseDecoder = d.object({
  id: d.uuid(),
  title: d.string(),
  artist: d.string(),
  year: d.nullable(d.integer({ min: 1, max: 9999 })),
  edition: d.nullable(d.string()),
});
// 推荐的新版本：可见版本的摘要、版本说明、理由码（同样的文件、同一目录）与命中的路径数。理由码按字符串解码，后端新增理由时原样显示。
const claimSuggestionDecoder = d.object({
  release: releaseSummaryDecoder,
  group_id: d.uuid(),
  edition: d.nullable(d.string()),
  reasons: d.array(d.string({ min: 1, max: 64 }), { max: 4 }),
  same_files: d.integer({ min: 0 }),
});

const claimEntryShape = {
  suggestions: d.array(claimSuggestionDecoder, { max: MAX_CLAIM_SUGGESTIONS }),
  release: claimReleaseDecoder,
  // 旧版本和别的发行同在一张专辑里时才有；title 是别的成员里按代表版本规则排第一的有效标题。
  album: d.nullable(d.object({ id: d.uuid(), title: d.string(), other_release_count: d.integer({ min: 1 }) })),
  // 扫描目录的名称（路径末段）与相对目录；不安全的目录是空串。不含绝对路径。
  location: d.object({ root_name: d.string({ max: MAX_CLAIM_PATH }), directory: d.string({ max: MAX_CLAIM_PATH }) }),
  last_seen_at: d.timestamp(),
  // reviews 列出全部核对键（字段级的另计入 field_reviews）；曲目修正、人工外部对应、“不再提出”只给数目。
  holds: d.object({
    corrections: d.array(claimReleaseField, { max: MAX_CLAIM_FIELDS }),
    album: d.boolean(),
    default: d.boolean(),
    reviews: d.array(claimIssueDecoder, { max: d.unbounded }),
    track_corrections: d.integer({ min: 0 }),
    links: d.integer({ min: 0 }),
    suppressions: d.integer({ min: 0 }),
    field_reviews: d.integer({ min: 0 }),
  }),
};
export const claimEntryDecoder = d.object(claimEntryShape);
const claimPageDecoder = d.object({
  items: d.array(claimEntryDecoder, { max: MAX_CLAIM_PAGE_ITEMS }),
  pagination: d.object({
    page: d.integer({ min: 1 }),
    page_size: d.integer({ min: 1, max: MAX_CLAIM_PAGE_ITEMS }),
    total: d.integer({ min: 0 }),
  }),
});

// 详情：列表项的全部字段在顶层，再加旧版本的版本号、修正明细（意图与扫描值）、同专辑的别的发行、作为默认版本的专辑、核对与推荐。
const claimDetailDecoder = d.object({
  ...claimEntryShape,
  revision: d.integer({ min: 1 }),
  corrections: d.array(
    (raw, path) => {
      const value = manualValueDecoder(d.object({ field: claimReleaseField })(raw, path).field);
      return d.object({ field: claimReleaseField, correction: d.object({ mode: d.oneOf(["set", "null"] as const), value: d.optional(value) }), scan_value: d.nullable(value) })(raw, path);
    },
    { max: MAX_CLAIM_FIELDS },
  ),
  siblings: d.array(d.object({ id: d.uuid(), title: d.string(), visible: d.boolean() }), { max: MAX_CLAIM_SIBLINGS }),
  default_of: d.array(d.object({ id: d.uuid(), title: d.string() }), { max: MAX_CLAIM_SIBLINGS }),
  reviews: d.array(
    d.object({ issue: claimIssueDecoder, reviewed_at: d.timestamp(), reviewer: d.object({ id: d.uuid(), username: d.string({ max: 200 }) }) }),
    { max: d.unbounded },
  ),
  objects: d.object({
    track_corrections: d.array(d.object({
      track_id: d.uuid(), track_title: d.string(), field: d.oneOf(trackManualFields), mode: d.oneOf(["set", "null"]),
      value: fieldJSONDecoder, scan_value: fieldJSONDecoder, operation_id: d.uuid(),
    }), { max: d.unbounded }),
    links: d.array(d.object({
      object_type: d.string(), object_id: d.uuid(), source: d.string(), external_id: d.string(),
      method: d.string(), confidence: d.string(), operation_id: d.nullable(d.uuid()),
    }), { max: d.unbounded }),
    suppressions: d.array(d.object({
      target_type: d.string(), target_id: d.uuid(), subject: d.string(), value: fieldJSONDecoder, operation_id: d.nullable(d.uuid()),
    }), { max: d.unbounded }),
  }),
});

// 专辑详情用的提示：把这个可见版本列为推荐的待认领旧版本。
const claimHintsDecoder = d.object({ items: d.array(d.object({ id: d.uuid(), title: d.string() }), { max: MAX_CLAIM_HINTS }) });

// 预览里一项的去向：迁移、保留（新版本已有的或无法迁移的）、改回自动选择（只用于默认版本）。
export const CLAIM_ACTIONS = ["move", "skip", "reset"] as const;
export const CLAIM_ITEM_KINDS = ["correction", "album", "default", "review", "track_correction", "external_link", "suppression", "match_dismissal"] as const;
// 迁移的核对在新版本上的效果：立即生效、依据不同会重新提醒、新版本上没有这类问题暂时无事可压。
export const CLAIM_EFFECTS = ["valid", "stale", "no_issue"] as const;
// field 按 kind 解释：correction 是发行字段，track_correction 是曲目字段；from、to 的值按字段解码。
// 曲目项带旧曲目 track 与它的碟号、曲序、曲名（可定位时），配上新曲目时才有 to_track；曲目级核对配上后 to_issue 是新键。
// external_link、match_dismissal 带 object 与 source；suppression 带 object、subject 与 value_hash（同一主题不同值靠它区分）。
const claimItemShape = (value: d.Decoder<ManualValue>) =>
  d.object({
    kind: d.oneOf(CLAIM_ITEM_KINDS),
    field: d.optional(d.string({ min: 1, max: 64 })),
    issue: d.optional(claimIssueDecoder),
    group: d.optional(d.uuid()),
    action: d.oneOf(CLAIM_ACTIONS),
    // 跳过的原因按字符串解码（target_has_correction、target_has_review、target_has_link、target_has_suppression、target_in_album、
    // already_in_album、no_matching_track、not_transferable）。
    reason: d.optional(d.string({ min: 1, max: 64 })),
    effect: d.optional(d.oneOf(CLAIM_EFFECTS)),
    from: d.optional(d.object({ mode: d.oneOf(["set", "null"] as const), value: d.optional(value) })),
    to: d.optional(d.object({ mode: d.oneOf(["set", "null"] as const), value: d.optional(value) })),
    track: d.optional(d.uuid()),
    to_track: d.optional(d.uuid()),
    track_title: d.optional(d.string()),
    disc: d.optional(d.integer({ min: 0 })),
    position: d.optional(d.integer({ min: 0 })),
    to_issue: d.optional(claimIssueDecoder),
    object: d.optional(d.oneOf(["release", "track"] as const)),
    source: d.optional(d.string({ min: 1, max: 100 })),
    subject: d.optional(d.string({ min: 1, max: 200 })),
    value_hash: d.optional(d.string({ min: 1, max: 128 })),
  });
type ClaimItem = d.Infer<ReturnType<typeof claimItemShape>>;
const claimItemDecoder: d.Decoder<ClaimItem> = (raw, path) => claimItemShape(manualValueDecoder(d.object({ field: d.optional(d.string({ max: 64 })) })(raw, path).field ?? ""))(raw, path);
const claimPreviewReleaseDecoder = d.object({ id: d.uuid(), title: d.string(), group_id: d.uuid(), visible: d.boolean() });
// 计划随曲目、字段、外部来源、标记与默认版本的数目增长，后端没有固定上限；默认版本单独限一个宽松的数。
const MAX_CLAIM_ITEMS = 1000;
const claimPreviewDecoder = d.object({
  release: claimPreviewReleaseDecoder,
  source: claimPreviewReleaseDecoder,
  revision: d.integer({ min: 1 }),
  source_revision: d.integer({ min: 1 }),
  items: d.array(claimItemDecoder, { max: d.unbounded }),
  token: basisDecoder,
});

// 认领成功的响应：新版本认领之后与之前所在的组、两个版本新的版本号、各类的去向与这次操作的 ID（撤销用）。
const claimResultSummaryDecoder = d.object({
  corrections: d.array(claimReleaseField, { max: MAX_CLAIM_FIELDS }),
  album: d.boolean(),
  reviews: d.array(claimIssueDecoder, { max: d.unbounded }),
  ...claimCountsShape,
});
const claimResultDecoder = d.object({
  release_id: d.uuid(),
  source_release_id: d.uuid(),
  group_id: d.uuid(),
  previous_group_id: d.uuid(),
  revision: d.integer({ min: 1 }),
  source_revision: d.integer({ min: 1 }),
  operation_id: d.uuid(),
  moved: claimResultSummaryDecoder,
  skipped: claimResultSummaryDecoder,
  defaults: d.object({ moved: d.array(d.uuid(), { max: MAX_CLAIM_ITEMS }), reset: d.array(d.uuid(), { max: MAX_CLAIM_ITEMS }) }),
});

// ---- 艺人的治理（M5 ⑤，管理员）----

/** “重复艺人”每页的上限、每条候选给出的理由样例与名字键对的上限。 */
const MAX_CANDIDATE_PAGE_ITEMS = 100;
const MAX_CANDIDATE_REASONS = 3;
const MAX_CANDIDATE_KEY_PAIRS = 100;
/** 拆开的预览一次最多的名字键与专辑。 */
export const MAX_SPLIT_NAME_KEYS = 100;
export const MAX_SPLIT_GROUPS = 100;

const artistRevisionDecoder = d.integer({ min: 1 });

// 合并：target（路径里的艺人）的新版本号，被并入的 source 的新版本号与它现在指向的艺人。
const artistMergeResultDecoder = d.object({
  artist_id: d.uuid(),
  operation_id: d.uuid(),
  revision: artistRevisionDecoder,
  source: d.object({ id: d.uuid(), revision: artistRevisionDecoder, redirect_artist_id: d.uuid() }),
});

// 拆开的范围：别名整体拆回（aliases）或按专辑拆同名的人（albums）。groups 是选中的专辑展开成的版本快照；
// excluded_scopes 是已经分给别人、不在这次范围里的部分（预览里列明，不抢）。它的条目形状由后端样本确认后再细化，这里只核对是数组。
const splitScopeDecoder = d.object({
  mode: d.oneOf(["aliases", "albums"]),
  name_key_ids: d.array(d.uuid(), { max: MAX_SPLIT_NAME_KEYS }),
  name_count: d.integer({ min: 0 }),
  groups: d.array(d.object({ group_id: d.uuid(), release_ids: d.array(d.uuid(), { max: 1000 }), revision: artistRevisionDecoder }), { max: MAX_SPLIT_GROUPS }),
  release_ids: d.array(d.uuid(), { max: 1000 }),
  release_count: d.integer({ min: 0 }),
  track_count: d.integer({ min: 0 }),
  roles: d.array(d.oneOf(artistRoles), { max: artistRoles.length }),
  excluded_scope_count: d.integer({ min: 0 }),
  excluded_scopes: d.array((input: unknown) => input, { max: 1000 }),
});

// 拆开的预览（只读）：basis 是服务端对当时状态算出的依据，提交时原样带回；状态变了返回 409 artist_scope_changed，需要重新预览。
const splitPreviewDecoder = d.object({
  artist_id: d.uuid(),
  revision: artistRevisionDecoder,
  basis: d.string({ min: 1, max: 128 }),
  scope: splitScopeDecoder,
  limits: d.object({ groups: d.integer({ min: 0 }), name_keys: d.integer({ min: 0 }), overrides: d.integer({ min: 0 }), releases: d.integer({ min: 0 }), tracks: d.integer({ min: 0 }) }),
});

const splitResultDecoder = d.object({
  artist_id: d.uuid(),
  operation_id: d.uuid(),
  revision: artistRevisionDecoder,
  scope_summary: splitScopeDecoder,
  target: d.object({ id: d.uuid(), revision: artistRevisionDecoder }),
});

const renameResultDecoder = d.object({
  artist_id: d.uuid(),
  operation_id: d.uuid(),
  revision: artistRevisionDecoder,
  display_name: d.string(),
  name_source: d.oneOf(["auto", "manual"]),
});

// 添加或删除一个手动别名（可从操作记录撤销）：alias_id 是这个别名的编号，name 是名字本身。
const aliasResultDecoder = d.object({
  operation_id: d.uuid(),
  artist_id: d.uuid(),
  revision: artistRevisionDecoder,
  alias_id: d.uuid(),
  name: d.string(),
});

const ignoreResultDecoder = d.object({
  artist_id: d.uuid(),
  operation_id: d.uuid(),
  revision: artistRevisionDecoder,
  other_revision: artistRevisionDecoder,
  ignored: d.boolean(),
});

// “重复艺人”的候选：两位艺人、实际看到的名字键对（忽略时原样提交）、最多 3 个理由样例与证据数。只是提示，不是同一人的结论。
// 理由的 kind 按字符串解码（显示时只给已知的 kind 写中文说明，未知的不显示）；括号别名的理由带哪一边是带括号的写法、另一边等于括号里面还是外面。
const candidateReasonDecoder = d.object({
  kind: d.string({ min: 1, max: 64 }),
  release_id: d.uuid(),
  left_name: d.string(),
  right_name: d.string(),
  album_artist_name: d.optional(d.string()),
  track_artist_name: d.optional(d.string()),
  bracket_side: d.optional(d.oneOf(["left", "right"])),
  alias_part: d.optional(d.oneOf(["inner", "outer"])),
});
const artistCandidateDecoder = d.object({
  kind: d.optional(d.literal("name")),
  left: artistSummaryDecoder,
  right: artistSummaryDecoder,
  key_pairs: d.array(d.object({ left_key_id: d.uuid(), right_key_id: d.uuid() }), { min: 1, max: MAX_CANDIDATE_KEY_PAIRS }),
  reasons: d.array(candidateReasonDecoder, { max: MAX_CANDIDATE_REASONS }),
  evidence_count: d.integer({ min: 1 }),
  // 已忽略的才有：哪次操作、什么时候、谁忽略的（待处理页已处理里的处理者）。
  ignored: d.optional(d.object({ at: d.timestamp(), operation_id: d.uuid(), by: handledByDecoder })),
});
// 同一外部艺人：两个本地艺人对应同一个 MusicBrainz 艺人；blocked 是这次没能自动合并的原因（后端给中文说明），null 表示证据检查通过，仍可人工处理。
const sameExternalCandidateDecoder = d.object({
  kind: d.literal("same_external"),
  key_pairs: d.array(d.object({ left_key_id: d.uuid(), right_key_id: d.uuid() }), { max: 0 }),
  same_external: d.object({
    external_id: d.string({ min: 1, max: 64 }),
    artists: d.array(artistSummaryDecoder, { min: 2, max: 2 }),
    blocked: d.nullable(d.object({ code: d.string({ min: 1, max: 64 }), message: d.string({ max: 1000 }) })),
  }),
});
// 身份建议：网页查证给出的外部身份（可采纳或拒绝，引用是不可信文本），或署名、合并的核对拿不准、搁置的待定项（打开艺人或专辑处理）。
const identityNameDecoder = d.object({ id: d.uuid(), name: d.string() });
const webIdentityDecoder = d.object({
  kind: d.literal("resolve_artist_identity"),
  evidence: d.record(fieldJSONDecoder),
  changes: d.nullable(d.array(d.object({
    field: d.string(), before: d.optional(fieldJSONDecoder), after: d.optional(fieldJSONDecoder),
  }), { max: d.unbounded })),
  reason_code: d.string(),
  reasons: d.array(d.string({ max: d.unbounded }), { max: d.unbounded }),
  exception_id: d.uuid(),
  artist: identityNameDecoder,
  source: d.string({ min: 1, max: 100 }),
  external_id: d.string({ min: 1, max: 64 }),
  note: d.string({ max: 4000 }),
  citations: d.array(d.object({ url: d.string({ max: 2048 }), title: d.string({ max: 1000 }) }), { max: 50 }),
});
// 署名核对另带本地署名（local）与外部艺人（external），合并核对带双方署名 before/after；外部名字与理由是不可信文本。
const verifyIdentityDecoder = d.object({
  kind: d.oneOf(["verify_artist_credit", "verify_artist_merge"] as const),
  pending_item_id: d.uuid(),
  basis: d.optional(d.record(fieldJSONDecoder)),
  artist_a: d.optional(d.uuid()),
  artist_b: d.optional(d.uuid()),
  external_id: d.optional(d.string()),
  shelved_reason: d.optional(d.string()),
  state: d.oneOf(["undetermined", "shelved"] as const),
  artists: d.array(identityNameDecoder, { max: 20 }),
  release: d.nullable(d.object({ id: d.uuid(), group_id: d.uuid(), title: d.string() })),
  local: d.optional(
    d.object({
      name: d.string({ max: 1000 }),
      role: d.string({ max: 64 }),
      track_title: d.optional(d.string({ max: 1000 })),
      track_id: d.optional(d.uuid()), artist_id: d.optional(d.uuid()), position: d.optional(d.integer({ min: 0 })),
    }),
  ),
  external: d.optional(
    d.object({
      provider: d.string({ max: 100 }),
      artist_id: d.string({ max: 64 }),
      primary_name: d.string({ max: 1000 }),
      credit_name: d.optional(d.string({ max: 1000 })),
      disambiguation: d.optional(d.string({ max: 1000 })),
      aliases: d.optional(d.array(d.string(), { max: d.unbounded })), country: d.optional(d.string()),
    }),
  ),
  before: d.optional(d.string({ max: 1000 })),
  after: d.optional(d.string({ max: 1000 })),
  decision_reason: d.optional(d.string({ max: 4000 })),
});
const identityCandidateDecoder = d.object({
  kind: d.literal("identity"),
  key_pairs: d.array(d.object({ left_key_id: d.uuid(), right_key_id: d.uuid() }), { max: 0 }),
  identity: (raw: unknown, path: string) =>
    d.object({ kind: d.string({ max: 64 }) })(raw, path).kind === "resolve_artist_identity" ? webIdentityDecoder(raw, path) : verifyIdentityDecoder(raw, path),
});
export const ARTIST_CANDIDATE_KINDS = ["name", "same_external", "identity"] as const;
export type ArtistCandidateKind = (typeof ARTIST_CANDIDATE_KINDS)[number];
// 三类同一个接口，按行的 kind 选解码器；名字候选的旧样本没有 kind。
export const candidateRowDecoder = (raw: unknown, path: string) => {
  const kind = d.object({ kind: d.optional(d.string({ max: 64 })) })(raw, path).kind;
  if (kind === "same_external") return sameExternalCandidateDecoder(raw, path);
  if (kind === "identity") return identityCandidateDecoder(raw, path);
  return artistCandidateDecoder(raw, path);
};
const artistCandidatePageDecoder = d.object({
  items: d.array(candidateRowDecoder, { max: MAX_CANDIDATE_PAGE_ITEMS }),
  pagination: d.object({
    page: d.integer({ min: 1 }),
    page_size: d.integer({ min: 1, max: MAX_CANDIDATE_PAGE_ITEMS }),
    total: d.integer({ min: 0 }),
  }),
  // 三类的待处理数，标签栏用。
  summary: d.object({ name: d.integer({ min: 0 }), same_external: d.integer({ min: 0 }), identity: d.integer({ min: 0 }) }),
});

// 之前并入这位艺人、现在可以拆回原身份的艺人（管理员只读，I1）：name_key_ids 是那次合并带过来、现在仍归这位艺人的名字键（可能为空）；
// revision 是旧身份现在的版本号（恢复时的预期版本）。
const MAX_MERGED_SOURCES = 100;
const mergedSourcesDecoder = d.object({
  items: d.array(
    d.object({
      artist_id: d.uuid(),
      name: d.string(),
      revision: artistRevisionDecoder,
      name_key_ids: d.array(d.uuid(), { max: MAX_SPLIT_NAME_KEYS }),
      operation_id: d.uuid(),
      merged_at: d.timestamp(),
      // 这次合并是模型判断两位本地艺人是同一人（ADR 0009 第 6.4 节）。
      judged_by_model: d.boolean(),
    }),
    { max: MAX_MERGED_SOURCES },
  ),
});

export const decodeArtistMergedSources = d.defineDecoder(mergedSourcesDecoder);
export type ArtistMergedSourceDTO = d.Infer<typeof mergedSourcesDecoder>["items"][number];

export const decodeArtistMergeResult = d.defineDecoder(artistMergeResultDecoder);
export const decodeArtistSplitPreview = d.defineDecoder(splitPreviewDecoder);
export const decodeArtistSplitResult = d.defineDecoder(splitResultDecoder);
export const decodeArtistRenameResult = d.defineDecoder(renameResultDecoder);
export const decodeArtistIgnoreResult = d.defineDecoder(ignoreResultDecoder);
export const decodeArtistCandidatePage = d.defineDecoder(artistCandidatePageDecoder);

export type ArtistMergeResultDTO = d.Infer<typeof artistMergeResultDecoder>;
export type ArtistSplitScopeDTO = d.Infer<typeof splitScopeDecoder>;
export type ArtistSplitPreviewDTO = d.Infer<typeof splitPreviewDecoder>;
export type ArtistSplitResultDTO = d.Infer<typeof splitResultDecoder>;
export type ArtistRenameResultDTO = d.Infer<typeof renameResultDecoder>;
/** POST /artists/{id}/aliases 与 DELETE /artists/{id}/aliases/{alias_id}。 */
export const decodeArtistAliasResult = d.defineDecoder(aliasResultDecoder);
export type ArtistAliasResultDTO = d.Infer<typeof aliasResultDecoder>;
export type ArtistIgnoreResultDTO = d.Infer<typeof ignoreResultDecoder>;
/** POST /admin/curation/exceptions/{id}/accept|decline：采纳带写入的操作，拒绝没有。 */
export const decodeIdentityDecision = d.defineDecoder(d.object({ operation_ids: d.optional(d.array(d.uuid(), { max: 50 })) }));
/** POST /admin/curation/verifications/{id}/decision：resolution 是落库的结论。 */
export const decodeVerificationDecision = d.defineDecoder(
  d.object({ operation_id: d.optional(d.uuid()), pending_item_id: d.uuid(), resolution: d.oneOf(["same", "different", "kept", "already_linked", "stale"] as const) }),
);
export type ArtistCandidateDTO = d.Infer<typeof artistCandidateDecoder>;
export type SameExternalCandidateDTO = d.Infer<typeof sameExternalCandidateDecoder>;
export type IdentityCandidateDTO = d.Infer<typeof identityCandidateDecoder>;
export type WebIdentityDTO = d.Infer<typeof webIdentityDecoder>;
export type VerifyIdentityDTO = d.Infer<typeof verifyIdentityDecoder>;
export type ArtistCandidatePageDTO = d.Infer<typeof artistCandidatePageDecoder>;

export const decodeCorrectionState = d.defineDecoder(correctionStateDecoder);
export const decodeTrackCorrectionState = d.defineDecoder(trackCorrectionStateDecoder);
export const decodeTrackCorrectionResult = d.defineDecoder(trackCorrectionResultDecoder);
export const decodeCorrectionResult = d.defineDecoder(correctionResultDecoder);
export const decodeGroupChangeResult = d.defineDecoder(groupChangeResultDecoder);
export const decodeGroupDefaultResult = d.defineDecoder(groupDefaultResultDecoder);
export const decodeIssueReviewResult = d.defineDecoder(issueReviewResultDecoder);
export const decodeIssuePage = d.defineDecoder(issuePageDecoder);
export const decodeReleaseIssues = d.defineDecoder(releaseIssuesDecoder);
export const decodeReleaseAttachments = d.defineDecoder(releaseAttachmentsDecoder);
export const decodeReleaseArtworkResult = d.defineDecoder(releaseArtworkResultDecoder);
export const decodeReleaseDescriptionResult = d.defineDecoder(releaseDescriptionResultDecoder);
// 管理员按语言读的版本介绍（编辑时切换语言用）：只取这种语言，没有时为 null。
export const decodeReleaseDescriptionByLang = d.defineDecoder(d.object({ description: d.nullable(releaseDescriptionDecoder) }));
export const decodeExternalCover = d.defineDecoder(externalCoverDecoder);
export const decodeOperationPage = d.defineDecoder(operationPageDecoder);
export const decodeOperationGroupPage = d.defineDecoder(operationGroupPageDecoder);
export const decodeBatchRevert = d.defineDecoder(batchRevertDecoder);
export const decodeRevertResult = d.defineDecoder(revertResultDecoder);
export const decodeClaimPage = d.defineDecoder(claimPageDecoder);
export const decodeClaimDetail = d.defineDecoder(claimDetailDecoder);
export const decodeClaimHints = d.defineDecoder(claimHintsDecoder);
export const decodeClaimPreview = d.defineDecoder(claimPreviewDecoder);
export const decodeClaimResult = d.defineDecoder(claimResultDecoder);
export const decodeMergePreview = d.defineDecoder(mergePreviewDecoder);
export const decodeMergeResult = d.defineDecoder(mergeResultDecoder);
export type MergePreviewDTO = d.Infer<typeof mergePreviewDecoder>;
export type MergeResultDTO = d.Infer<typeof mergeResultDecoder>;

export type CorrectionIntentDTO = d.Infer<typeof correctionDecoder>;
export type CorrectionFieldDTO = d.Infer<typeof correctionFieldDecoder>;
export type CorrectionStateDTO = d.Infer<typeof correctionStateDecoder>;
export type TrackCorrectionStateDTO = d.Infer<typeof trackCorrectionStateDecoder>;
export type TrackCorrectionResultDTO = d.Infer<typeof trackCorrectionResultDecoder>;
export type CorrectionResultDTO = d.Infer<typeof correctionResultDecoder>;
export type GroupChangeResultDTO = d.Infer<typeof groupChangeResultDecoder>;
export type GroupDefaultResultDTO = d.Infer<typeof groupDefaultResultDecoder>;
export type IssueReviewResultDTO = d.Infer<typeof issueReviewResultDecoder>;
export type IssueCountsDTO = d.Infer<typeof issueCountsDecoder>;
export type IssueListItemDTO = d.Infer<typeof issueListItemDecoder>;
export type IssuePageDTO = d.Infer<typeof issuePageDecoder>;
export type IssueReviewDTO = d.Infer<typeof issueReviewDecoder>;
export type FieldIssueDTO = d.Infer<typeof fieldIssueDecoder>;
export type GroupingIssueDTO = d.Infer<typeof groupingIssueDecoder>;
export type MissingTrackDTO = d.Infer<typeof missingTrackDecoder>;
export type MissingTracksIssueDTO = d.Infer<typeof missingTracksIssueDecoder>;
/** POST /admin/curation/releases/{id}/correction：放回修正队列的目录数。 */
export const decodeCorrectionRetry = d.defineDecoder(d.object({ count: d.integer({ min: 0 }) }));
export type UnidentifiedIssueDTO = d.Infer<typeof unidentifiedIssueDecoder>;
export type CorrectionShelvedIssueDTO = d.Infer<typeof correctionShelvedIssueDecoder>;
export type ReleaseIssuesDTO = d.Infer<typeof releaseIssuesDecoder>;
export type ReleaseAttachmentsDTO = d.Infer<typeof releaseAttachmentsDecoder>;
export type ReleaseAttachmentDTO = ReleaseAttachmentsDTO["items"][number];
export type ReleaseArtworkResultDTO = d.Infer<typeof releaseArtworkResultDecoder>;
export type ReleaseDescriptionResultDTO = d.Infer<typeof releaseDescriptionResultDecoder>;
export type DefaultVersionDTO = d.Infer<typeof defaultVersionDecoder>;
export type OperationItemDTO = d.Infer<typeof operationItemDecoder>;
export type OperationGroupDTO = d.Infer<typeof operationGroupDecoder>;
export type OperationGroupPageDTO = d.Infer<typeof operationGroupPageDecoder>;
export type BatchRevertDTO = d.Infer<typeof batchRevertDecoder>;
export type OperationOriginDTO = d.Infer<typeof operationOriginDecoder>;
export type OperationPageDTO = d.Infer<typeof operationPageDecoder>;
export type OperationChangesDTO = OperationChanges;
export type RevertResultDTO = d.Infer<typeof revertResultDecoder>;
export type ClaimEntryDTO = d.Infer<typeof claimEntryDecoder>;
export type ClaimPageDTO = d.Infer<typeof claimPageDecoder>;
export type ClaimDetailDTO = d.Infer<typeof claimDetailDecoder>;
export type ClaimSuggestionDTO = d.Infer<typeof claimSuggestionDecoder>;
export type ClaimHintsDTO = d.Infer<typeof claimHintsDecoder>;
export type ClaimItemDTO = d.Infer<typeof claimItemDecoder>;
export type ClaimPreviewDTO = d.Infer<typeof claimPreviewDecoder>;
export type ClaimResultDTO = d.Infer<typeof claimResultDecoder>;
export type ClaimSummaryDTO = d.Infer<typeof claimSummaryDecoder>;
export type ClaimAction = (typeof CLAIM_ACTIONS)[number];
export type ClaimEffect = (typeof CLAIM_EFFECTS)[number];
