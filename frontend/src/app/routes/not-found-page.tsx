import { Link } from "@tanstack/react-router";
import { SearchX } from "lucide-react";
import { buttonClassName, StatusPage } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

export function NotFoundPage() {
  const m = useMessages(routeMessages);
  return (
    <StatusPage
      icon={<SearchX />}
      title={m.notFoundTitle}
      description={m.notFoundDescription}
      action={<Link to="/" className={buttonClassName("primary")}>{m.backToOverview}</Link>}
    />
  );
}
