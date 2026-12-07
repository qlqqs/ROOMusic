import type { ArtistCandidateDTO, HandledByDTO, IdentityCandidateDTO, SameExternalCandidateDTO } from "../features/governance/api/decoders";
import type { DoneMarkDTO, InboxItemDTO, InboxPageDTO, OpenCategory, OpenMarksDTO } from "../features/inbox/api/decoders";
import { nameCandidatesOf, type ArtistData } from "./artist-data";
import { failure, type ApiResult } from "./catalog-data";
import { matchResultsOf, type CurationData } from "./curation-data";
import { claimEntryOf, releaseIssuesOf, type GovernanceData } from "./governance-data";

const at = "2026-01-05T08:00:00Z";

export function artistInboxKey(artist: ArtistCandidateDTO | IdentityCandidateDTO | SameExternalCandidateDTO): string {
  if (artist.kind === "same_external") return `artist:same_external:${artist.same_external.external_id}`;
  if (!("identity" in artist)) return `artist:name:${[artist.left.id, artist.right.id].sort().join(":")}`;
  const identity = artist.identity;
  return identity.kind === "resolve_artist_identity"
    ? `artist:identity:exception:${identity.exception_id}`
    : `artist:identity:pending:${identity.pending_item_id}`;
}

function releaseRows(governance: GovernanceData, curation: CurationData, open: InboxItemDTO[], done: InboxItemDTO[]) {
  const ids = new Set([
    ...governance.issues.keys(),
    ...curation.matchResults.keys(),
    ...curation.conflicts.map((item) => item.release_id),
    ...curation.unmatched.map((item) => item.release_id),
    ...curation.relaxed.map((item) => item.release_id),
    ...curation.corrections.items.map((item) => item.release_id),
  ]);
  for (const id of ids) {
    const detail = releaseIssuesOf(governance, id);
    if (detail === undefined) continue;
    const { results } = matchResultsOf(curation, id);
    const conflicts = results.filter((item) => item.status === "conflict" && item.dismissal == null);
    const unresolved = results.some((item) => item.status === "unmatched" && item.dismissal == null);
    const matched = results.some((item) => item.status === "matched");
    const pendingFields = detail.fields.filter((field) => field.status !== "reviewed");
    const marks: OpenMarksDTO = {
      source: detail.unidentified?.status === "open" ? { state: "unidentified", candidates: 0 }
        : matched ? null
        : conflicts.length > 0 ? { state: "conflict", candidates: conflicts.reduce((count, item) => count + item.candidates.length, 0) }
        : unresolved ? { state: "unmatched", candidates: 0 } : null,
      fields: pendingFields.length,
      plugin: pendingFields.filter((field) => field.kind === "plugin_unverified").length,
      grouping: detail.grouping != null && detail.grouping.status !== "reviewed",
      missing_tracks: detail.missing_tracks?.tracks.filter((track) => !track.reviewed).length ?? 0,
      correction_shelved: detail.correction_shelved != null && detail.correction_shelved.status !== "reviewed",
      artwork: detail.artwork_unselected?.status === "open" ? "artwork_unselected" : detail.artwork_missing?.status === "open" ? "artwork_missing" : null,
    };
    const item = { kind: "release" as const, key: `release:${id}`, release: detail.release, group_id: detail.group_id, edition: detail.edition };
    if (marks.source !== null || marks.fields > 0 || marks.grouping || marks.missing_tracks > 0 || marks.correction_shelved || marks.artwork !== null) {
      open.push({ ...item, at: [at, ...results.flatMap((result) => result.checked_at === null ? [] : [result.checked_at])].sort().at(-1) ?? at, open: marks, done: null });
    }

    const handled: DoneMarkDTO[] = [];
    const latestReview = [...detail.fields, detail.grouping, detail.missing_tracks, detail.unidentified, detail.correction_shelved, detail.artwork_unselected, detail.artwork_missing]
      .flatMap((issue) => issue?.status === "reviewed" && issue.review !== null ? [issue.review] : [])
      .sort((a, b) => b.reviewed_at.localeCompare(a.reviewed_at));
    const review = latestReview[0];
    if (review !== undefined) handled.push({ category: "reviewed", count: latestReview.length, at: review.reviewed_at, by: review.by });
    const dismissals = [...new Map(results.flatMap((result) => result.dismissal == null ? [] : [[result.dismissal.operation_id, result.dismissal] as const])).values()]
      .sort((a, b) => b.created_at.localeCompare(a.created_at));
    const dismissal = dismissals[0];
    if (dismissal !== undefined) handled.push({ category: "ignored", count: dismissals.length, at: dismissal.created_at, by: dismissal.by });
    const relaxed = curation.relaxed.filter((row) => row.release_id === id).sort((a, b) => b.checked_at.localeCompare(a.checked_at));
    const relaxedTime = relaxed[0]?.checked_at;
    if (relaxedTime !== undefined) handled.push({ category: "relaxed", count: relaxed.length, at: relaxedTime, by: { kind: "program", user: null, model: null } });
    const fields = curation.corrections.items.find((row) => row.release_id === id)?.fields.filter((field) => field.active) ?? [];
    if (fields.length > 0) handled.push({ category: "corrected", count: fields.length, at, by: { kind: "model", user: null, model: fields[0]?.model ?? null } });
    if (handled.length > 0) done.push({ ...item, at: handled.map((mark) => mark.at).sort().at(-1) ?? at, open: null, done: handled });
  }
}

