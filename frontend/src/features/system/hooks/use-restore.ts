import { useMutation, useQuery } from "@tanstack/react-query";
import { useViewerScope, viewerQueryKey } from "../../auth";
import { fetchRestorePreview, requestRestore } from "../api/endpoints";
import { rememberRestoreRequest } from "../lib/restore-handoff";

/** 恢复前的检查：对话框打开时读一次，不缓存（备份文件与当前数据库都可能刚变过）。读取要跑 pg_restore，失败不自动重试。 */
export function useRestorePreview(name: string | null) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: viewerQueryKey(generation, "system", "restore-preview", name ?? ""),
    queryFn: ({ signal }) => fetchRestorePreview(name ?? "", signal),
    select: (response) => response.data,
    enabled: name !== null,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
}

/**
 * 发起恢复。202 后应用会停止服务，所以成功时先在本标签页记下请求时间与备份时间：
 * 应用重新启动、页面刷新后，用它认出概览里的最近一次恢复是这一次，再弹出结果。
 */
export function useRequestRestore() {
  return useMutation({
    mutationFn: ({ name }: { name: string; backupTime: string }) => requestRestore(name),
    onSuccess: (response, { name, backupTime }) => rememberRestoreRequest({ name, backupTime, requestedAt: response.data.requested_at }),
  });
}
