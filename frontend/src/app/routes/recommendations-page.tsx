import { useQueryClient } from "@tanstack/react-query";
import { useViewerScope, viewerQueryKey } from "../../features/auth";
import { AudioAnalysisSettings } from "../../features/library";
import { RecommendationSettings } from "../../features/recommendations";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/**
 * 设置 › 推荐：上面是音频分析（声音分析开关、暂停、同时分析首数），下面是依赖它的每日推荐开关。管理员专用，由路由层的 AdminGate 把关。
 * 声音分析开关变化后让推荐设置与本人的每日推荐重读：每日推荐能否开启、是否还出现都随之改变。
 */
export function RecommendationsPage() {
  const m = useMessages(routeMessages);
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  const refreshRecommendations = () => {
    void queryClient.invalidateQueries({ queryKey: viewerQueryKey(generation, "recommendations") });
    void queryClient.invalidateQueries({ queryKey: viewerQueryKey(generation, "personal") });
  };
  return (
    <Page title={m.recommendations} description={m.recommendationsDescription}>
      <AudioAnalysisSettings onSonicChanged={refreshRecommendations} />
      <RecommendationSettings />
    </Page>
  );
}
