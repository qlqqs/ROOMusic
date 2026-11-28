import { parsePageParam } from "../../shared/lib/pagination";

type LegacyTarget =
  | { to: "/settings/library"; search: { tab: "curation" | "records"; log?: "batches" | "markers"; batch_page?: number; marker_page?: number } }
  | { to: "/matches"; search: { tab?: "relaxed" | "corrections"; page?: number; scope?: "version_uncertain" } };

/**
 * 旧的“设置 › 自动整理”（/settings/curation）拆进了“设置 › 曲库”和“外部匹配”：按旧地址里的参数找到新位置。
 * 批次与“不再提出”的页码去曲库的记录，有冲突、放宽匹配与模型修正的页码去外部匹配；都没有时去曲库的“自动整理”标签页。
 */
export function legacyCurationTarget(search: Record<string, unknown>): LegacyTarget {
  const batchPage = parsePageParam(search["batch_page"]);
  if (batchPage !== undefined) return { to: "/settings/library", search: { tab: "records", log: "batches", batch_page: batchPage } };
  const markerPage = parsePageParam(search["marker_page"]);
  if (markerPage !== undefined) return { to: "/settings/library", search: { tab: "records", log: "markers", marker_page: markerPage } };
  const conflictPage = parsePageParam(search["conflict_page"]);
  if (conflictPage !== undefined) return { to: "/matches", search: { page: conflictPage } };
  const relaxedPage = parsePageParam(search["relaxed_page"]);
  const relaxedScope = search["relaxed_scope"] === "version_uncertain" ? "version_uncertain" : undefined;
  if (relaxedPage !== undefined || relaxedScope !== undefined) {
    return { to: "/matches", search: { tab: "relaxed", ...(relaxedPage === undefined ? {} : { page: relaxedPage }), ...(relaxedScope === undefined ? {} : { scope: relaxedScope }) } };
  }
  const correctionPage = parsePageParam(search["correction_page"]);
  if (correctionPage !== undefined) return { to: "/matches", search: { tab: "corrections", page: correctionPage } };
  return { to: "/settings/library", search: { tab: "curation" } };
}
