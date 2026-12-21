import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { useEffect } from "react";
import { SessionProvider, useSession, type SessionController } from "../features/auth";
import { ToastProvider, useToast } from "../shared/ui";
import { ServiceUnavailablePage } from "./routes/service-unavailable-page";
import { Splash } from "./routes/splash";
import type { AppRuntime } from "./runtime";

/** 启动确认会话期间显示占位，确认失败显示可重试的整页错误；之后才渲染路由。 */
function AppGate({ runtime }: { runtime: AppRuntime }) {
  const state = useSession();
  if (state.status === "checking") return <Splash />;
  if (state.status === "unavailable") {
    return <ServiceUnavailablePage failure={state.failure} onRetry={() => void runtime.session.retryStart()} />;
  }
  return <RouterProvider router={runtime.router} />;
}

/** 提示的存储在按会话重挂的子树之外：会话结束时清空，上一位用户的提示不留给下一位。 */
function ClearToastsOnSessionEnd({ session }: { session: SessionController }) {
  const toaster = useToast();
  useEffect(() => session.onEnded(() => toaster.clear()), [session, toaster]);
  return null;
}

export function AppRoot({ runtime }: { runtime: AppRuntime }) {
  return (
    <QueryClientProvider client={runtime.queryClient}>
      <SessionProvider controller={runtime.session}>
        <ToastProvider>
          <ClearToastsOnSessionEnd session={runtime.session} />
          <AppGate runtime={runtime} />
        </ToastProvider>
      </SessionProvider>
    </QueryClientProvider>
  );
}
