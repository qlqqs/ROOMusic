import { Link } from "@tanstack/react-router";
import { SearchX } from "lucide-react";
import { buttonClassName, StatusPage } from "../../shared/ui";

export function NotFoundPage() {
  return (
    <StatusPage
      icon={<SearchX />}
      title="页面不存在"
      description="请检查地址是否正确。"
      action={<Link to="/" className={buttonClassName("primary")}>返回概览</Link>}
    />
  );
}
