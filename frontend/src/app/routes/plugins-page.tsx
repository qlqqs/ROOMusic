import { PluginsSection } from "../../features/curation";
import { Page } from "../../shared/ui";
import { useReleaseDataRefresh } from "./use-release-refresh";

/** 设置 › 插件（管理员）：第三方数据源插件的安装、开关、密钥、撤销与删除都在这一页；由路由层的 AdminGate 把关。 */
export function PluginsPage() {
  const refresh = useReleaseDataRefresh();
  return (
    <Page title="插件" description="第三方数据源，补曲目、封面、歌词与艺人资料。插件在沙箱里运行，只能访问自己声明的地址。">
      <PluginsSection refresh={refresh} />
    </Page>
  );
}
