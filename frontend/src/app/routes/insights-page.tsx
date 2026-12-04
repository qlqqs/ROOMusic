import { InsightsSettings } from "../../features/insights";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 设置 › 匿名统计：开关、上次发送与将要发送的完整内容。管理员专用，由路由层的 AdminGate 把关。 */
export function InsightsPage() {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.insights} description={m.insightsDescription}>
      <InsightsSettings />
    </Page>
  );
}
