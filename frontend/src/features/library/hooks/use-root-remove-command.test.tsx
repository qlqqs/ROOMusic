import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { jsonResponse, stubFetch } from "../../../test/http";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../../auth";
import { useRootCommands } from "./use-root-commands";

const root = { id: "00000000-0000-4000-8000-000000000001", name: "测试音乐", revision: 2 };

const disposers: (() => void)[] = [];
afterEach(() => {
  disposers.splice(0).forEach((dispose) => dispose());
  vi.unstubAllGlobals();
});

function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const session = createSessionController({ channel: null });
  const generation = session.currentGeneration();
  disposers.push(() => { client.clear(); session.dispose(); });
  const onContentRemoved = vi.fn();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <SessionProvider controller={session}>
        <ViewerScopeProvider generation={generation} viewer={{ id: "00000000-0000-4000-8000-000000000002", username: "curator", role: "admin", locale: "zh-CN" }}>
          {children}
        </ViewerScopeProvider>
      </SessionProvider>
    </QueryClientProvider>
  );
  return { ...renderHook(() => useRootCommands({ onContentRemoved }), { wrapper }), onContentRemoved };
}

describe("移除目录后的内容刷新", () => {
  it("移除成功后刷新一次", async () => {
    stubFetch(() => jsonResponse(200, { id: root.id, path: root.name, status: "removed", revision: root.revision }));
    const { result, onContentRemoved } = setup();
    act(() => result.current.submit({ kind: "remove", root }));
    await waitFor(() => expect(result.current.state.status).toBe("succeeded"));
    expect(onContentRemoved).toHaveBeenCalledTimes(1);
  });

  it("结果不确定（连接中断）也刷新：服务器可能已经删除，界面不能还显示旧内容", async () => {
    stubFetch(() => { throw new TypeError("Failed to fetch"); });
    const { result, onContentRemoved } = setup();
    act(() => result.current.submit({ kind: "remove", root }));
    await waitFor(() => expect(result.current.state.status).toBe("failed"));
    expect(onContentRemoved).toHaveBeenCalledTimes(1);
  });

  it("其他目录命令不触发", async () => {
    stubFetch(() => jsonResponse(200, { id: root.id, path: root.name, status: "active", revision: 3 }));
    const { result, onContentRemoved } = setup();
    act(() => result.current.submit({ kind: "restore", root }));
    await waitFor(() => expect(result.current.state.status).toBe("succeeded"));
    expect(onContentRemoved).not.toHaveBeenCalled();
  });
});
