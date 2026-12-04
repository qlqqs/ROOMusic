import { Link } from "@tanstack/react-router";
import { Lock } from "lucide-react";
import { buttonClassName, StatusPage } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 非管理员直接访问管理页时显示；管理接口不会被调用，后端也会独立拒绝。 */
export function ForbiddenPage() {
  const m = useMessages(routeMessages);
  return (
    <StatusPage
      icon={<Lock />}
      title={m.forbiddenTitle}
      description={m.forbiddenDescription}
      action={<Link to="/" className={buttonClassName("primary")}>{m.backToOverview}</Link>}
    />
  );
}
