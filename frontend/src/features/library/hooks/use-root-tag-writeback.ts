import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { saveRootTagWriteback } from "../api/endpoints";
import { rootsQueryOptions } from "./use-roots";

/**
 * 允许或撤销往一个目录写入文件标签：成功后把新值写进目录列表缓存，不重新拉列表。
 * 连续切换按顺序发送（同一个 mutation scope）；失败时缓存不动，开关回到保存前的状态。
 */
export function useSaveRootTagWriteback() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const { queryKey } = rootsQueryOptions(scope.generation);
  return useMutation({
    scope: { id: "root-tag-writeback" },
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) => saveRootTagWriteback(id, enabled),
    onSuccess: async (response, { id }) => {
      if (!scope.isCurrent()) return;
      await queryClient.cancelQueries({ queryKey });
      const enabled = response.data.enabled;
      queryClient.setQueryData(queryKey, (current) =>
        current === undefined
          ? current
          : { ...current, data: { items: current.data.items.map((root) => (root.id === id ? { ...root, tag_writeback_enabled: enabled } : root)) } },
      );
    },
  });
}
