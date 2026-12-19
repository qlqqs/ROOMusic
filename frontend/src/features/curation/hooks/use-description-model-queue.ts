import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchDescriptionModelQueue, startDescriptionModelQueue, stopDescriptionModelQueue } from "../api/endpoints";
import { curationKeys } from "../query-keys";

/** “模型补全”全量队列的状态（管理员）：在跑时每 10 秒看一次进展，其余时候不轮询。 */
export function useDescriptionModelQueue() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: curationKeys.descriptionModelQueue(generation),
    queryFn: ({ signal }) => fetchDescriptionModelQueue(signal),
    select: (response) => response.data,
    refetchInterval: (query) => (query.state.data?.data.state === "running" ? 10_000 : false),
  });
}

/** 开始（或接续）与停止“模型补全”：成功后把返回的队列状态写进缓存；失败时缓存不动，由调用方提示。 */
export function useDescriptionModelQueueCommand() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    scope: { id: "description-model-queue" },
    mutationFn: (command: "start" | "stop") => (command === "start" ? startDescriptionModelQueue() : stopDescriptionModelQueue()),
    onSuccess: (response) => {
      if (!scope.isCurrent()) return;
      queryClient.setQueryData(curationKeys.descriptionModelQueue(scope.generation), response);
    },
  });
}
