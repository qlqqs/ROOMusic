import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { useViewerScope } from "../../auth";
import { fetchActiveScan } from "../api/endpoints";
import { libraryKeys } from "../query-keys";
import { useScanCatalogRefresh } from "./use-scan-catalog-refresh";

/** 有活动扫描时的刷新间隔：让概览与扫描目录页在扫描结束后自己更新；页面不可见时 TanStack Query 会暂停。 */
export const ACTIVE_SCAN_POLL_MS = 5_000;

/** 没有活动扫描、但马上会有一个时（全库重扫在备份或撤销，下一步就是扫描）的轮询间隔。 */
export const EXPECTED_SCAN_POLL_MS = 10_000;

/**
 * 最早开始的运行中扫描；没有时为 null。任何已登录用户都可以读取。确有活动扫描时轮询；
 * expectScan 为真（曲库页上全库重扫正在备份或撤销）时没有活动扫描也轮询，好让扫描一开始就显示出来。
 * 活动扫描消失（扫描结束）或换成另一个时，让扫描记录过期：扫描记录自己不轮询，靠这里知道哪一条变了。
 * 扫描换目录与结束时还让专辑数据过期（见 useScanCatalogRefresh）。
 */
export function useActiveScan(expectScan = false) {
  const { generation } = useViewerScope();
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey: libraryKeys.activeScan(generation),
    queryFn: ({ signal }) => fetchActiveScan(signal),
    select: (response) => response.data.scan,
    refetchInterval: (current) => (current.state.data?.data.scan ? ACTIVE_SCAN_POLL_MS : expectScan ? EXPECTED_SCAN_POLL_MS : false),
  });

  const activeId = query.data === undefined ? undefined : (query.data?.id ?? null);
  const previousId = useRef<string | null>(null);
  useEffect(() => {
    if (activeId === undefined) return;
    if (previousId.current !== null && previousId.current !== activeId) {
      void queryClient.invalidateQueries({ queryKey: libraryKeys.scanHistory(generation) });
    }
    previousId.current = activeId;
  }, [activeId, generation, queryClient]);
  useScanCatalogRefresh(query.data);

  return query;
}

/**
 * 只读活动扫描（与 useActiveScan 同一份缓存），自己不轮询、不触发扫描后的刷新。
 * 同页已有 useActiveScan 负责轮询与刷新时用（概览“开始使用”清单与资料库状态表同在概览），避免每个实例各刷新一次 catalog。
 */
export function useActiveScanSnapshot() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: libraryKeys.activeScan(generation),
    queryFn: ({ signal }) => fetchActiveScan(signal),
    select: (response) => response.data.scan,
  });
}
