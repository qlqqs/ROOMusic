import { Link } from "@tanstack/react-router";
import { Lock } from "lucide-react";
import { buttonClassName, StatusPage } from "../../shared/ui";

/** 非管理员直接访问管理页时显示；管理接口不会被调用，后端也会独立拒绝。 */
export function ForbiddenPage() {
  return (
    <StatusPage
      icon={<Lock />}
      title="需要管理员权限"
      description="此页面仅管理员可用。"
      action={<Link to="/" className={buttonClassName("primary")}>返回概览</Link>}
    />
  );
}
