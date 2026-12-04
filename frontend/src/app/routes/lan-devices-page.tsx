import { LanDevicesSettings } from "../../features/lan-devices";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 设置 › 局域网设备：查找与使用局域网里的 UPnP/DLNA 播放设备、账号间共享与分配、手动添加。管理员专用，由路由层的 AdminGate 把关。 */
export function LanDevicesPage() {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.lanDevices} description={m.lanDevicesDescription}>
      <LanDevicesSettings />
    </Page>
  );
}