const openCategoriesOf = (item: InboxItemDTO): OpenCategory[] => {
  if (item.kind !== "release") return [item.kind];
  const marks = item.open;
  if (marks == null) return [];
  return [
    ...(marks.source === null ? [] : ["source"] as const),
    ...(marks.fields === 0 ? [] : ["fields"] as const),
    ...(marks.artwork === null ? [] : ["artwork"] as const),
    ...(marks.grouping ? ["grouping"] as const : []),
    ...(marks.missing_tracks === 0 ? [] : ["missing_tracks"] as const),
    ...(marks.correction_shelved ? ["correction_shelved"] as const : []),
  ];
};

/** 汇总直接读取各替身的当前状态，处理、撤销与筛选共享对象计数。 */
export function respondToInbox(governance: GovernanceData, curation: CurationData, artists: ArtistData | null, query: URLSearchParams): ApiResult {
  const view = query.get("view") ?? "open";
  const category = query.get("category");
  const page = Number(query.get("page") ?? "1");
  const pageSize = Number(query.get("page_size") ?? "50");
  if (!Number.isInteger(page) || page < 1 || !Number.isInteger(pageSize) || pageSize < 1 || pageSize > 100) return failure(400, "invalid_pagination", "分页参数无效。");
  const summary: InboxPageDTO["summary"] = {
    open: { all: 0, source: 0, fields: 0, artwork: 0, grouping: 0, missing_tracks: 0, correction_shelved: 0, claim: 0, artist: 0, report: 0 },
    done: { all: 0, reviewed: 0, ignored: 0, relaxed: 0, corrected: 0 },
  };
  if ((view !== "open" && view !== "done") || (category !== null && (category === "all" || !Object.hasOwn(summary[view], category)))) {
    return failure(400, "invalid_input", "待处理筛选无效。");
  }

  const open: InboxItemDTO[] = [];
  const done: InboxItemDTO[] = [];
  releaseRows(governance, curation, open, done);
  for (const detail of governance.claims.values()) {
    open.push({ kind: "claim", key: `claim:${detail.release.id}`, at: detail.last_seen_at, claim: claimEntryOf(detail), open: null, done: null });
  }
  if (artists !== null) {
    for (const artist of [...nameCandidatesOf(artists, false).map((item) => ({ ...item, kind: "name" as const })), ...artists.sameExternal, ...artists.identity]) {
      open.push({ kind: "artist", key: artistInboxKey(artist), at, artist, open: null, done: null });
    }
    for (const item of nameCandidatesOf(artists, true)) {
      const artist = { ...item, kind: "name" as const };
      const key = artistInboxKey(artist);
      const ignored = artists.inboxIgnores.get(key.slice("artist:name:".length)) ?? { at, operation_id: "00000000-0000-4000-8000-000000000aaa" };
      const by: HandledByDTO = { kind: "user", user: governance.actor, model: null };
      const ignoredArtist = { ...artist, ignored: { ...ignored, by } };
      done.push({ kind: "artist", key, at: ignored.at, artist: ignoredArtist, open: null, done: [{ category: "ignored", count: 1, at: ignored.at, by }] });
    }
  }
  summary.open.all = open.length;
  summary.done.all = done.length;
  for (const item of open) for (const mark of openCategoriesOf(item)) summary.open[mark] += 1;
  for (const item of done) for (const mark of item.done ?? []) summary.done[mark.category] += 1;
  const rows = view === "open" ? open.filter((item) => category === null || openCategoriesOf(item).some((mark) => mark === category))
    : done.filter((item) => category === null || item.done?.some((mark) => mark.category === category));
  rows.sort((a, b) => b.at.localeCompare(a.at) || a.key.localeCompare(b.key));
  const payload: InboxPageDTO = { items: rows.slice((page - 1) * pageSize, page * pageSize), pagination: { page, page_size: pageSize, total: rows.length }, summary };
  return { status: 200, body: payload };
}
