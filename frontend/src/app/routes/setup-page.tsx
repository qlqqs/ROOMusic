import { SetupForm } from "../../features/auth";
import { AuthLayout } from "./auth-layout";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

export function SetupPage() {
  const m = useMessages(routeMessages);
  return (
    <AuthLayout title={m.createAdmin} description={m.setupDescription}>
      <SetupForm />
    </AuthLayout>
  );
}
