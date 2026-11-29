import { isUuid } from "../../shared/lib/ids";
import { parsePageParam } from "../../shared/lib/pagination";
import { CONFLICT_CATEGORIES, type ConflictCategory } from "./api/decoders";

/** 外部匹配的四个标签页：有冲突（默认，不写进地址）、未匹配、放宽匹配、模型修正。 */
export type MatchesTab = "conflicts" | "unmatched" | "relaxed" | "corrections";

/**
 * 外部匹配页的地址参数：tab 只在未匹配、放宽匹配与模型修正时出现；release 属于有冲突与未匹配（选中的专辑），category 属于有冲突（只看某一类），
 * scope 属于放宽匹配（只看版本存疑的）；state 在模型修正里是 inactive（看已不再生效的；默认生效中），在有冲突与未匹配里是 dismissed（看已确认不对应的；默认待处理）；
 * page 是当前标签页的页码（2 及以上）。
 */
export type MatchesSearch = {
  tab?: "unmatched" | "relaxed" | "corrections" | undefined;
  release?: string | undefined;
  category?: ConflictCategory | undefined;
  page?: number | undefined;
  scope?: "version_uncertain" | undefined;
  state?: "inactive" | "dismissed" | undefined;
};

/** 路由的 validateSearch：不合法的值显式写成 undefined（路由把校验结果合并到原始查询串上）；release 只保留 UUID 形状的值并统一成小写。 */
export function parseMatchesSearch(search: Record<string, unknown>): MatchesSearch {
  const tab = search["tab"];
  const category = search["category"];
  const release = search["release"];
  return {
    tab: tab === "unmatched" || tab === "relaxed" || tab === "corrections" ? tab : undefined,
    release: isUuid(release) ? release.toLowerCase() : undefined,
    category: CONFLICT_CATEGORIES.find((known) => known === category),
    page: parsePageParam(search["page"]),
    scope: search["scope"] === "version_uncertain" ? "version_uncertain" : undefined,
    state: search["state"] === "inactive" || search["state"] === "dismissed" ? search["state"] : undefined,
  };
}
