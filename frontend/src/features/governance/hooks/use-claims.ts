import { useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchClaim, fetchClaimHints, fetchClaimPreview } from "../api/endpoints";
import { governanceKeys } from "../query-keys";

/**
 * 一个待认领的旧版本的详情（修改明细与推荐）。推荐随扫描变化，同样每次打开都重新读取；换版本时不保留上一个版本的数据（那是另一个版本）。
 */
export function useClaim(releaseId: string) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: governanceKeys.claim(generation, releaseId),
    queryFn: ({ signal }) => fetchClaim(releaseId, signal),
    select: (response) => response.data,
    staleTime: 0,
  });
}

/**
 * 专辑详情的提示：把这个可见版本列为推荐的待认领旧版本（仅管理员的操作区请求它）。提示只是线索，失败时不打扰页面（调用方忽略错误态）；
 * 每次打开都重新读取，因为认领、撤销与重新扫描都会改变它。
 */
export function useClaimHints(releaseId: string) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: governanceKeys.claimHints(generation, releaseId),
    queryFn: ({ signal }) => fetchClaimHints(releaseId, signal),
    select: (response) => response.data.items,
    staleTime: 0,
    // 线索不值得为它重试三次：失败就是没有提示。
    retry: false,
  });
}

/**
 * 认领的预览：把旧版本认领给新版本会怎样。targetId 为 undefined 时不请求。令牌要与服务器当前的情况一致，所以每次打开都重新读取，
 * 不保留上一对版本的数据；认领、撤销与别的修改之后随 governance 的查询一起失效。预览读取失败（旧版本现在不需要认领、新版本不可见……）由调用方说明。
 */
export function useClaimPreview(sourceId: string, targetId: string | undefined) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: governanceKeys.claimPreview(generation, targetId ?? "", sourceId),
    queryFn: ({ signal }) => fetchClaimPreview(targetId ?? "", sourceId, signal),
    select: (response) => response.data,
    enabled: targetId !== undefined,
    staleTime: 0,
    retry: false,
  });
}
