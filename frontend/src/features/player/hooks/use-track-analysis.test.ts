import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TrackAnalysisDTO } from "../api/decoders";
import { PENDING_REFETCH_MAX_READS, PENDING_REFETCH_MS, trackAnalysisQuery } from "./use-track-analysis";

const fetchTrackAnalysis = vi.fn<(trackId: string) => Promise<{ data: TrackAnalysisDTO }>>();
vi.mock("../api/endpoints", () => ({ fetchTrackAnalysis: (trackId: string) => fetchTrackAnalysis(trackId) }));

function result(status: TrackAnalysisDTO["status"]): { data: TrackAnalysisDTO } {
  // 只验证重读节奏，完成结果的具体内容与这里无关。
  const analysis = status === "done" ? ({} as NonNullable<TrackAnalysisDTO["analysis"]>) : null;
  return { data: { trackId: "track-1", status, analysis, album: null } };
}

let client: QueryClient;
let unsubscribe: () => void;

function watch() {
  const observer = new QueryObserver(client, trackAnalysisQuery(1, "track-1"));
  unsubscribe = observer.subscribe(() => {});
}

async function advance(ms: number) {
  await vi.advanceTimersByTimeAsync(ms);
}

beforeEach(() => {
  vi.useFakeTimers();
  fetchTrackAnalysis.mockReset();
  client = new QueryClient();
});

afterEach(() => {
  unsubscribe();
  client.clear();
  vi.useRealTimers();
});

describe("trackAnalysisQuery 的 pending 重读", () => {
  it("pending 时每 5 秒重读，读到 done 后停止", async () => {
    fetchTrackAnalysis.mockResolvedValueOnce(result("pending")).mockResolvedValueOnce(result("pending")).mockResolvedValue(result("done"));
    watch();
    await advance(0);
    expect(fetchTrackAnalysis).toHaveBeenCalledTimes(1);

    await advance(PENDING_REFETCH_MS);
    expect(fetchTrackAnalysis).toHaveBeenCalledTimes(2);
    await advance(PENDING_REFETCH_MS);
    expect(fetchTrackAnalysis).toHaveBeenCalledTimes(3);
    expect(client.getQueryData<TrackAnalysisDTO>(trackAnalysisQuery(1, "track-1").queryKey)?.status).toBe("done");

    await advance(PENDING_REFETCH_MS * 10);
    expect(fetchTrackAnalysis).toHaveBeenCalledTimes(3);
  });

  it("一直 pending 时读满上限后停止", async () => {
    fetchTrackAnalysis.mockResolvedValue(result("pending"));
    watch();
    await advance(PENDING_REFETCH_MS * (PENDING_REFETCH_MAX_READS + 5));
    expect(fetchTrackAnalysis).toHaveBeenCalledTimes(PENDING_REFETCH_MAX_READS);
  });

  it("failed 不按 5 秒重读", async () => {
    fetchTrackAnalysis.mockResolvedValue(result("failed"));
    watch();
    await advance(PENDING_REFETCH_MS * 5);
    expect(fetchTrackAnalysis).toHaveBeenCalledTimes(1);
  });
});
