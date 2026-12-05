import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { installFakeApi } from "../../../test/fake-api";
import { conversationOf, installStewardApi } from "../../../test/fake-steward";
import { ToastProvider } from "../../../shared/ui";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../../auth";
import { StewardHostProvider } from "../context/host";
import { getRunSnapshot, resetRuns } from "../run/run-store";
import { useStartRun } from "./use-run";

const id = "00000000-0000-4000-8000-000000000001";

afterEach(() => resetRuns());

it.each([
  { name: "api_dismiss_match_conflict", write: true, status: "succeeded", scopes: ["catalog"] },
  { name: "api_dismiss_match_conflict", write: true, status: "failed", scopes: [] },
  { name: "api_dismiss_match_conflict", status: "succeeded", scopes: [] },
  { name: "set_favorite", status: "succeeded", scopes: ["favorites"] },
  { name: "set_favorite", status: "failed", scopes: ["favorites"] },
  { name: "merge_artists", write: true, status: "succeeded", scopes: ["artists"] },
])("$name 的 $status 结果按 write=$write 刷新数据", async ({ name, write, status, scopes }) => {
  const steward = installStewardApi(installFakeApi(), { conversations: [conversationOf(id)] });
  const refreshData = vi.fn();
  const host = { page: null, playback: null, refreshData };
  const client = new QueryClient();
  const controller = createSessionController({ channel: null });
  const viewer = { id, username: "curator", role: "admin" as const, locale: "zh-CN" as const };
  function Wrapper({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        <SessionProvider controller={controller}>
          <ViewerScopeProvider viewer={viewer} generation={controller.currentGeneration()}>
            <ToastProvider>
              <StewardHostProvider value={host}>{children}</StewardHostProvider>
            </ToastProvider>
          </ViewerScopeProvider>
        </SessionProvider>
      </QueryClientProvider>
    );
  }
  const { result } = renderHook(useStartRun, { wrapper: Wrapper });
  await act(async () => {
    await expect(result.current(id, "处理合成记录", 0, null)).resolves.toEqual({ started: true });
  });
  const stream = steward.runs[0]?.stream;
  if (stream === undefined) throw new Error("运行未打开");
  stream.send("tool_started", { type: "tool_started", step: 1, tool_started: { call_id: "synthetic-call", name, input: {}, write } });
  await waitFor(() => expect(getRunSnapshot().runs.get(id)?.view.items[0]?.status).toBe("running"));
  expect(refreshData).not.toHaveBeenCalled();

  stream.send("tool_finished", { type: "tool_finished", step: 1, tool_finished: { call_id: "synthetic-call", status, output: {}, truncated: false, untrusted: false } });
  await waitFor(() => expect(getRunSnapshot().runs.get(id)?.view.items[0]?.status).toBe(status));
  expect(refreshData.mock.calls).toEqual(scopes.map((scope) => [scope]));

  stream.send("done", { type: "done", step: 2, end: { reason: "completed" } });
  stream.close();
  await waitFor(() => expect(getRunSnapshot().runs.has(id)).toBe(false));
});
