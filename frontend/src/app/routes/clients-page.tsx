import { SubsonicAdminSettings } from "../../features/subsonic";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 设置 › 第三方客户端：Subsonic 兼容接口的实例开关。管理员专用，由路由层的 AdminGate 把关。 */
export function ClientsPage() {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.clients} description={m.clientsDescription}>
      <SubsonicAdminSettings />
    </Page>
  );
}
