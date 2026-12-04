import { parsePageParam } from "../../shared/lib/pagination";

type LegacyTarget =
  | { to: "/settings/library"; search: { tab: "curation" | "records"; log?: "batches" | "markers"; batch_page?: number; marker_page?: number } }
  | { to: "/inbox"; search: { view?: "done"; category: "source" | "relaxed" | "corrected" } };

/**
 * 旧的“设置 › 自动整理”（/settings/curation）拆进了“设置 › 曲库”和“待处理”：按旧地址里的参数找到新位置。
 * 批次与“不再提出”的页码去曲库的记录；有冲突的去待处理的外部来源，放宽匹配与模型修正去已处理的对应类别（不带页码）；都没有时去曲库的“自动整理”标签页。
 */
export function legacyCurationTarget(search: Record<string, unknown>): LegacyTarget {
  const batchPage = parsePageParam(search["batch_page"]);
  if (batchPage !== undefined) return { to: "/settings/library", search: { tab: "records", log: "batches", batch_page: batchPage } };
  const markerPage = parsePageParam(search["marker_page"]);
  if (markerPage !== undefined) return { to: "/settings/library", search: { tab: "records", log: "markers", marker_page: markerPage } };
  if (parsePageParam(search["conflict_page"]) !== undefined) return { to: "/inbox", search: { category: "source" } };
  if (parsePageParam(search["relaxed_page"]) !== undefined || search["relaxed_scope"] === "version_uncertain") return { to: "/inbox", search: { view: "done", category: "relaxed" } };
  if (parsePageParam(search["correction_page"]) !== undefined) return { to: "/inbox", search: { view: "done", category: "corrected" } };
  return { to: "/settings/library", search: { tab: "curation" } };
}
