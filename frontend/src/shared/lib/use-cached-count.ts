import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";
import type { ApiResponse } from "../api/request";

/**
 * 缓存里最近一次读到的一页里取出的数（没有读过时为 null）。只看缓存，不发请求、不保活缓存条目：
 * 管理员打开过对应的页面之后才有数字，缓存回收之后数字随之消失，不显示猜测的数。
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

/** 侧栏待办数字：queryKey 前缀下最近读到的一页里取出的数；only 再按完整查询键筛一次（例如只数待处理的那一页）。 */
export function useCachedCount<T>(queryKey: readonly unknown[], pick: (data: T) => number, only?: (key: readonly unknown[]) => boolean): number | null {
  const client = useQueryClient();
  const subscribe = useCallback((onChange: () => void) => client.getQueryCache().subscribe(onChange), [client]);
  // 快照是数字或 null，缓存的其他变化不会让订阅者重绘。
  return useSyncExternalStore(subscribe, () => latestCount(client, queryKey, pick, only));
}
