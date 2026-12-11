import { useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchBackgroundQueues } from "../api/endpoints";
import { backgroundKeys } from "../query-keys";

/** 队列表的刷新间隔；页面不可见时 TanStack Query 暂停轮询。 */
export const BACKGROUND_QUEUES_POLL_MS = 10_000;

/** 后台处理页的队列表：每 10 秒重读一次。 */
export function useBackgroundQueues() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: backgroundKeys.queues(generation),
    queryFn: async ({ signal }) => (await fetchBackgroundQueues(signal)).data,
    refetchInterval: BACKGROUND_QUEUES_POLL_MS,
  });
}
