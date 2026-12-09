import { RecommendationSettings } from "../../features/recommendations";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 设置 › 推荐：每日推荐的开关。管理员专用，由路由层的 AdminGate 把关。 */
export function RecommendationsPage() {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.recommendations} description={m.recommendationsDescription}>
      <RecommendationSettings />
    </Page>
  );
}
