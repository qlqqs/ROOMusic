import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope, viewerQueryKey } from "../../auth";
import { fetchRecommendationSettings, setDailyMixEnabled } from "../api/endpoints";
import { recommendationKeys } from "../query-keys";

export function useRecommendationSettings() {
  const { generation } = useViewerScope();
  return useQuery({ queryKey: recommendationKeys.settings(generation), queryFn: ({ signal }) => fetchRecommendationSettings(signal), select: (response) => response.data });
}

/**
 * 每日推荐的开关：接口返回改后的设置，直接写回缓存；开启后服务端在后台生成，过一会儿重读一次“今天已生成”的账号数。
 * 本人的推荐与歌单随之出现或消失，所以也让 personal 的查询重新读取。连续切换按顺序发送。
 */
export function useSetDailyMixEnabled() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    scope: { id: "daily-mix-enabled" },
    mutationFn: (enabled: boolean) => setDailyMixEnabled(enabled),
    onSuccess: async (response) => {
      if (!scope.isCurrent()) return;
      const key = recommendationKeys.settings(scope.generation);
      await queryClient.cancelQueries({ queryKey: key });
      queryClient.setQueryData(key, response);
      void queryClient.invalidateQueries({ queryKey: viewerQueryKey(scope.generation, "personal") });
      // 开启后在后台生成，过一会儿再读两次“今天已生成”的账号数。
      if (response.data.daily_mix_enabled) for (const delay of [3_000, 10_000]) window.setTimeout(() => void queryClient.invalidateQueries({ queryKey: key }), delay);
    },
  });
}
