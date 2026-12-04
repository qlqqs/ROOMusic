import { MemberManagement } from "../../features/members";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 成员管理：新建、停用、重新启用与撤销会话。管理员专用，由路由层的 AdminGate 把关。 */
export function MembersPage() {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.members}>
      <MemberManagement />
    </Page>
  );
}
