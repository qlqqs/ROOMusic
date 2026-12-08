import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { artistsKeys } from "../../features/artists";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../../features/auth";
import { catalogKeys } from "../../features/catalog/query-keys";
import { libraryKeys } from "../../features/library/query-keys";
import { listeningKeys } from "../../features/listening";
import { personalKeys } from "../../features/personal";
import { searchKeys } from "../../features/search";
import { useRemovedContentRefresh } from "./use-removed-content-refresh";

const dispose: (() => void)[] = [];
afterEach(() => dispose.splice(0).forEach((close) => close()));

describe("移除目录后的缓存", () => {
  it("当前会话的专辑、艺人、搜索、个人数据与播放历史全部失效，扫描状态与其他会话不受影响", async () => {
    const generation = 4;
    const client = new QueryClient();
    const session = createSessionController({ channel: null });
    dispose.push(() => { client.clear(); session.dispose(); });
    const affected = [
      catalogKeys.group(generation, "album"),
      catalogKeys.recentlyAdded(generation),
      artistsKeys.all(generation),
      searchKeys.all(generation),
      personalKeys.all(generation),
      personalKeys.favorites(generation),
      listeningKeys.recentReleases(generation),
      libraryKeys.scanReportPage(generation, "scan-a", 1, 20),
    ];
    const unaffected = [
      personalKeys.all(generation + 1),
      catalogKeys.recentlyAdded(generation + 1),
      libraryKeys.scan(generation, "scan-a"),
      libraryKeys.activeScan(generation),
    ];
    for (const key of [...affected, ...unaffected]) client.setQueryData(key, { cached: true });
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <SessionProvider controller={session}>
          <ViewerScopeProvider viewer={{ id: "00000000-0000-4000-8000-000000000002", username: "curator", role: "admin", locale: "zh-CN" }} generation={generation}>
            {children}
          </ViewerScopeProvider>
        </SessionProvider>
      </QueryClientProvider>
    );
    const { result, rerender } = renderHook(() => useRemovedContentRefresh(), { wrapper });
    const refresh = result.current;
    rerender();
    expect(result.current).toBe(refresh);
    await act(async () => { await result.current(); });
    for (const key of affected) expect(client.getQueryState(key)?.isInvalidated).toBe(true);
    for (const key of unaffected) expect(client.getQueryState(key)?.isInvalidated).toBe(false);
  });
});
