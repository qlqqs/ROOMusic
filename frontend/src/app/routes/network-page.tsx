import { ProxySettings } from "../../features/network";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 设置 › 网络：全局出站代理。管理员专用，由路由层的 AdminGate 把关。 */
export function NetworkPage() {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.network} description={m.networkDescription}>
      <ProxySettings />
    </Page>
  );
}
