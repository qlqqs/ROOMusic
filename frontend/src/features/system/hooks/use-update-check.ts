import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchUpdateCheck, setUpdateCheckEnabled } from "../api/endpoints";
import { systemKeys } from "../query-keys";

/** 新版本检查的状态（仅管理员）：服务端每天检查一次，这里一小时内不重复读取。 */
export function useUpdateCheck() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: systemKeys.updateCheck(generation),
    queryFn: ({ signal }) => fetchUpdateCheck(signal),
    select: (response) => response.data,
    staleTime: 60 * 60 * 1000,
  });
}

/** 打开或关闭检查新版本；成功后用响应替换缓存，侧栏圆点与关于页同时更新。 */
export function useSetUpdateCheck() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    scope: { id: "update-check-enabled" },
    mutationFn: (enabled: boolean) => setUpdateCheckEnabled(enabled),
    onSuccess: async (response) => {
      if (!scope.isCurrent()) return;
      const queryKey = systemKeys.updateCheck(scope.generation);
      await queryClient.cancelQueries({ queryKey });
      queryClient.setQueryData(queryKey, response);
    },
  });
}
