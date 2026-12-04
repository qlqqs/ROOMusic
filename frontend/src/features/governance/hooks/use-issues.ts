import { useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchReleaseIssues } from "../api/endpoints";
import { governanceKeys } from "../query-keys";

/**
 * 一个版本的问题（仅管理员）。依据令牌要与服务器当前的情况一致：同样每次打开都重新读取，核对之前看到的就是最新的；
 * 换版本时不保留上一个版本的数据（那是另一个版本的问题）。
 */
export function useReleaseIssues(releaseId: string) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: governanceKeys.releaseIssues(generation, releaseId),
    queryFn: ({ signal }) => fetchReleaseIssues(releaseId, signal),
    select: (response) => response.data,
    staleTime: 0,
  });
}
