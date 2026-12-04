import { PluginsSection } from "../../features/curation";
import { Page } from "../../shared/ui";
import { useReleaseDataRefresh } from "./use-release-refresh";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 设置 › 插件（管理员）：第三方数据源插件的安装、开关、密钥、撤销与删除都在这一页；由路由层的 AdminGate 把关。 */
export function PluginsPage() {
  const m = useMessages(routeMessages);
  const refresh = useReleaseDataRefresh();
  return (
    <Page title={m.plugins} description={m.pluginsDescription}>
      <PluginsSection refresh={refresh} />
    </Page>
  );
}
