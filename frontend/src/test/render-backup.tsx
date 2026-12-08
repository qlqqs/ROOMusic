import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../features/auth";
import { ToastProvider, ToastViewport } from "../shared/ui";
import { installFakeApi, installFakeSession } from "./fake-api";
import { installSystemApi } from "./fake-system";
import type { SystemData } from "./system-data";

export const backupsPath = "/api/v1/system/backups";
export const restorePath = (name: string) => `${backupsPath}/${name}/restore`;

export function setupBackupApi(overrides: Partial<SystemData> = {}) {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: "curator" });
  const data = installSystemApi(api, session, overrides);
  return { api, data };
}

/** 单独渲染备份组件，保留真实会话范围、查询缓存和顶部提示。 */
export function renderBackup(ui: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  const session = createSessionController({ channel: null });
  const viewer = { id: "00000000-0000-4000-8000-000000000002", username: "curator", role: "admin", locale: "zh-CN" } as const;
  return render(ui, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>
        <SessionProvider controller={session}>
          <ViewerScopeProvider viewer={viewer} generation={session.currentGeneration()}>
            <ToastProvider>
              {children}
              <ToastViewport />
            </ToastProvider>
          </ViewerScopeProvider>
        </SessionProvider>
      </QueryClientProvider>
    ),
  });
}
