import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchDailyMix, refreshDailyMix } from "../api/daily-mix";
import { personalKeys } from "../query-keys";
import { usePersonalNotify } from "../sync";

/** 当天的每日推荐（null 表示没有）。概览卡片与每日推荐歌单页共用这一份缓存。 */
export function useDailyMix(enabled = true) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: personalKeys.dailyMix(generation),
    queryFn: ({ signal }) => fetchDailyMix(signal),
    select: (response) => response.data.daily_mix,
    enabled,
  });
}

/**
 * 换一批：成功后直接换上新的一份，并让歌单的查询重新读取（每日推荐歌单的曲目、封面与时长都变了），其他标签页同样刷新。
 * 失败时当前这一份不变，错误交给调用方提示。没有足够的新歌时服务端返回 null 并保留当前这一份：缓存不动，exhausted 为 true，由调用方提示。
 */
export function useRefreshDailyMix() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const notify = usePersonalNotify();
  const mutation = useMutation({
    mutationFn: refreshDailyMix,
    onSuccess: (response) => {
      if (!scope.isCurrent() || response.data.daily_mix === null) return;
      queryClient.setQueryData(personalKeys.dailyMix(scope.generation), response);
      void queryClient.invalidateQueries({ queryKey: personalKeys.playlists(scope.generation) });
      // 其他标签页的每日推荐与歌单列表都要换成这一批。
      notify("dailyMix");
      notify("playlists");
    },
  });
  return {
    refresh: () => mutation.mutate(),
    pending: mutation.isPending,
    error: mutation.isError ? mutation.error : null,
    exhausted: mutation.isSuccess && mutation.data.data.daily_mix === null,
    reset: mutation.reset,
  };
}
