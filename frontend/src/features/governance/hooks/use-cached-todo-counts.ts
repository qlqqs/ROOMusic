import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";
import type { ApiResponse } from "../../../shared/api/request";
import { useViewerScope } from "../../auth";
import type { ArtistCandidatePageDTO, ClaimPageDTO, IssuePageDTO } from "../api/decoders";
import { governanceKeys } from "../query-keys";

/**
 * 缓存里最近一次读到的一页里取出的数（没有读过时为 null）。只看缓存，不发请求、不保活缓存条目：
 * 管理员打开过“元数据”“待认领”之后才有数字，缓存回收之后数字随之消失，不显示猜测的数。
 */
function latestCount<T>(client: QueryClient, queryKey: readonly unknown[], pick: (data: T) => number, only?: (key: readonly unknown[]) => boolean): number | null {
  let latest: { at: number; count: number } | null = null;
  for (const query of client.getQueryCache().findAll({ queryKey })) {
    if (only !== undefined && !only(query.queryKey)) continue;
    const data = query.state.data as ApiResponse<T> | undefined;
    if (data === undefined) continue;
    if (latest === null || query.state.dataUpdatedAt > latest.at) latest = { at: query.state.dataUpdatedAt, count: pick(data.data) };
  }
  return latest?.count ?? null;
}

function useCachedCount<T>(queryKey: readonly unknown[], pick: (data: T) => number, only?: (key: readonly unknown[]) => boolean): number | null {
  const client = useQueryClient();
  const subscribe = useCallback((onChange: () => void) => client.getQueryCache().subscribe(onChange), [client]);
  // 快照是数字或 null，缓存的其他变化不会让订阅者重绘。
  return useSyncExternalStore(subscribe, () => latestCount(client, queryKey, pick, only));
}

const openIssuesOf = (page: IssuePageDTO) => page.summary.open.all;
const claimsOf = (page: ClaimPageDTO) => page.pagination.total;
const candidatesOf = (page: ArtistCandidatePageDTO) => page.pagination.total;
/** 只数待处理的候选：已忽略那一页的查询键里 ignored 为 true。 */
const pendingCandidates = (key: readonly unknown[]) => {
  const filter = key.at(-1);
  return typeof filter === "object" && filter !== null && (filter as { ignored?: unknown }).ignored === false;
};

/**
 * 侧栏待办入口旁的数字：待处理的问题数（问题列表任一页的 summary，不随筛选与分页变化）、待认领的旧版本数与待处理的重复艺人候选数（列表的 total），
 * 都取自本会话已经读到的列表；没有读过时为 null，调用方不显示。
 */
export function useCachedTodoCounts(): { issues: number | null; claims: number | null; artistCandidates: number | null } {
  const { generation } = useViewerScope();
  const issues = useCachedCount(governanceKeys.issues(generation), openIssuesOf);
  const claims = useCachedCount(governanceKeys.claims(generation), claimsOf);
  const artistCandidates = useCachedCount(governanceKeys.artistCandidates(generation), candidatesOf, pendingCandidates);
  return { issues, claims, artistCandidates };
}
