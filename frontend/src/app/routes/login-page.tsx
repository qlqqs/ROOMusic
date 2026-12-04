import { LoginForm, useSession } from "../../features/auth";
import { SourceLink } from "../../features/insights";
import { AuthLayout } from "./auth-layout";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

export function LoginPage() {
  const m = useMessages(routeMessages);
  const session = useSession();
  const notice = session.status === "anonymous" ? session.notice : null;
  const username = session.status === "anonymous" ? session.username : null;
  return (
    <AuthLayout title={m.signIn}>
      <LoginForm notice={notice} initialUsername={username} />
      <SourceLink />
    </AuthLayout>
  );
}
