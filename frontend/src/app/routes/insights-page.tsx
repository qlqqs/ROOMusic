import { InsightsSettings } from "../../features/insights";
import { Page } from "../../shared/ui";

/** 设置 › 匿名统计：开关、上次发送与将要发送的完整内容。管理员专用，由路由层的 AdminGate 把关。 */
export function InsightsPage() {
  return (
    <Page title="匿名统计" description="帮助项目了解使用中的实例数量和功能启用情况。只发送版本、平台、随机实例 ID、分档后的数字和功能开关状态。">
      <InsightsSettings />
    </Page>
  );
}
