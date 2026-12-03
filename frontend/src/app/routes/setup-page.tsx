import { SetupForm } from "../../features/auth";
import { AuthLayout } from "./auth-layout";

export function SetupPage() {
  return (
    <AuthLayout title="创建管理员" description="首次使用，请先创建管理员账号。">
      <SetupForm />
    </AuthLayout>
  );
}
