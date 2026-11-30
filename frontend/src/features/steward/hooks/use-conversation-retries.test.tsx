import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { conversationOf, storedMessage } from "../../../test/fake-steward";
import { decodeConversationDetail } from "../api/decoders";
import { fetchConversation } from "../api/endpoints";
import { useConversation } from "./use-conversations";

vi.mock("../../auth", async (original) => ({ ...await original<typeof import("../../auth")>(), useViewerScope: () => ({ generation: 1 }) }));
vi.mock("../api/endpoints", async (original) => ({ ...await original<typeof import("../api/endpoints")>(), fetchConversation: vi.fn() }));

const id = "00000000-0000-4000-8000-000000000007";
const due = "2026-11-16T00:00:30Z";

function detail(pending: boolean, status: "idle" | "running" = "idle") {
  const record = {
    id, name: "search_music_metadata", input: { entity: "release", query: "合成专辑" },
    truncated: false, untrusted: true, duration_ms: 1000,
    status: pending ? "failed" : "succeeded",
    error_code: pending ? "musicbrainz_retry_pending" : null,
    output: pending ? { retry_at: due } : { results: [], retried: true },
  };
  return {
    status: 200,
    data: decodeConversationDetail(conversationOf(id, {
      status,
      messages: [storedMessage(1, "assistant", [{ type: "tool_call", tool_call: { id: "m1", name: record.name, arguments: record.input } }], [record])],
    })),
  };
}

function openConversation(watch: boolean) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  const wrapper = ({ children }: PropsWithChildren) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  return renderHook(({ watch }: { watch: boolean }) => useConversation(id, watch), { initialProps: { watch }, wrapper });
}

function advance(ms: number) {
  return act(async () => { await vi.advanceTimersByTimeAsync(ms); });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-16T00:00:00Z"));
  vi.mocked(fetchConversation).mockReset();
});
afterEach(() => vi.useRealTimers());

it("重新打开含待补查记录的会话，到期才重读，补查结束便停止刷新", async () => {
  vi.mocked(fetchConversation).mockResolvedValueOnce(detail(true)).mockResolvedValue(detail(false));
  const { result } = openConversation(true);
  await advance(1);
  expect(result.current.data?.messages[0]?.tool_calls[0]?.error_code).toBe("musicbrainz_retry_pending");
  await advance(29_998);
  expect(fetchConversation).toHaveBeenCalledTimes(1);
  await advance(2);
  expect(fetchConversation).toHaveBeenCalledTimes(2);
  expect(result.current.data?.messages[0]?.tool_calls[0]?.output).toEqual({ results: [], retried: true });
  await advance(120_000);
  expect(fetchConversation).toHaveBeenCalledTimes(2);
});

it.each([
  { status: "running" as const, watch: true },
  { status: "idle" as const, watch: false },
])("会话状态为 $status、本页跟踪为 $watch 时，活跃的消息流或旁听组件不轮询", async ({ status, watch }) => {
  vi.mocked(fetchConversation).mockResolvedValue(detail(true, status));
  openConversation(watch);
  await advance(60_000);
  expect(fetchConversation).toHaveBeenCalledTimes(1);
});
