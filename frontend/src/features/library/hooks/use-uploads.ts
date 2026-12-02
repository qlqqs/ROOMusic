import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchRecentUploads, fetchUploadTargets } from "../api/uploads";
import { libraryKeys } from "../query-keys";

/** 可上传的音乐目录（管理员）：启用中的目录、能否写入与剩余空间。 */
export function useUploadTargets() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: libraryKeys.uploadTargets(generation),
    queryFn: ({ signal }) => fetchUploadTargets(signal),
    select: (response) => response.data.items,
  });
}

const RECENT_POLL_MS = 3000;

/** 最近上传的一页：有批次还在发布或扫描时每 3 秒刷新，直到都有结果。 */
export function useRecentUploads(page: number) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: libraryKeys.recentUploads(generation, page),
    queryFn: ({ signal }) => fetchRecentUploads(page, signal),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    refetchInterval: (query) => (query.state.data?.data.items.some((item) => item.status === "uploading" || item.scan_status === "running") ? RECENT_POLL_MS : false),
  });
}
