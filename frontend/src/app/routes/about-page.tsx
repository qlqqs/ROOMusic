import { AboutSettings } from "../../features/insights";
import { Page } from "../../shared/ui";
import logoUrl from "../brand/logo-small.svg";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 设置 › 关于：标志、名称与项目链接（所有人），管理员另外看到版本并可复制诊断信息。 */
export function AboutPage() {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.about}>
      <AboutSettings mark={<img src={logoUrl} alt="" />} />
    </Page>
  );
}
