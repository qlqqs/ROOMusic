import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchSongQueue } from "../api/endpoints";
import type { SongQueueDTO, SongQueueOrder } from "../api/songs/decoders";
import { catalogKeys } from "../query-keys";
import type { SongSearch } from "../song-search";

/**
 * 歌曲的播放全部 / 随机播放候选：每次按下都向服务端读一次（不缓存），按列表当前的筛选与排序。
 * 读取期间身份变了（退出、换账号）时不回调，不把上一个人的候选放进队列。
 */
export function useSongQueue(search: SongSearch) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const { generation } = scope;
  const mutation = useMutation({
    mutationFn: async (order: SongQueueOrder): Promise<SongQueueDTO> => {
      const response = await queryClient.fetchQuery({
        queryKey: catalogKeys.songQueue(generation, search, order.kind, order.kind === "random" ? order.seed : null),
        queryFn: ({ signal }) => fetchSongQueue({ q: search.q, sort: search.sort }, order, signal),
        staleTime: 0,
        gcTime: 0,
      });
      return response.data;
    },
  });
  return {
    pending: mutation.isPending ? mutation.variables.kind : null,
    load: (order: SongQueueOrder, onLoaded: (queue: SongQueueDTO) => void, onFailed: (error: unknown) => void) =>
      mutation.mutate(order, {
        onSuccess: (queue) => {
          if (scope.isCurrent()) onLoaded(queue);
        },
        onError: (error) => {
          if (scope.isCurrent()) onFailed(error);
        },
      }),
  };
}
