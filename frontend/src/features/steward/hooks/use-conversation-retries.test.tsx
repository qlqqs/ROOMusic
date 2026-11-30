import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { conversationOf, storedMessage } from "../../../test/fake-steward";
import { decodeConversationDetail } from "../api/decoders";
import { fetchConversation } from "../api/endpoints";
import { useConversation } from "./use-conversations";

vi.mock("../../auth", async (original) => ({ ...await original<typeof import("../../auth")>(), useViewerScope: () => ({ generation: 1 }) }));
vi.mock("../api/endpoints", async (original) => ({ ...await original<typeof import("../api/endpoints")>(), fetchConversation: vi.fn() }));

afterEach(() => vi.useRealTimers());

it("打开含旧补查时间的会话，只读取一次原记录", async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-16T00:00:00Z"));
  const id = "00000000-0000-4000-8000-000000000007";
  const record = {
    id, name: "search_music_metadata", input: { entity: "release", query: "合成专辑" },
    truncated: false, untrusted: true, duration_ms: 1000, status: "failed",
    error_code: "musicbrainz_retry_pending", output: { retry_at: "2026-11-16T00:00:30Z" },
  };
  vi.mocked(fetchConversation).mockResolvedValue({
    status: 200,
    data: decodeConversationDetail(conversationOf(id, {
      messages: [storedMessage(1, "assistant", [{ type: "tool_call", tool_call: { id: "m1", name: record.name, arguments: record.input } }], [record])],
    })),
  });

  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  const wrapper = ({ children }: PropsWithChildren) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  const { result } = renderHook(() => useConversation(id), { wrapper });
  await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
  expect(result.current.data?.messages[0]?.tool_calls[0]?.error_code).toBe(record.error_code);
  expect(fetchConversation).toHaveBeenCalledTimes(1);
});
